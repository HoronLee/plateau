package service

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	accountpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/account/v1"
	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/conf/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	oidcconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/oidc/conf/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	iamauthn "github.com/Servora-Kit/plateau/app/iam/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	sessionauthn "github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/password"
	sessions "github.com/Servora-Kit/plateau/security/session"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	"github.com/go-kratos/kratos/v3/transport"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type memIdpRepo struct {
	records map[string]*biz.IdentityProviderSecretRecord
}

func newMemIdpRepo() *memIdpRepo {
	return &memIdpRepo{records: make(map[string]*biz.IdentityProviderSecretRecord)}
}

func (r *memIdpRepo) Create(_ context.Context, p *iamidpv1.IdentityProvider, ct []byte, prefix string, now time.Time) (*iamidpv1.IdentityProvider, error) {
	if _, exists := r.records[p.GetIdpId()]; exists {
		return nil, biz.ErrAlreadyExists
	}
	cloned := proto.CloneOf(p)
	cloned.ClientSecret = nil
	cloned.ClientSecretPrefix = prefix
	cloned.CreateTime = timestamppb.New(now)
	cloned.UpdateTime = timestamppb.New(now)
	cloned.Etag = "etag-1"
	r.records[cloned.GetIdpId()] = &biz.IdentityProviderSecretRecord{
		Provider:               proto.CloneOf(cloned),
		ClientSecretCiphertext: slices.Clone(ct),
	}
	return cloned, nil
}

func (r *memIdpRepo) Get(_ context.Context, id string) (*iamidpv1.IdentityProvider, error) {
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.CloneOf(rec.Provider), nil
}

func (r *memIdpRepo) GetWithCiphertext(_ context.Context, id string) (*biz.IdentityProviderSecretRecord, error) {
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &biz.IdentityProviderSecretRecord{
		Provider:               proto.CloneOf(rec.Provider),
		ClientSecretCiphertext: slices.Clone(rec.ClientSecretCiphertext),
	}, nil
}

func (r *memIdpRepo) List(_ context.Context, q corecrud.ListQuery) (corecrud.ListResult[*iamidpv1.IdentityProvider], error) {
	items := make([]*iamidpv1.IdentityProvider, 0, len(r.records))
	for _, rec := range r.records {
		items = append(items, proto.CloneOf(rec.Provider))
	}
	total := int64(len(items))
	return corecrud.NewListResult(q, items, "", &total)
}

func (r *memIdpRepo) ListPublicActive(_ context.Context) ([]*authnpb.ExternalIdentityProvider, error) {
	var out []*authnpb.ExternalIdentityProvider
	for _, rec := range r.records {
		if rec.Provider.GetStatus() == iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE {
			out = append(out, &authnpb.ExternalIdentityProvider{
				IdpId:       rec.Provider.GetIdpId(),
				DisplayName: rec.Provider.GetDisplayName(),
				Template:    rec.Provider.GetTemplate(),
				LogoUri:     rec.Provider.GetLogoUri(),
			})
		}
	}
	return out, nil
}

func (r *memIdpRepo) Update(_ context.Context, id string, patch *iamidpv1.IdentityProvider, _ *fieldmaskpb.FieldMask, ct []byte, prefix, etag string, now time.Time) (*iamidpv1.IdentityProvider, error) {
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if rec.Provider.GetEtag() != etag {
		return nil, biz.ErrMutationMiss
	}
	cloned := proto.CloneOf(patch)
	cloned.ClientSecret = nil
	cloned.CreateTime = rec.Provider.GetCreateTime()
	cloned.UpdateTime = timestamppb.New(now)
	cloned.Etag = rec.Provider.GetEtag() + "-u"
	if len(ct) > 0 {
		cloned.ClientSecretPrefix = prefix
		rec.ClientSecretCiphertext = slices.Clone(ct)
	} else {
		cloned.ClientSecretPrefix = rec.Provider.GetClientSecretPrefix()
	}
	rec.Provider = proto.CloneOf(cloned)
	return cloned, nil
}

func (r *memIdpRepo) UpdateStatus(_ context.Context, id, etag string, status iamidpv1.IdentityProviderStatus, now time.Time) (*iamidpv1.IdentityProvider, error) {
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if rec.Provider.GetEtag() != etag {
		return nil, biz.ErrMutationMiss
	}
	rec.Provider.Status = status
	rec.Provider.Etag = rec.Provider.GetEtag() + "-s"
	rec.Provider.UpdateTime = timestamppb.New(now)
	return proto.CloneOf(rec.Provider), nil
}

