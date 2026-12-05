package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	identityauthn "github.com/Servora-Kit/plateau/app/identity/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	sessionauthn "github.com/Servora-Kit/plateau/security/authn/session"
	sessions "github.com/Servora-Kit/plateau/security/session"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	"github.com/go-kratos/kratos/v3/transport"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubOAuthClientRepo struct {
	clients map[string]*identityv1.OAuthClient
}

func newStubOAuthClientRepo() *stubOAuthClientRepo {
	return &stubOAuthClientRepo{clients: make(map[string]*identityv1.OAuthClient)}
}

func (r *stubOAuthClientRepo) Create(_ context.Context, c *identityv1.OAuthClient, sec *identityv1.OAuthClientSecret, _ string, now time.Time) (*identityv1.OAuthClient, error) {
	if _, exists := r.clients[c.GetClientId()]; exists {
		return nil, biz.ErrAlreadyExists
	}
	cloned := proto.CloneOf(c)
	cloned.Etag = "etag-1"
	cloned.CreateTime = timestamppb.New(now)
	cloned.UpdateTime = timestamppb.New(now)
	if sec != nil {
		s := proto.CloneOf(sec)
		s.CreateTime = timestamppb.New(now)
		cloned.Secrets = []*identityv1.OAuthClientSecret{s}
	}
	r.clients[cloned.GetClientId()] = cloned
	return proto.CloneOf(cloned), nil
}

