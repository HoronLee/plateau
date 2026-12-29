package oidc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	"github.com/HoronLee/plateau/app/identity/service/internal/data"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc/cimd"
	_ "github.com/mattn/go-sqlite3"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"google.golang.org/protobuf/proto"
)

type stubOAuthRepo struct {
	needsConsent bool
	completeErr  error
	saveCodeErr  error
}

func (s stubOAuthRepo) CompleteAuthorizationRequest(context.Context, string, string, string, string, time.Time) (bool, error) {
	return s.needsConsent, s.completeErr
}

func (s stubOAuthRepo) SaveAuthorizationCode(context.Context, string, string, string, time.Time, time.Time) error {
	return s.saveCodeErr
}

func (s stubOAuthRepo) Issue(context.Context, biz.OAuthGrant, biz.OAuthTokenIssue) error {
	return nil
}

func (s stubOAuthRepo) RevokeSession(context.Context, string, time.Time) error { return nil }
func (s stubOAuthRepo) RevokeClient(context.Context, string, string, time.Time) error {
	return nil
}
func (s stubOAuthRepo) RevokeToken(context.Context, string, string, string, time.Time) error {
	return nil
}
func (s stubOAuthRepo) PurgeStaticClient(context.Context, string, time.Time) error {
	return nil
}