func (r *memIdpRepo) Delete(_ context.Context, id, etag string, _ time.Time) error {
	rec, ok := r.records[id]
	if !ok {
		return biz.ErrNotFound
	}
	if rec.Provider.GetEtag() != etag {
		return biz.ErrMutationMiss
	}
	delete(r.records, id)
	return nil
}

type memFederationRepo struct {
	flows      *stubAuthFlowRepo
	sessions   *stubSessionRepo
	users      *stubUserRepo
	identities []*accountpb.ExternalIdentity
	available  []*authnpb.ExternalIdentityProvider
	unlinkErr  error
}

func (f *memFederationRepo) CompleteLoginCallback(context.Context, string, string, string, biz.ExternalIdentity, time.Duration, time.Time) (*authnpb.AuthFlow, *biz.LoginSession, string, error) {
	return nil, nil, "", biz.ErrAuthFlowInvalidated
}

func (f *memFederationRepo) ConfirmIdpLink(_ context.Context, flowID, _ string, _ biz.PasswordCredential, _ time.Duration, now time.Time) (*authnpb.AuthFlow, *biz.LoginSession, error) {
	snap := f.flows.flows[flowID]
	u := f.users.user
	amr := []string{biz.AMRFederated, biz.AMRPassword}
	login := &biz.LoginSession{ID: "fed-pwd-login", UserID: u.GetUserId(), AMR: amr, AuthTime: now}
	f.sessions.session = login
	done := &authnpb.AuthFlow{
		FlowId:       flowID,
		State:        authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED,
		CompletedAmr: amr,
		Email:        u.GetEmail(),
		ExpiresTime:  proto.CloneOf(snap.Flow.GetExpiresTime()),
		ContinueUrl:  "/account/",
		User:         proto.CloneOf(u),
	}
	snap.Status = biz.AuthFlowStatusCompleted
	snap.Flow = proto.CloneOf(done)
	return done, login, nil
}

func (f *memFederationRepo) CanStartLink(context.Context, string, string) error { return nil }
func (f *memFederationRepo) LinkUserIdentity(context.Context, string, string, string, biz.ExternalIdentity, time.Time) error {
	return nil
}
func (f *memFederationRepo) ListUserIdentities(context.Context, string) ([]*accountpb.ExternalIdentity, []*authnpb.ExternalIdentityProvider, error) {
	return f.identities, f.available, nil
}
func (f *memFederationRepo) UnlinkUserIdentity(context.Context, string, string, time.Time) error {
	return f.unlinkErr
}

