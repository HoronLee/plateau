package biz

import (
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	iamconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/conf/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func newTestSecretAEAD(t *testing.T) *SecretAEAD {
	t.Helper()
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	aead, err := NewSecretAEADFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

func TestIdentityProviderUsecaseTemplatesSecretRotationAndLifecycle(t *testing.T) {
	t.Parallel()

	repo := newFakeIdpRepo()
	aead := newTestSecretAEAD(t)
	uc, err := NewIdentityProviderUsecase(repo, aead, &corepb.App{ExternalUrl: "https://iam.example.com/"})
	if err != nil {
		t.Fatalf("NewIdentityProviderUsecase() error = %v", err)
	}
	plan := corecrud.MustBuildResourcePlan[*iamidpv1.IdentityProvider](iamidpv1.IdentityProviderCRUDDescriptor())
	ctx := t.Context()

	// 1. GENERIC_OIDC auto-generates idp_ slug, normalizes issuer, ensures openid scope, and encrypts secret.
	oidcPrepared, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC.Enum(),
		DisplayName:  new("Okta Workforce"),
		Issuer:       new("https://corp.okta.com/"),
		ClientId:     new("okta-client-id"),
		ClientSecret: new("okta_secret_value_12345"),
		Scopes:       []string{"profile", "email"},
	})
	if err != nil {
		t.Fatal(err)
	}
	createdOIDC, err := uc.CreateIdentityProvider(ctx, "", oidcPrepared)
	if err != nil {
		t.Fatalf("CreateIdentityProvider(GENERIC_OIDC) error = %v", err)
	}
	if !strings.HasPrefix(createdOIDC.GetIdpId(), "idp_") || len(createdOIDC.GetIdpId()) != 20 {
		t.Fatalf("auto-generated idp_id = %q", createdOIDC.GetIdpId())
	}
	if createdOIDC.GetIssuer() != "https://corp.okta.com" {
		t.Fatalf("normalized issuer = %q, want https://corp.okta.com", createdOIDC.GetIssuer())
	}
	if !slices.Equal(createdOIDC.GetScopes(), []string{"openid", "profile", "email"}) {
		t.Fatalf("scopes = %v, want [openid profile email]", createdOIDC.GetScopes())
	}
	if createdOIDC.GetClientSecret() != "" || !createdOIDC.GetHasClientSecret() || createdOIDC.GetClientSecretPrefix() != "okta••••" {
		t.Fatalf("secret projection = (secret=%q, has=%v, prefix=%q)", createdOIDC.GetClientSecret(), createdOIDC.GetHasClientSecret(), createdOIDC.GetClientSecretPrefix())
	}
	if wantCB := "https://iam.example.com/v1/iam/authn/idp/" + createdOIDC.GetIdpId() + "/callback"; createdOIDC.GetCallbackUrl() != wantCB {
		t.Fatalf("callback_url = %q, want %q", createdOIDC.GetCallbackUrl(), wantCB)
	}

	// 2. GOOGLE pins issuer to https://accounts.google.com; GITHUB clears issuer and defaults GitHub scopes.
	googlePrep, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
		DisplayName:  new("Google"),
		Issuer:       new("https://ignored.example.com"),
		ClientId:     new("google-cid"),
		ClientSecret: new("shortsec"),
	})
	if err != nil {
		t.Fatal(err)
	}
	googleIdp, err := uc.CreateIdentityProvider(ctx, "google", googlePrep)
	if err != nil {
		t.Fatalf("CreateIdentityProvider(GOOGLE) error = %v", err)
	}
	if googleIdp.GetIssuer() != GoogleOIDCIssuer || googleIdp.GetClientSecretPrefix() != "••••••••" {
		t.Fatalf("google provider = %+v", googleIdp)
	}

	githubPrep, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
		DisplayName:  new("GitHub"),
		Issuer:       new("https://ignored.example.com"),
		ClientId:     new("gh-cid"),
		ClientSecret: new("gho_secret_value_abcdef"),
	})
	if err != nil {
		t.Fatal(err)
	}
	githubIdp, err := uc.CreateIdentityProvider(ctx, "github", githubPrep)
	if err != nil {
		t.Fatalf("CreateIdentityProvider(GITHUB) error = %v", err)
	}
	if githubIdp.Issuer != nil || !slices.Equal(githubIdp.GetScopes(), []string{"read:user", "user:email"}) {
		t.Fatalf("github provider = %+v", githubIdp)
	}

	// 3. Update without client_secret in writeMask preserves existing ciphertext & prefix.
	updNoSecret, err := plan.PrepareUpdate(
		&iamidpv1.IdentityProvider{
			Name:        "identityProviders/github",
			DisplayName: new("GitHub Enterprise Cloud"),
			Etag:        githubIdp.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
		corecrud.UpdateOptions{Etag: githubIdp.GetEtag()},
	)
	if err != nil {
		t.Fatal(err)
	}
	afterRename, err := uc.UpdateIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("github"), updNoSecret)
	if err != nil {
		t.Fatalf("UpdateIdentityProvider(no secret) error = %v", err)
	}
	if afterRename.GetDisplayName() != "GitHub Enterprise Cloud" || afterRename.GetClientSecretPrefix() != "gho_••••" {
		t.Fatalf("afterRename = %+v", afterRename)
	}
	rtBeforeRotate, err := uc.ResolveActiveRuntime(ctx, "github")
	if err != nil || rtBeforeRotate.ClientSecret != "gho_secret_value_abcdef" {
		t.Fatalf("ResolveActiveRuntime before rotate = (%+v, %v)", rtBeforeRotate, err)
	}

	// 4. Update with empty client_secret in writeMask fails with ErrInvalidIdpConfig; non-empty rotates secret.
	updEmptySecret, err := plan.PrepareUpdate(
		&iamidpv1.IdentityProvider{
			Name:         "identityProviders/github",
			ClientSecret: new("   "),
			Etag:         afterRename.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"client_secret"}},
		corecrud.UpdateOptions{Etag: afterRename.GetEtag()},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("github"), updEmptySecret); !errors.Is(err, ErrInvalidIdpConfig) {
		t.Fatalf("UpdateIdentityProvider(empty secret) = %v, want ErrInvalidIdpConfig", err)
	}

	updRotate, err := plan.PrepareUpdate(
		&iamidpv1.IdentityProvider{
			Name:         "identityProviders/github",
			ClientSecret: new("rot_new_secret_987654"),
			Etag:         afterRename.GetEtag(),
		},
		&fieldmaskpb.FieldMask{Paths: []string{"client_secret"}},
		corecrud.UpdateOptions{Etag: afterRename.GetEtag()},
	)
	if err != nil {
		t.Fatal(err)
	}
	afterRotate, err := uc.UpdateIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("github"), updRotate)
	if err != nil || afterRotate.GetClientSecretPrefix() != "rot_••••" {
		t.Fatalf("UpdateIdentityProvider(rotate) = (%+v, %v)", afterRotate, err)
	}
	rtAfterRotate, err := uc.ResolveActiveRuntime(ctx, "github")
	if err != nil || rtAfterRotate.ClientSecret != "rot_new_secret_987654" {
		t.Fatalf("ResolveActiveRuntime after rotate = (%+v, %v)", rtAfterRotate, err)
	}

	// 5. Disable makes runtime unavailable; Enable restores it; Enable when already active returns ErrIdpInvalidState.
	disabled, err := uc.DisableIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("github"), afterRotate.GetEtag())
	if err != nil || disabled.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED {
		t.Fatalf("DisableIdentityProvider() = (%+v, %v)", disabled, err)
	}
	if _, err := uc.ResolveActiveRuntime(ctx, "github"); !errors.Is(err, ErrIdpUnavailable) {
		t.Fatalf("ResolveActiveRuntime(disabled) = %v, want ErrIdpUnavailable", err)
	}
	enabled, err := uc.EnableIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("github"), disabled.GetEtag())
	if err != nil || enabled.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE {
		t.Fatalf("EnableIdentityProvider() = (%+v, %v)", enabled, err)
	}
	if _, err := uc.EnableIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("github"), enabled.GetEtag()); !errors.Is(err, ErrIdpInvalidState) {
		t.Fatalf("EnableIdentityProvider(already active) = %v, want ErrIdpInvalidState", err)
	}
}