func newSQLiteOIDCClient(t *testing.T) *entmodel.Client {
	t.Helper()
	driver, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared&_fk=1", t.Name()))
	if err != nil {
		t.Fatal(err)
	}
	client, cleanup, err := data.NewDBClient(driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	return client
}

func isStorageNotFound(err error) bool {
	var target storageNotFoundError
	return errors.As(err, &target)
}

func TestPopulateUserinfoRejectsUnverifiedRequiredActionsDeletedOrInactive(t *testing.T) {
	client := newSQLiteOIDCClient(t)
	ctx := t.Context()
	now := time.Now().UTC()
	storage := &OIDCStorage{client: client, now: time.Now}

	if _, err := client.User.Create().
		SetID("u-valid").
		SetStatus(biz.UserStatusActive).
		SetName("Valid Person").
		SetEtag("etag-1").
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.LoginIdentifier.Create().
		SetID("li-valid").
		SetUserID("u-valid").
		SetType(biz.LoginIdentifierEmail).
		SetCanonicalValue("valid@example.com").
		SetDisplayValue("Valid@Example.com").
		SetVerifiedTime(now).
		Save(ctx); err != nil {
		t.Fatal(err)
	}

	info := &oidc.UserInfo{}
	if err := storage.populateUserinfo(ctx, info, "u-valid", "", []string{oidc.ScopeOpenID, oidc.ScopeEmail, oidc.ScopeProfile}); err != nil {
		t.Fatalf("populateUserinfo(valid) error = %v", err)
	}
	if info.Subject != "u-valid" || info.Email != "Valid@Example.com" || !bool(info.EmailVerified) || info.Name != "Valid Person" {
		t.Fatalf("populateUserinfo(valid) = %#v", info)
	}

	// Non-empty required_actions -> storageNotFoundError.
	if _, err := client.User.UpdateOneID("u-valid").SetRequiredActions([]string{"UPDATE_PASSWORD"}).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := storage.populateUserinfo(ctx, &oidc.UserInfo{}, "u-valid", "", []string{oidc.ScopeOpenID, oidc.ScopeEmail}); !isStorageNotFound(err) {
		t.Fatalf("populateUserinfo(required_actions) = %v, want storageNotFoundError", err)
	}

	// Clear required_actions, clear verified_time -> storageNotFoundError even when ScopeEmail is omitted!
	if _, err := client.User.UpdateOneID("u-valid").SetRequiredActions([]string{}).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.LoginIdentifier.UpdateOneID("li-valid").ClearVerifiedTime().Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := storage.populateUserinfo(ctx, &oidc.UserInfo{}, "u-valid", "", []string{oidc.ScopeOpenID}); !isStorageNotFound(err) {
		t.Fatalf("populateUserinfo(unverified email without email scope) = %v, want storageNotFoundError", err)
	}

	// Restore verified_time, soft-delete user -> storageNotFoundError.
	if _, err := client.LoginIdentifier.UpdateOneID("li-valid").SetVerifiedTime(now).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.User.UpdateOneID("u-valid").SetDeleteTime(now).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := storage.populateUserinfo(ctx, &oidc.UserInfo{}, "u-valid", "", []string{oidc.ScopeOpenID}); !isStorageNotFound(err) {
		t.Fatalf("populateUserinfo(soft-deleted) = %v, want storageNotFoundError", err)
	}
}

func TestOIDCStorageCompleteAuthRequestAndSaveAuthCodeDelegateToOAuthRepo(t *testing.T) {
	client := newSQLiteOIDCClient(t)
	storage := &OIDCStorage{
		client: client,
		tokens: stubOAuthRepo{completeErr: biz.ErrOAuthGrantInvalid, saveCodeErr: biz.ErrOAuthGrantInvalid},
		now:    time.Now,
	}

	if _, err := storage.CompleteAuthRequest(t.Context(), "req-1", "u-1", "login-1", "owner-hash"); !isStorageNotFound(err) {
		t.Fatalf("CompleteAuthRequest(ErrOAuthGrantInvalid) = %v, want storageNotFoundError", err)
	}
	if err := storage.SaveAuthCode(t.Context(), "req-1", "raw-code"); !isStorageNotFound(err) {
		t.Fatalf("SaveAuthCode(ErrOAuthGrantInvalid) = %v, want storageNotFoundError", err)
	}
}

func TestGroupsScopeOnlyForTrustedClientsAndNeverCIMD(t *testing.T) {
	client := newSQLiteOIDCClient(t)
	ctx := t.Context()
	now := time.Now().UTC()
	wantGroups := []string{"project:p1:can_manage_devops", "project:p2:can_view_devops"}
	var calls int
	var gotClientID string
	resolver := func(_ context.Context, _ string, clientID string) ([]string, error) {
		calls++
		gotClientID = clientID
		return slices.Clone(wantGroups), nil
	}
	storage := &OIDCStorage{client: client, now: time.Now}
	WithGroupsResolver(resolver)(storage)

	if _, err := client.User.Create().
		SetID("u-grp").
		SetStatus(biz.UserStatusActive).
		SetEtag("etag-1").
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.LoginIdentifier.Create().
		SetID("li-grp").
		SetUserID("u-grp").
		SetType(biz.LoginIdentifierEmail).
		SetCanonicalValue("grp@example.com").
		SetDisplayValue("grp@example.com").
		SetVerifiedTime(now).
		Save(ctx); err != nil {
		t.Fatal(err)
	}

	// Without groups scope: resolver must NOT be called and claims must NOT contain groups.
	infoNoGroups := &oidc.UserInfo{}
	if err := storage.populateUserinfo(ctx, infoNoGroups, "u-grp", "console", []string{oidc.ScopeOpenID, oidc.ScopeEmail}); err != nil {
		t.Fatalf("populateUserinfo without groups error = %v", err)
	}
	if calls != 0 {
		t.Fatalf("expected 0 resolver calls without groups scope, got %d", calls)
	}
	if _, exists := infoNoGroups.Claims[ScopeGroups]; exists {
		t.Fatalf("unexpected groups claim without groups scope: %#v", infoNoGroups.Claims)
	}

	// With groups scope: groups claim is populated from GroupsResolver with clientID forwarded.
	infoWithGroups := &oidc.UserInfo{}
	if err := storage.populateUserinfo(ctx, infoWithGroups, "u-grp", "argocd", []string{oidc.ScopeOpenID, ScopeGroups}); err != nil {
		t.Fatalf("populateUserinfo with groups error = %v", err)
	}
	if calls != 1 || gotClientID != "argocd" {
		t.Fatalf("resolver calls=%d clientID=%q, want 1 argocd", calls, gotClientID)
	}
	gotGroups, ok := infoWithGroups.Claims[ScopeGroups].([]string)
	if !ok || !slices.Equal(gotGroups, wantGroups) {
		t.Fatalf("groups claim = %#v, want %#v", infoWithGroups.Claims[ScopeGroups], wantGroups)
	}

	// External CIMD clients never inherit or receive groups scope even if explicitly declared.
	cimdCli := newCIMDClient(&cimd.Metadata{
		ClientID:     "https://external.example.com/client.json",
		RedirectURIs: []string{"https://external.example.com/cb"},
		Scope:        "openid profile email groups",
	})
	if cimdCli.IsScopeAllowed(ScopeGroups) {
		t.Fatalf("CIMD client must not allow groups scope")
	}
	cimdDefault := newCIMDClient(&cimd.Metadata{
		ClientID:     "https://external.example.com/default.json",
		RedirectURIs: []string{"https://external.example.com/cb"},
	})
	if cimdDefault.IsScopeAllowed(ScopeGroups) {
		t.Fatalf("CIMD default scopes must not include groups scope")
	}

	// Untrusted OAuth clients cannot configure groups scope; trusted clients can.
	appType := identityv1.ApplicationType_APPLICATION_TYPE_WEB
	authMethod := identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC
	baseClient := &identityv1.OAuthClient{
		DisplayName:             proto.String("Test Client"),
		ApplicationType:         &appType,
		TokenEndpointAuthMethod: &authMethod,
		RedirectUris:            []string{"https://app.example.com/cb"},
		AllowedGrantTypes:       []string{biz.GrantTypeAuthorizationCode},
		AllowedScopes:           []string{"openid", biz.OIDCScopeGroups},
		Trusted:                 proto.Bool(false),
	}
	if _, err := biz.ValidateAndNormalizeOAuthClient("untrusted-cli", baseClient, identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); !errors.Is(err, biz.ErrInvalidClientConfig) {
		t.Fatalf("expected ErrInvalidClientConfig for untrusted client requesting groups, got %v", err)
	}
	baseClient.Trusted = proto.Bool(true)
	if _, err := biz.ValidateAndNormalizeOAuthClient("trusted-cli", baseClient, identityv1.ClientSource_CLIENT_SOURCE_STATIC, identityv1.ClientStatus_CLIENT_STATUS_ACTIVE); err != nil {
		t.Fatalf("expected trusted client with groups scope to validate, got %v", err)
	}
}