func (r *stubOAuthClientRepo) Get(_ context.Context, id string) (*identityv1.OAuthClient, error) {
	c, ok := r.clients[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.CloneOf(c), nil
}

func (r *stubOAuthClientRepo) List(_ context.Context, q corecrud.ListQuery) (corecrud.ListResult[*identityv1.OAuthClient], error) {
	items := make([]*identityv1.OAuthClient, 0, len(r.clients))
	for _, c := range r.clients {
		items = append(items, proto.CloneOf(c))
	}
	total := int64(len(items))
	return corecrud.NewListResult(q, items, "", &total)
}

func (r *stubOAuthClientRepo) Update(_ context.Context, id string, patch *identityv1.OAuthClient, mask *fieldmaskpb.FieldMask, etag string, now time.Time) (*identityv1.OAuthClient, error) {
	c, ok := r.clients[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if c.GetEtag() != etag {
		return nil, biz.ErrMutationMiss
	}
	for _, p := range mask.GetPaths() {
		if p == "display_name" {
			c.DisplayName = patch.DisplayName
		}
	}
	c.Etag = "etag-2"
	c.UpdateTime = timestamppb.New(now)
	return proto.CloneOf(c), nil
}

func (r *stubOAuthClientRepo) UpdateStatus(_ context.Context, id, etag string, status identityv1.ClientStatus, now time.Time) (*identityv1.OAuthClient, error) {
	c, ok := r.clients[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if c.GetEtag() != etag {
		return nil, biz.ErrMutationMiss
	}
	c.Status = status
	c.Etag = "etag-3"
	c.UpdateTime = timestamppb.New(now)
	return proto.CloneOf(c), nil
}

func (r *stubOAuthClientRepo) Delete(_ context.Context, id, etag string, _ time.Time) error {
	c, ok := r.clients[id]
	if !ok {
		return biz.ErrNotFound
	}
	if c.GetEtag() != etag {
		return biz.ErrMutationMiss
	}
	delete(r.clients, id)
	return nil
}

func (r *stubOAuthClientRepo) CreateSecret(_ context.Context, id string, seed *identityv1.OAuthClientSecret, _ string, now time.Time) (*identityv1.OAuthClientSecret, error) {
	c, ok := r.clients[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if len(c.Secrets) >= biz.MaxClientSecrets {
		return nil, biz.ErrSecretLimitExceeded
	}
	sec := proto.CloneOf(seed)
	sec.CreateTime = timestamppb.New(now)
	c.Secrets = append(c.Secrets, sec)
	return proto.CloneOf(sec), nil
}

func (r *stubOAuthClientRepo) DeleteSecret(_ context.Context, id, secID string, _ time.Time) error {
	c, ok := r.clients[id]
	if !ok {
		return biz.ErrNotFound
	}
	if c.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT && len(c.Secrets) <= 1 {
		return biz.ErrLastActiveSecret
	}
	for i, s := range c.Secrets {
		if s.GetSecretId() == secID {
			c.Secrets = slices.Delete(c.Secrets, i, i+1)
			return nil
		}
	}
	return biz.ErrNotFound
}

func TestOAuthClientServiceAllRPCsAndErrorMappings(t *testing.T) {
	repo := newStubOAuthClientRepo()
	repo.clients["admin"] = &identityv1.OAuthClient{
		Name:                    "oauthClients/admin",
		ClientId:                "admin",
		Source:                  identityv1.ClientSource_CLIENT_SOURCE_STATIC,
		Status:                  identityv1.ClientStatus_CLIENT_STATUS_ACTIVE,
		DisplayName:             new("Static Admin"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{biz.GrantTypeClientCredentials},
		Audiences:               []string{"identity"},
		Etag:                    "etag-static",
	}

	uc, err := biz.NewOAuthClientUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewOAuthClientService(uc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// Invalid slug -> INVALID_CONFIG (400).
	if _, err := svc.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClientId: "INVALID_SLUG",
		OauthClient: &identityv1.OAuthClient{
			DisplayName:             new("Bad"),
			ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
			TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum(),
			RedirectUris:            []string{"https://app.example.com/cb"},
			AllowedGrantTypes:       []string{biz.GrantTypeAuthorizationCode},
			AllowedScopes:           []string{"openid"},
		},
	}); !identityv1.IsClientErrorReasonInvalidConfig(err) {
		t.Fatalf("Register(bad slug) = %v, want INVALID_CONFIG", err)
	}

	// Register confidential client -> returns Client + one-time ClientSecret.
	regResp, err := svc.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClientId: "partner-app",
		OauthClient: &identityv1.OAuthClient{
			DisplayName:             new("Partner App"),
			ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
			TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
			RedirectUris:            []string{"https://partner.example.com/cb"},
			AllowedGrantTypes:       []string{biz.GrantTypeAuthorizationCode, biz.GrantTypeRefreshToken},
			AllowedScopes:           []string{"openid", "profile"},
		},
	})
	if err != nil || !strings.HasPrefix(regResp.GetClientSecret(), "pcs_") || regResp.GetClient().GetName() != "oauthClients/partner-app" {
		t.Fatalf("RegisterOAuthClient() = (%+v, %v)", regResp, err)
	}

	// Duplicate ID -> ALREADY_EXISTS (409).
	if _, err := svc.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClientId: "partner-app",
		OauthClient: &identityv1.OAuthClient{
			DisplayName:             new("Dup"),
			ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
			TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
			RedirectUris:            []string{"https://partner.example.com/cb"},
			AllowedGrantTypes:       []string{biz.GrantTypeAuthorizationCode},
			AllowedScopes:           []string{"openid"},
		},
	}); !identityv1.IsClientErrorReasonAlreadyExists(err) {
		t.Fatalf("Register(duplicate) = %v, want ALREADY_EXISTS", err)
	}

	// Static client modification -> STATIC_CLIENT_IMMUTABLE (403).
	if _, err := svc.DisableOAuthClient(ctx, &identityv1.DisableOAuthClientRequest{Name: "oauthClients/admin"}); !identityv1.IsClientErrorReasonStaticClientImmutable(err) {
		t.Fatalf("Disable(static) = %v, want STATIC_CLIENT_IMMUTABLE", err)
	}

	// Get & List.
	got, err := svc.GetOAuthClient(ctx, &identityv1.GetOAuthClientRequest{Name: "oauthClients/partner-app"})
	if err != nil || got.GetDisplayName() != "Partner App" {
		t.Fatalf("GetOAuthClient() = (%+v, %v)", got, err)
	}
	listed, err := svc.ListOAuthClients(ctx, &identityv1.ListOAuthClientsRequest{IncludeTotal: true})
	if err != nil || listed.GetTotalSize() != 2 {
		t.Fatalf("ListOAuthClients() = (%+v, %v)", listed, err)
	}

	// Update with stale etag -> ETAG_MISMATCH (409); valid etag succeeds.
	if _, err := svc.UpdateOAuthClient(ctx, &identityv1.UpdateOAuthClientRequest{
		OauthClient: &identityv1.OAuthClient{Name: "oauthClients/partner-app", DisplayName: new("New"), Etag: "stale"},
		UpdateMask:  &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	}); !identityv1.IsClientErrorReasonEtagMismatch(err) {
		t.Fatalf("Update(stale etag) = %v, want ETAG_MISMATCH", err)
	}
	updated, err := svc.UpdateOAuthClient(ctx, &identityv1.UpdateOAuthClientRequest{
		OauthClient: &identityv1.OAuthClient{Name: "oauthClients/partner-app", DisplayName: new("Partner App v2"), Etag: got.GetEtag()},
		UpdateMask:  &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})
	if err != nil || updated.GetDisplayName() != "Partner App v2" {
		t.Fatalf("UpdateOAuthClient() = (%+v, %v)", updated, err)
	}

	// Secret rotation: deleting last active -> LAST_ACTIVE_SECRET (409); create 2nd then delete 1st succeeds.
	firstSecID := updated.GetSecrets()[0].GetSecretId()
	if _, err := svc.DeleteOAuthClientSecret(ctx, &identityv1.DeleteOAuthClientSecretRequest{
		Name: "oauthClients/partner-app", SecretId: firstSecID,
	}); !identityv1.IsClientErrorReasonLastActiveSecret(err) {
		t.Fatalf("DeleteSecret(last) = %v, want LAST_ACTIVE_SECRET", err)
	}
	newSecResp, err := svc.CreateOAuthClientSecret(ctx, &identityv1.CreateOAuthClientSecretRequest{
		Name: "oauthClients/partner-app", SecretName: "Rotated",
	})
	if err != nil || !strings.HasPrefix(newSecResp.GetSecretValue(), "pcs_") {
		t.Fatalf("CreateOAuthClientSecret() = (%+v, %v)", newSecResp, err)
	}
	if _, err := svc.DeleteOAuthClientSecret(ctx, &identityv1.DeleteOAuthClientSecretRequest{
		Name: "oauthClients/partner-app", SecretId: firstSecID,
	}); err != nil {
		t.Fatalf("DeleteOAuthClientSecret() = %v", err)
	}

	// Disable -> Enable -> Delete -> Get returns NOT_FOUND (404).
	disabled, err := svc.DisableOAuthClient(ctx, &identityv1.DisableOAuthClientRequest{Name: "oauthClients/partner-app", Etag: updated.GetEtag()})
	if err != nil || disabled.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
		t.Fatalf("DisableOAuthClient() = (%+v, %v)", disabled, err)
	}
	enabled, err := svc.EnableOAuthClient(ctx, &identityv1.EnableOAuthClientRequest{Name: "oauthClients/partner-app", Etag: disabled.GetEtag()})
	if err != nil || enabled.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_ACTIVE {
		t.Fatalf("EnableOAuthClient() = (%+v, %v)", enabled, err)
	}
	if _, err := svc.DeleteOAuthClient(ctx, &identityv1.DeleteOAuthClientRequest{Name: "oauthClients/partner-app", Etag: enabled.GetEtag()}); err != nil {
		t.Fatalf("DeleteOAuthClient() = %v", err)
	}
	if _, err := svc.GetOAuthClient(ctx, &identityv1.GetOAuthClientRequest{Name: "oauthClients/partner-app"}); !identityv1.IsClientErrorReasonNotFound(err) {
		t.Fatalf("Get(deleted) = %v, want NOT_FOUND", err)
	}

	// ServiceAccount client: skip_initial_secret=true, 0-secret update, and deleting final secret to 0.
	const saID = "01912345-6789-7abc-8def-0123456789ab"
	saReg, err := svc.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClientId:     "sa_" + saID,
		SkipInitialSecret: true,
		OauthClient: &identityv1.OAuthClient{
			DisplayName:             new("SA Bot"),
			ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
			TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
			AllowedGrantTypes:       []string{biz.GrantTypeClientCredentials},
			Audiences:               []string{"https://api.plateau.localhost"},
			ActorType:               identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
			SubjectId:               new(saID),
		},
	})
	if err != nil || saReg.GetClientSecret() != "" || len(saReg.GetClient().GetSecrets()) != 0 {
		t.Fatalf("RegisterOAuthClient(SA) = (%+v, %v)", saReg, err)
	}
	saUpd, err := svc.UpdateOAuthClient(ctx, &identityv1.UpdateOAuthClientRequest{
		OauthClient: &identityv1.OAuthClient{Name: saReg.GetClient().GetName(), DisplayName: new("SA Bot v2"), Etag: saReg.GetClient().GetEtag()},
		UpdateMask:  &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})
	if err != nil || saUpd.GetDisplayName() != "SA Bot v2" {
		t.Fatalf("UpdateOAuthClient(SA 0 secrets) = (%+v, %v)", saUpd, err)
	}
	saSec, err := svc.CreateOAuthClientSecret(ctx, &identityv1.CreateOAuthClientSecretRequest{
		Name: saUpd.GetName(), SecretName: "CI Key",
	})
	if err != nil || !strings.HasPrefix(saSec.GetSecretValue(), "pcs_") {
		t.Fatalf("CreateOAuthClientSecret(SA) = (%+v, %v)", saSec, err)
	}
	if _, err := svc.DeleteOAuthClientSecret(ctx, &identityv1.DeleteOAuthClientSecretRequest{
		Name: saUpd.GetName(), SecretId: saSec.GetSecret().GetSecretId(),
	}); err != nil {
		t.Fatalf("DeleteOAuthClientSecret(SA down to 0) = %v", err)
	}
}