func TestPasswordlessAccountSetPasswordResetAndDeleteAccount(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	users := &fakeAccountUsers{user: activeUser()}
	creds := new(fakeCredentials)
	resetTokens := &fakePasswordResetTokens{
		userID:    "user-1",
		tokenHash: HashOpaqueSecret("pwdless-reset-tok"),
		userEtag:  "etag-1",
	}
	uc, err := NewAccountUsecase(
		&iamconfpb.IAM{},
		users,
		creds,
		new(fakeVerificationTokens),
		resetTokens,
		new(fakeConsents),
		new(fakeFederationRepo),
		&fakeCAP{valid: true},
		new(fakeMailSender),
		accountTestRuntime(),
	)
	if err != nil {
		t.Fatal(err)
	}
	uc.now = func() time.Time { return now }
	ctx := t.Context()

	hasPwd, err := uc.HasPassword(ctx, "user-1")
	if err != nil || hasPwd {
		t.Fatalf("HasPassword(initial) = (%v, %v), want (false, nil)", hasPwd, err)
	}

	// ConfirmPasswordReset works even when the user had no prior password credential.
	if uid, err := uc.ConfirmPasswordReset(ctx, "pwdless-reset-tok", "reset established horse staple"); err != nil || uid != "user-1" {
		t.Fatalf("ConfirmPasswordReset(passwordless) = (%q, %v)", uid, err)
	}

	// Dual-mode DeleteAccount while passwordless: stale session -> ErrReauthRequired, wrong email -> ErrInvalidConfirmEmail, fresh session + matching email -> SoftDelete.
	staleSess := &LoginSession{ID: "sess-stale", UserID: "user-1", AMR: []string{AMRFederated}, AuthTime: now.Add(-11 * time.Minute)}
	if err := uc.DeleteAccount(ctx, "user-1", staleSess, "", "person@example.com"); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("DeleteAccount(stale session) = %v, want ErrReauthRequired", err)
	}

	freshSess := &LoginSession{ID: "sess-fresh", UserID: "user-1", AMR: []string{AMRFederated}, AuthTime: now.Add(-2 * time.Minute)}
	if err := uc.DeleteAccount(ctx, "user-1", freshSess, "", "wrong@example.com"); !errors.Is(err, ErrInvalidConfirmEmail) {
		t.Fatalf("DeleteAccount(wrong email) = %v, want ErrInvalidConfirmEmail", err)
	}

	// SetPassword initializes local password once; second call returns ErrUserInvalidState.
	if err := uc.SetPassword(ctx, "user-1", "sess-fresh", "initial horse battery staple"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}
	hasPwd, err = uc.HasPassword(ctx, "user-1")
	if err != nil || !hasPwd {
		t.Fatalf("HasPassword(after SetPassword) = (%v, %v), want (true, nil)", hasPwd, err)
	}
	if err := uc.SetPassword(ctx, "user-1", "sess-fresh", "another horse battery staple"); !errors.Is(err, ErrUserInvalidState) {
		t.Fatalf("second SetPassword() = %v, want ErrUserInvalidState", err)
	}

	// Clear credential to verify passwordless self-delete success path.
	creds.credential = nil
	if err := uc.DeleteAccount(ctx, "user-1", freshSess, "", " PERSON@Example.com "); err != nil {
		t.Fatalf("DeleteAccount(passwordless valid) error = %v", err)
	}
	if users.softDeleted == nil || !users.softDeleted.Passwordless || users.softDeleted.CanonicalEmail != "person@example.com" {
		t.Fatalf("SoftDelete proof = %+v", users.softDeleted)
	}
}