func TestIdentityProviderServiceAllRPCsAndErrorMappings(t *testing.T) {
	t.Parallel()

	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	aead, err := biz.NewSecretAEADFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	repo := newMemIdpRepo()
	uc, err := biz.NewIdentityProviderUsecase(repo, aead, &corepb.App{ExternalUrl: "https://iam.example"})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewIdentityProviderService(uc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// Invalid slug -> INVALID_CONFIG (400).
	if _, err := svc.CreateIdentityProvider(ctx, &iamidpv1.CreateIdentityProviderRequest{
		IdentityProviderId: "BAD_SLUG",
		IdentityProvider: &iamidpv1.IdentityProvider{
			Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
			DisplayName:  new("GitHub"),
			ClientId:     new("gh-cid"),
			ClientSecret: new("gho_secret_value_12345"),
		},
	}); !iamidpv1.IsIdentityProviderErrorReasonInvalidConfig(err) {
		t.Fatalf("Create(bad slug) = %v, want INVALID_CONFIG", err)
	}

	// Create valid GITHUB provider -> strips client_secret from response while returning prefix & callback_url.
	created, err := svc.CreateIdentityProvider(ctx, &iamidpv1.CreateIdentityProviderRequest{
		IdentityProviderId: "github",
		IdentityProvider: &iamidpv1.IdentityProvider{
			Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
			DisplayName:  new("GitHub"),
			ClientId:     new("gh-cid"),
			ClientSecret: new("gho_secret_value_12345"),
		},
	})
	if err != nil {
		t.Fatalf("CreateIdentityProvider() error = %v", err)
	}
	if created.GetClientSecret() != "" || !created.GetHasClientSecret() || created.GetClientSecretPrefix() != "gho_••••" || !strings.HasSuffix(created.GetCallbackUrl(), "/v1/iam/authn/idp/github/callback") {
		t.Fatalf("CreateIdentityProvider() response = %+v", created)
	}

	// Duplicate -> ALREADY_EXISTS (409).
	if _, err := svc.CreateIdentityProvider(ctx, &iamidpv1.CreateIdentityProviderRequest{
		IdentityProviderId: "github",
		IdentityProvider: &iamidpv1.IdentityProvider{
			Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
			DisplayName:  new("GitHub Dup"),
			ClientId:     new("gh-cid"),
			ClientSecret: new("gho_secret_value_12345"),
		},
	}); !iamidpv1.IsIdentityProviderErrorReasonAlreadyExists(err) {
		t.Fatalf("Create(duplicate) = %v, want ALREADY_EXISTS", err)
	}

	// Get & List.
	got, err := svc.GetIdentityProvider(ctx, &iamidpv1.GetIdentityProviderRequest{Name: "identityProviders/github"})
	if err != nil || got.GetDisplayName() != "GitHub" {
		t.Fatalf("GetIdentityProvider() = (%+v, %v)", got, err)
	}
	listed, err := svc.ListIdentityProviders(ctx, &iamidpv1.ListIdentityProvidersRequest{IncludeTotal: true})
	if err != nil || listed.GetTotalSize() != 1 {
		t.Fatalf("ListIdentityProviders() = (%+v, %v)", listed, err)
	}

	// Update stale etag -> ETAG_MISMATCH; valid update without client_secret succeeds.
	if _, err := svc.UpdateIdentityProvider(ctx, &iamidpv1.UpdateIdentityProviderRequest{
		IdentityProvider: &iamidpv1.IdentityProvider{Name: "identityProviders/github", DisplayName: new("GitHub v2"), Etag: "stale"},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	}); !iamidpv1.IsIdentityProviderErrorReasonEtagMismatch(err) {
		t.Fatalf("Update(stale etag) = %v, want ETAG_MISMATCH", err)
	}
	updated, err := svc.UpdateIdentityProvider(ctx, &iamidpv1.UpdateIdentityProviderRequest{
		IdentityProvider: &iamidpv1.IdentityProvider{Name: "identityProviders/github", DisplayName: new("GitHub v2"), Etag: got.GetEtag()},
		UpdateMask:       &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})
	if err != nil || updated.GetDisplayName() != "GitHub v2" {
		t.Fatalf("UpdateIdentityProvider() = (%+v, %v)", updated, err)
	}

	// Enable when already active -> INVALID_STATE (409).
	if _, err := svc.EnableIdentityProvider(ctx, &iamidpv1.EnableIdentityProviderRequest{Name: "identityProviders/github", Etag: updated.GetEtag()}); !iamidpv1.IsIdentityProviderErrorReasonInvalidState(err) {
		t.Fatalf("Enable(active) = %v, want INVALID_STATE", err)
	}

	// Disable -> Enable -> Delete -> Get NOT_FOUND.
	disabled, err := svc.DisableIdentityProvider(ctx, &iamidpv1.DisableIdentityProviderRequest{Name: "identityProviders/github", Etag: updated.GetEtag()})
	if err != nil || disabled.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED {
		t.Fatalf("DisableIdentityProvider() = (%+v, %v)", disabled, err)
	}
	enabled, err := svc.EnableIdentityProvider(ctx, &iamidpv1.EnableIdentityProviderRequest{Name: "identityProviders/github", Etag: disabled.GetEtag()})
	if err != nil || enabled.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE {
		t.Fatalf("EnableIdentityProvider() = (%+v, %v)", enabled, err)
	}
	if _, err := svc.DeleteIdentityProvider(ctx, &iamidpv1.DeleteIdentityProviderRequest{Name: "identityProviders/github", Etag: enabled.GetEtag()}); err != nil {
		t.Fatalf("DeleteIdentityProvider() error = %v", err)
	}
	if _, err := svc.GetIdentityProvider(ctx, &iamidpv1.GetIdentityProviderRequest{Name: "identityProviders/github"}); !iamidpv1.IsIdentityProviderErrorReasonNotFound(err) {
		t.Fatalf("Get(deleted) = %v, want NOT_FOUND", err)
	}
}

func TestAuthnAndAccountFederationServiceRPCs(t *testing.T) {
	t.Parallel()

	const pwdPlain = "correct horse battery staple"
	pwdHash, err := password.Hash(pwdPlain)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	userID := "01912345-6789-7abc-8def-0123456789cd"
	email := "federated@example.com"
	users := &stubUserRepo{user: &userpb.User{
		Name: "users/" + userID, UserId: userID, Email: &email,
		Status: userpb.UserStatus_USER_STATUS_ACTIVE, EmailVerified: true, Etag: "etag-1",
	}}
	creds := &stubCredentialRepo{}
	sessRepo := &stubSessionRepo{session: &biz.LoginSession{
		ID: "fed-login-1", UserID: userID, AMR: []string{biz.AMRFederated}, AuthTime: now,
	}}
	flowRepo := newStubAuthFlowRepo(users, creds, sessRepo)
	idpRepo := newMemIdpRepo()
	_, err = idpRepo.Create(t.Context(), &iamidpv1.IdentityProvider{
		Name:        "identityProviders/google",
		IdpId:       "google",
		Template:    iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
		Status:      iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE,
		DisplayName: new("Google"),
		Issuer:      new(biz.GoogleOIDCIssuer),
		ClientId:    new("google-cid"),
	}, []byte("ct"), "••••", now)
	if err != nil {
		t.Fatal(err)
	}

	fedRepo := &memFederationRepo{
		flows:    flowRepo,
		sessions: sessRepo,
		users:    users,
		identities: []*accountpb.ExternalIdentity{
			{IdpId: "google", DisplayName: "Google", ExternalEmail: email},
		},
		unlinkErr: biz.ErrLastLoginMethod,
	}

	sessUC, err := biz.NewSessionUsecase(users, sessRepo)
	if err != nil {
		t.Fatal(err)
	}
	authnUC, err := biz.NewAuthenticationUsecase(&iamconfpb.IAM{}, &oidcconfpb.OIDC{Issuer: proto.String("https://iam.example")}, users, creds, sessUC, flowRepo, new(stubConsentRepo), idpRepo, fedRepo)
	if err != nil {
		t.Fatal(err)
	}
	accUC, err := biz.NewAccountUsecase(&iamconfpb.IAM{}, users, creds, stubVerifyRepo{}, stubResetRepo{}, new(stubConsentRepo), fedRepo, stubCAP{}, stubMailer{}, &corepb.App{ExternalUrl: "https://iam.example"})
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

	// ListPublicIdentityProviders returns active Google connector.
	pubResp, err := authnSvc.ListPublicIdentityProviders(t.Context(), &authnpb.ListPublicIdentityProvidersRequest{})
	if err != nil || len(pubResp.GetIdentityProviders()) != 1 || pubResp.GetIdentityProviders()[0].GetIdpId() != "google" {
		t.Fatalf("ListPublicIdentityProviders() = (%+v, %v)", pubResp, err)
	}

	var baseCtx context.Context
	sessions.LoadAndSave(manager)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		baseCtx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	manager.Put(baseCtx, iamauthn.LoginReferenceKey, "fed-login-1")

	sessionAuthn, err := iamauthn.NewSessionAuthenticator(sessUC, manager)
	if err != nil {
		t.Fatal(err)
	}
	authnMW := sessionauthn.Server(sessionAuthn, security.WithRulesFuncs(accountpb.AuthnRules))
	callAcc := func(op string, fn func(context.Context) (any, error)) (any, error) {
		trCtx := transport.NewServerContext(baseCtx, stubServerTransport{op: op})
		return authnMW(func(authedCtx context.Context, _ any) (any, error) {
			return fn(authedCtx)
		})(trCtx, nil)
	}

	// Passwordless GetProfile reports has_password = false.
	profAny, err := callAcc(accountpb.OperationAccountServiceGetProfile, func(c context.Context) (any, error) {
		return accSvc.GetProfile(c, &accountpb.GetProfileRequest{})
	})
	if err != nil || profAny.(*accountpb.GetProfileResponse).GetHasPassword() {
		t.Fatalf("GetProfile(passwordless) = (%+v, %v)", profAny, err)
	}

	// ListExternalIdentities & UnlinkExternalIdentity LAST_LOGIN_METHOD (409).
	extAny, err := callAcc(accountpb.OperationAccountServiceListExternalIdentities, func(c context.Context) (any, error) {
		return accSvc.ListExternalIdentities(c, &accountpb.ListExternalIdentitiesRequest{})
	})
	if err != nil || len(extAny.(*accountpb.ListExternalIdentitiesResponse).GetIdentities()) != 1 {
		t.Fatalf("ListExternalIdentities() = (%+v, %v)", extAny, err)
	}
	if _, err := callAcc(accountpb.OperationAccountServiceUnlinkExternalIdentity, func(c context.Context) (any, error) {
		return accSvc.UnlinkExternalIdentity(c, &accountpb.UnlinkExternalIdentityRequest{IdpId: "google"})
	}); !accountpb.IsAccountErrorReasonLastLoginMethod(err) {
		t.Fatalf("UnlinkExternalIdentity(sole method) = %v, want LAST_LOGIN_METHOD", err)
	}

	// Passwordless DeleteAccount rejects mismatched confirm_email -> INVALID_CONFIRM_EMAIL (400).
	if _, err := callAcc(accountpb.OperationAccountServiceDeleteAccount, func(c context.Context) (any, error) {
		return accSvc.DeleteAccount(c, &accountpb.DeleteAccountRequest{ConfirmEmail: "mismatch@example.com"})
	}); !accountpb.IsAccountErrorReasonInvalidConfirmEmail(err) {
		t.Fatalf("DeleteAccount(mismatch email) = %v, want INVALID_CONFIRM_EMAIL", err)
	}

	// SetPassword establishes local password and flips GetProfile.has_password to true.
	if _, err := callAcc(accountpb.OperationAccountServiceSetPassword, func(c context.Context) (any, error) {
		return accSvc.SetPassword(c, &accountpb.SetPasswordRequest{NewPassword: pwdPlain})
	}); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	profAfterAny, err := callAcc(accountpb.OperationAccountServiceGetProfile, func(c context.Context) (any, error) {
		return accSvc.GetProfile(c, &accountpb.GetProfileRequest{})
	})
	if err != nil || !profAfterAny.(*accountpb.GetProfileResponse).GetHasPassword() {
		t.Fatalf("GetProfile(after SetPassword) = (%+v, %v)", profAfterAny, err)
	}

	// ConfirmIdpLink completes CONFIRM_IDP_LINK flow and establishes session with ["fed", "pwd"].
	creds.cred = &biz.PasswordCredential{
		UserID: userID, AuthenticatorID: "auth-1", PasswordAuthenticatorID: "pa-1",
		PasswordHash: pwdHash, ChangedTime: biz.NormalizeTimestamp(now),
	}
	const ownerToken = "confirm-link-owner-token"
	changed := biz.NormalizeTimestamp(now)
	flowRepo.flows["flow-confirm-1"] = &biz.AuthFlowSnapshot{
		Flow: &authnpb.AuthFlow{
			FlowId:          "flow-confirm-1",
			State:           authnpb.AuthFlowState_AUTH_FLOW_STATE_CONFIRM_IDP_LINK,
			Email:           email,
			ExpiresTime:     timestamppb.New(now.Add(20 * time.Minute)),
			StepExpiresTime: timestamppb.New(now.Add(10 * time.Minute)),
		},
		OwnerHash:               biz.HashOpaqueSecret(ownerToken),
		Status:                  biz.AuthFlowStatusActive,
		UserID:                  userID,
		UserEtag:                "etag-1",
		AuthenticatorID:         "auth-1",
		PasswordAuthenticatorID: "pa-1",
		PasswordChangedTime:     &changed,
		PendingIdpID:            "google",
	}
	manager.Put(baseCtx, iamauthn.AuthFlowOwnerKey, ownerToken)
	if _, err := authnSvc.ConfirmIdpLink(baseCtx, &authnpb.ConfirmIdpLinkRequest{
		FlowId:   "flow-confirm-1",
		Password: "wrong-password",
	}); !authnpb.IsAuthnErrorReasonInvalidCredentials(err) {
		t.Fatalf("ConfirmIdpLink(wrong password) = %v, want INVALID_CREDENTIALS", err)
	}
	confirmResp, err := authnSvc.ConfirmIdpLink(baseCtx, &authnpb.ConfirmIdpLinkRequest{
		FlowId:   "flow-confirm-1",
		Password: pwdPlain,
	})
	if err != nil || confirmResp.GetFlow().GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED {
		t.Fatalf("ConfirmIdpLink(valid) = (%+v, %v)", confirmResp, err)
	}
	if got := manager.GetString(baseCtx, iamauthn.LoginReferenceKey); got != "fed-pwd-login" {
		t.Fatalf("ConfirmIdpLink LoginReferenceKey = %q, want fed-pwd-login", got)
	}
}