func TestConsentAndAuthorizedAppsServiceEndpoints(t *testing.T) {
	userID := "01912345-6789-7abc-8def-0123456789ab"
	email := "alice@example.com"
	users := &stubUserRepo{user: &identityv1.User{
		Name: "users/" + userID, UserId: userID, Email: &email,
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE, EmailVerified: true, Etag: "etag-1",
	}}
	creds := new(stubCredentialRepo)
	sessRepo := &stubSessionRepo{session: &biz.LoginSession{
		ID: "login-1", UserID: userID, AMR: []string{"pwd"}, AuthTime: time.Now().UTC(),
	}}
	const ownerToken = "svc-consent-owner"
	consents := &stubConsentRepo{
		pending: &stubConsentPending{
			view: &identityv1.ConsentView{
				RequestId:       "req-svc-1",
				ClientId:        "ext-app",
				ClientName:      "External App",
				LogoUri:         "https://ext.example.com/logo.png",
				RequestedScopes: []string{"openid", "profile"},
			},
			ownerHash:   biz.HashOpaqueSecret(ownerToken),
			redirectURI: "https://ext.example.com/cb",
			state:       "st-svc",
		},
		apps: []*identityv1.AuthorizedApp{
			{ClientId: "ext-app", ClientName: "External App", GrantedScopes: []string{"openid", "profile"}},
		},
	}

	sessUC, err := biz.NewSessionUsecase(users, sessRepo)
	if err != nil {
		t.Fatal(err)
	}
	authnUC, err := biz.NewAuthenticationUsecase(&identityconf.Identity{}, &identityconf.OIDC{Issuer: proto.String("https://id.example")}, users, creds, sessUC, newStubAuthFlowRepo(users, creds, sessRepo), consents, stubIdpRepo{}, stubFederationRepo{})
	if err != nil {
		t.Fatal(err)
	}
	accUC, err := biz.NewAccountUsecase(&identityconf.Identity{}, users, creds, stubVerifyRepo{}, stubResetRepo{}, consents, stubFederationRepo{}, stubCAP{}, stubMailer{}, &corepb.App{ExternalUrl: "https://id.example"})
	if err != nil {
		t.Fatal(err)
	}

	manager := scs.New()
	manager.Store = memstore.New()
	authnSvc, err := NewAuthnService(authnUC, manager)
	if err != nil {
		t.Fatal(err)
	}
	accSvc, err := NewAccountService(accUC, manager)
	if err != nil {
		t.Fatal(err)
	}

	var baseCtx context.Context
	sessions.LoadAndSave(manager)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		baseCtx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	manager.Put(baseCtx, identityauthn.LoginReferenceKey, "login-1")
	manager.Put(baseCtx, identityauthn.AuthFlowOwnerKey, ownerToken)

	sessionAuthn, err := identityauthn.NewSessionAuthenticator(sessUC, manager)
	if err != nil {
		t.Fatal(err)
	}
	authnMW := sessionauthn.Server(sessionAuthn, security.WithRulesFuncs(identityv1.AuthnRules))

	callAuthed := func(op string, fn func(context.Context) (any, error)) (any, error) {
		trCtx := transport.NewServerContext(baseCtx, stubServerTransport{op: op})
		return authnMW(func(authedCtx context.Context, _ any) (any, error) {
			return fn(authedCtx)
		})(trCtx, nil)
	}

	viewAny, err := callAuthed(identityv1.OperationAuthnServiceGetConsentView, func(c context.Context) (any, error) {
		return authnSvc.GetConsentView(c, &identityv1.GetConsentViewRequest{RequestId: "req-svc-1"})
	})
	if err != nil {
		t.Fatalf("GetConsentView() error = %v", err)
	}
	if viewAny.(*identityv1.GetConsentViewResponse).GetConsent().GetClientName() != "External App" {
		t.Fatalf("GetConsentView() = %+v", viewAny)
	}

	approveAny, err := callAuthed(identityv1.OperationAuthnServiceSubmitConsentDecision, func(c context.Context) (any, error) {
		return authnSvc.SubmitConsentDecision(c, &identityv1.SubmitConsentDecisionRequest{RequestId: "req-svc-1", Approved: true})
	})
	if err != nil || approveAny.(*identityv1.SubmitConsentDecisionResponse).GetRedirectUri() != "/authorize/callback?id=req-svc-1" {
		t.Fatalf("SubmitConsentDecision(approve) = (%+v, %v)", approveAny, err)
	}

	denyAny, err := callAuthed(identityv1.OperationAuthnServiceSubmitConsentDecision, func(c context.Context) (any, error) {
		return authnSvc.SubmitConsentDecision(c, &identityv1.SubmitConsentDecisionRequest{RequestId: "req-svc-1", Approved: false})
	})
	if err != nil {
		t.Fatalf("SubmitConsentDecision(deny) error = %v", err)
	}
	parsedDeny, err := url.Parse(denyAny.(*identityv1.SubmitConsentDecisionResponse).GetRedirectUri())
	if err != nil || parsedDeny.Query().Get("error") != "access_denied" || parsedDeny.Query().Get("iss") != "https://id.example" {
		t.Fatalf("SubmitConsentDecision(deny) = %+v", denyAny)
	}

	listAny, err := callAuthed(identityv1.OperationAccountServiceListAuthorizedApps, func(c context.Context) (any, error) {
		return accSvc.ListAuthorizedApps(c, &identityv1.ListAuthorizedAppsRequest{})
	})
	if err != nil || len(listAny.(*identityv1.ListAuthorizedAppsResponse).GetApplications()) != 1 {
		t.Fatalf("ListAuthorizedApps() = (%+v, %v)", listAny, err)
	}

	if _, err := callAuthed(identityv1.OperationAccountServiceRevokeAuthorizedApp, func(c context.Context) (any, error) {
		return accSvc.RevokeAuthorizedApp(c, &identityv1.RevokeAuthorizedAppRequest{ClientId: "ext-app"})
	}); err != nil || !slices.Equal(consents.revoked, []string{"ext-app"}) {
		t.Fatalf("RevokeAuthorizedApp() err=%v revoked=%v", err, consents.revoked)
	}
}
