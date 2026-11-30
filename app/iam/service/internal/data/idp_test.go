package data

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/authenticator"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/federatedidentity"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/password"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestIdentityProviderRepositoryCRUDFilteringAndCascade(t *testing.T) {
	client, _ := newPostgresTestClient(t)
	ctx := t.Context()
	d := newTestData(t, client)
	app := &corepb.App{ExternalUrl: "https://iam.plateau.local"}

	idpRepo, err := NewIdentityProviderRepository(d, app)
	if err != nil {
		t.Fatal(err)
	}
	fedRepo, err := NewFederatedIdentityRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	flowRepo, err := NewAuthFlowRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	userRepo, err := NewUserRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	verifyRepo, err := NewVerificationTokenRepo(d)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	plan := corecrud.MustBuildResourcePlan[*iamidpv1.IdentityProvider](iamidpv1.IdentityProviderCRUDDescriptor())
	preparer, err := corecrud.NewListPreparer()
	if err != nil {
		t.Fatal(err)
	}

	// Create Google & GitHub providers.
	googleNorm, err := biz.ValidateAndNormalizeIdentityProvider("google", &iamidpv1.IdentityProvider{
		Template:           iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
		DisplayName:        new("Google"),
		Description:        new("Google Workspace SSO"),
		LogoUri:            new("https://accounts.google.com/favicon.ico"),
		ClientId:           new("google-cid"),
		AllowAutoSignup:    new(true),
		EmailLinkingPolicy: iamidpv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD.Enum(),
	}, iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE, app.GetExternalUrl())
	if err != nil {
		t.Fatal(err)
	}
	googleCreated, err := idpRepo.Create(ctx, googleNorm, []byte("ciphertext-google-v1"), "GOCS••••", now)
	if err != nil {
		t.Fatalf("Create(google) error = %v", err)
	}

	githubNorm, err := biz.ValidateAndNormalizeIdentityProvider("github", &iamidpv1.IdentityProvider{
		Template:           iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
		DisplayName:        new("GitHub"),
		ClientId:           new("github-cid"),
		AllowAutoSignup:    new(false),
		EmailLinkingPolicy: iamidpv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL.Enum(),
	}, iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE, app.GetExternalUrl())
	if err != nil {
		t.Fatal(err)
	}
	githubCreated, err := idpRepo.Create(ctx, githubNorm, []byte("ciphertext-github-v1"), "gho_••••", now.Add(time.Second))
	if err != nil {
		t.Fatalf("Create(github) error = %v", err)
	}
	_ = githubCreated

	// Update without client_secret preserves ciphertext & prefix, while ClearHelper clears description & logo_uri.
	googleClearedNorm, err := biz.ValidateAndNormalizeIdentityProvider("google", &iamidpv1.IdentityProvider{
		Template:           iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
		DisplayName:        new("Google Cloud"),
		ClientId:           new("google-cid"),
		AllowAutoSignup:    new(true),
		EmailLinkingPolicy: iamidpv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD.Enum(),
	}, iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE, app.GetExternalUrl())
	if err != nil {
		t.Fatal(err)
	}
	googleUpdated, err := idpRepo.Update(
		ctx,
		"google",
		googleClearedNorm,
		&fieldmaskpb.FieldMask{Paths: []string{"display_name", "description", "logo_uri"}},
		nil,
		"",
		googleCreated.GetEtag(),
		now.Add(2*time.Second),
	)
	if err != nil {
		t.Fatalf("Update(clear optional fields) error = %v", err)
	}
	if googleUpdated.Description != nil || googleUpdated.LogoUri != nil || googleUpdated.GetClientSecretPrefix() != "GOCS••••" {
		t.Fatalf("Update(clear) = %+v", googleUpdated)
	}
	rec, err := idpRepo.GetWithCiphertext(ctx, "google")
	if err != nil || !bytes.Equal(rec.ClientSecretCiphertext, []byte("ciphertext-google-v1")) {
		t.Fatalf("GetWithCiphertext() = (%+v, %v)", rec, err)
	}

	// Seed an active local password user to test PROMPT_PASSWORD flow invalidation on Disable & cascade on Delete.
	pwdHash, err := password.Hash("existing local horse staple")
	if err != nil {
		t.Fatal(err)
	}
	email := "bob@example.com"
	bob, err := userRepo.Create(ctx, &userpb.User{UserId: "01912345-6789-7abc-8def-000000000101", Email: &email}, pwdHash, email)
	if err != nil {
		t.Fatal(err)
	}
	vHash := biz.HashOpaqueSecret("verify-bob")
	if err := verifyRepo.Create(ctx, bob.GetUserId(), "", vHash, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyRepo.ConsumeAndActivate(ctx, vHash, now); err != nil {
		t.Fatal(err)
	}

	// Start flow 1 -> CompleteLoginCallback enters CONFIRM_IDP_LINK.
	ownerHash := biz.HashOpaqueSecret("owner-bob")
	seedFlow := biz.EvaluateFlowProgress(nil, biz.DefaultAuthPolicy(), nil)
	seedFlow.FlowId = "flow-bob-1"
	seedFlow.ExpiresTime = timestamppb.New(now.Add(30 * time.Minute))
	if _, err := flowRepo.Create(ctx, seedFlow, ownerHash, "", now); err != nil {
		t.Fatal(err)
	}
	pendingFlow, loginSess, uid, err := fedRepo.CompleteLoginCallback(ctx, "flow-bob-1", ownerHash, "google", biz.ExternalIdentity{
		Subject:       "google-sub-bob",
		Email:         email,
		EmailVerified: true,
		Name:          "Bob Google",
	}, 10*time.Minute, now.Add(3*time.Second))
	if err != nil || loginSess != nil || uid != bob.GetUserId() || pendingFlow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_CONFIRM_IDP_LINK {
		t.Fatalf("CompleteLoginCallback(PROMPT_PASSWORD) = (%+v, %+v, %q, %v)", pendingFlow, loginSess, uid, err)
	}

	// Disable google -> invalidates flow-bob-1 in the same transaction.
	googleDisabled, err := idpRepo.UpdateStatus(ctx, "google", googleUpdated.GetEtag(), iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED, now.Add(4*time.Second))
	if err != nil {
		t.Fatalf("Disable(google) error = %v", err)
	}
	snap1, err := flowRepo.Get(ctx, "flow-bob-1")
	if err != nil || snap1.Status != biz.AuthFlowStatusInvalidated {
		t.Fatalf("flow-bob-1 after Disable = (%+v, %v), want invalidated", snap1, err)
	}

	// Re-enable google, complete PROMPT_PASSWORD link on flow-bob-2 -> linked_user_count becomes 1.
	googleEnabled, err := idpRepo.UpdateStatus(ctx, "google", googleDisabled.GetEtag(), iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE, now.Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	seedFlow2 := biz.EvaluateFlowProgress(nil, biz.DefaultAuthPolicy(), nil)
	seedFlow2.FlowId = "flow-bob-2"
	seedFlow2.ExpiresTime = timestamppb.New(now.Add(30 * time.Minute))
	if _, err := flowRepo.Create(ctx, seedFlow2, ownerHash, "", now); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := fedRepo.CompleteLoginCallback(ctx, "flow-bob-2", ownerHash, "google", biz.ExternalIdentity{
		Subject:       "google-sub-bob",
		Email:         email,
		EmailVerified: true,
		Name:          "Bob Google",
	}, 10*time.Minute, now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	credRepo, err := NewCredentialRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	bobCred, err := credRepo.FindActivePassword(ctx, bob.GetUserId())
	if err != nil {
		t.Fatal(err)
	}
	doneFlow, doneSess, err := fedRepo.ConfirmIdpLink(ctx, "flow-bob-2", ownerHash, *bobCred, 10*time.Minute, now.Add(7*time.Second))
	if err != nil || doneFlow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED || !slices.Equal(doneSess.AMR, []string{"fed", "pwd"}) {
		t.Fatalf("ConfirmIdpLink() = (%+v, %+v, %v)", doneFlow, doneSess, err)
	}

	// AIP-160 List filter + cursor pagination + linked_user_count check.
	qPage1, err := preparer.PrepareList(plan, corecrud.ListInput{
		Collection:   "identityProviders",
		PageSize:     1,
		OrderBy:      "create_time asc",
		IncludeTotal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	resPage1, err := idpRepo.List(ctx, qPage1)
	if err != nil || len(resPage1.Items()) != 1 || resPage1.Items()[0].GetIdpId() != "google" || resPage1.Items()[0].GetLinkedUserCount() != 1 || resPage1.NextPageToken() == "" {
		t.Fatalf("List page 1 = (%+v, %v)", resPage1, err)
	}
	qPage2, err := preparer.PrepareList(plan, corecrud.ListInput{
		Collection: "identityProviders",
		PageSize:   1,
		PageToken:  resPage1.NextPageToken(),
		OrderBy:    "create_time asc",
	})
	if err != nil {
		t.Fatal(err)
	}
	resPage2, err := idpRepo.List(ctx, qPage2)
	if err != nil || len(resPage2.Items()) != 1 || resPage2.Items()[0].GetIdpId() != "github" || resPage2.Items()[0].GetLinkedUserCount() != 0 {
		t.Fatalf("List page 2 = (%+v, %v)", resPage2, err)
	}

	qFiltered, err := preparer.PrepareList(plan, corecrud.ListInput{
		Collection: "identityProviders",
		Filter:     `template = IDENTITY_PROVIDER_TEMPLATE_GOOGLE AND status = IDENTITY_PROVIDER_STATUS_ACTIVE`,
	})
	if err != nil {
		t.Fatal(err)
	}
	resFiltered, err := idpRepo.List(ctx, qFiltered)
	if err != nil || len(resFiltered.Items()) != 1 || resFiltered.Items()[0].GetIdpId() != "google" {
		t.Fatalf("List(filtered) = (%+v, %v)", resFiltered, err)
	}

	// Delete google cascades federated_identities removal in a single transaction.
	if err := idpRepo.Delete(ctx, "google", googleEnabled.GetEtag(), now.Add(8*time.Second)); err != nil {
		t.Fatalf("Delete(google) error = %v", err)
	}
	if count := client.FederatedIdentity.Query().Where(federatedidentity.IdpIDEQ("google")).CountX(ctx); count != 0 {
		t.Fatalf("federated_identities count after Delete(google) = %d, want 0", count)
	}
}

func TestFederatedJITAutoLinkPersonalCenterAndPasswordlessLifecycle(t *testing.T) {
	client, _ := newPostgresTestClient(t)
	ctx := t.Context()
	d := newTestData(t, client)
	app := &corepb.App{ExternalUrl: "https://iam.plateau.local"}

	idpRepo, err := NewIdentityProviderRepository(d, app)
	if err != nil {
		t.Fatal(err)
	}
	fedRepo, err := NewFederatedIdentityRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	flowRepo, err := NewAuthFlowRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	userRepo, err := NewUserRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	credRepo, err := NewCredentialRepository(d)
	if err != nil {
		t.Fatal(err)
	}
	resetRepo, err := NewPasswordResetTokenRepository(d)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)

	createProvider := func(id string, tpl iamidpv1.IdentityProviderTemplate, autoSignup bool, policy iamidpv1.EmailLinkingPolicy) {
		t.Helper()
		norm, err := biz.ValidateAndNormalizeIdentityProvider(id, &iamidpv1.IdentityProvider{
			Template:           &tpl,
			DisplayName:        new("IdP " + id),
			Issuer:             new("https://idp.example.com/" + id),
			ClientId:           new("cid-" + id),
			AllowAutoSignup:    &autoSignup,
			EmailLinkingPolicy: &policy,
		}, iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE, app.GetExternalUrl())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := idpRepo.Create(ctx, norm, []byte("ct-"+id), "••••", now); err != nil {
			t.Fatal(err)
		}
	}
	createProvider("oidc-jit", iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC, true, iamidpv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD)
	createProvider("oidc-nosignup", iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC, false, iamidpv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL)

	ownerHash := biz.HashOpaqueSecret("jit-browser-owner")
	makeFlow := func(id string) {
		t.Helper()
		seed := biz.EvaluateFlowProgress(nil, biz.DefaultAuthPolicy(), nil)
		seed.FlowId = id
		seed.ExpiresTime = timestamppb.New(now.Add(30 * time.Minute))
		if _, err := flowRepo.Create(ctx, seed, ownerHash, "", now); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Unverified email rejected for JIT signup; allow_auto_signup=false rejected for unknown email.
	makeFlow("f-unverified")
	if _, _, _, err := fedRepo.CompleteLoginCallback(ctx, "f-unverified", ownerHash, "oidc-jit", biz.ExternalIdentity{
		Subject: "sub-unv", Email: "unv@example.com", EmailVerified: false,
	}, 10*time.Minute, now); !errors.Is(err, biz.ErrIdpEmailUnverified) {
		t.Fatalf("unverified email = %v, want ErrIdpEmailUnverified", err)
	}
	makeFlow("f-nosignup")
	if _, _, _, err := fedRepo.CompleteLoginCallback(ctx, "f-nosignup", ownerHash, "oidc-nosignup", biz.ExternalIdentity{
		Subject: "sub-ns", Email: "new@example.com", EmailVerified: true,
	}, 10*time.Minute, now); !errors.Is(err, biz.ErrIdpSignupDisabled) {
		t.Fatalf("signup disabled = %v, want ErrIdpSignupDisabled", err)
	}

	// 2. JIT auto-signup creates passwordless active user, skips unsafe HTTP picture URL, and logs in with AMR=["fed"].
	makeFlow("f-jit-1")
	jitFlow, jitSession, jitUserID, err := fedRepo.CompleteLoginCallback(ctx, "f-jit-1", ownerHash, "oidc-jit", biz.ExternalIdentity{
		Subject:       "sub-carol",
		Email:         "Carol@Example.com",
		EmailVerified: true,
		Name:          "Carol Initial",
		Picture:       "http://insecure-cdn.example.com/carol.png",
	}, 10*time.Minute, now)
	if err != nil || jitFlow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED || !slices.Equal(jitSession.AMR, []string{"fed"}) {
		t.Fatalf("JIT login = (%+v, %+v, %v)", jitFlow, jitSession, err)
	}
	if client.Authenticator.Query().Where(
		authenticator.UserIDEQ(jitUserID),
		authenticator.TypeEQ(biz.AuthenticatorPassword),
	).CountX(ctx) != 0 {
		t.Fatal("JIT user unexpectedly has a PasswordAuthenticator")
	}
	carol, err := userRepo.Get(ctx, jitUserID)
	if err != nil || carol.GetProfile().GetName() != "Carol Initial" || carol.GetProfile().GetPicture() != "" {
		t.Fatalf("Carol after JIT = (%+v, %v)", carol, err)
	}

	// User customizes Name; subsequent federated login backfills empty Picture/Nickname without overwriting Name!
	carolCustom, err := userRepo.UpdateProfile(ctx, jitUserID, carol.GetEtag(), &userpb.UserProfile{Name: new("Carol Customized")})
	if err != nil {
		t.Fatal(err)
	}
	_ = carolCustom
	makeFlow("f-jit-2")
	if _, _, _, err := fedRepo.CompleteLoginCallback(ctx, "f-jit-2", ownerHash, "oidc-jit", biz.ExternalIdentity{
		Subject:       "sub-carol",
		Email:         "carol@example.com",
		EmailVerified: true,
		Name:          "Upstream Overwrite Attempt",
		Nickname:      "carol-nick",
		Picture:       "https://cdn.example.com/carol-safe.png",
	}, 10*time.Minute, now.Add(time.Minute)); err != nil {
		t.Fatalf("repeat federated login error = %v", err)
	}
	carolAfterRelogin, err := userRepo.Get(ctx, jitUserID)
	if err != nil {
		t.Fatal(err)
	}
	if carolAfterRelogin.GetProfile().GetName() != "Carol Customized" ||
		carolAfterRelogin.GetProfile().GetNickname() != "carol-nick" ||
		carolAfterRelogin.GetProfile().GetPicture() != "https://cdn.example.com/carol-safe.png" {
		t.Fatalf("non-destructive backfill violated: %+v", carolAfterRelogin.GetProfile())
	}

	// 3. Second provider with PROMPT_PASSWORD against passwordless Carol -> ErrIdpLinkRequiresExistingMethod;
	// with AUTO_LINK_VERIFIED_EMAIL (oidc-nosignup) -> links and logs in!
	createProvider("oidc-prompt", iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC, true, iamidpv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD)
	makeFlow("f-prompt-pwdless")
	if _, _, _, err := fedRepo.CompleteLoginCallback(ctx, "f-prompt-pwdless", ownerHash, "oidc-prompt", biz.ExternalIdentity{
		Subject: "sub-carol-prompt", Email: "carol@example.com", EmailVerified: true,
	}, 10*time.Minute, now.Add(2*time.Minute)); !errors.Is(err, biz.ErrIdpLinkRequiresExistingMethod) {
		t.Fatalf("PROMPT_PASSWORD on passwordless user = %v, want ErrIdpLinkRequiresExistingMethod", err)
	}

	// Unlink sole login method blocked by ErrLastLoginMethod!
	if err := fedRepo.UnlinkUserIdentity(ctx, jitUserID, "oidc-jit", now.Add(2*time.Minute)); !errors.Is(err, biz.ErrLastLoginMethod) {
		t.Fatalf("UnlinkUserIdentity(sole method) = %v, want ErrLastLoginMethod", err)
	}

	// AUTO_LINK_VERIFIED_EMAIL binds 2nd provider even when allow_auto_signup=false because Carol already exists!
	makeFlow("f-autolink")
	autoFlow, autoSess, _, err := fedRepo.CompleteLoginCallback(ctx, "f-autolink", ownerHash, "oidc-nosignup", biz.ExternalIdentity{
		Subject: "sub-carol-auto", Email: "carol@example.com", EmailVerified: true,
	}, 10*time.Minute, now.Add(3*time.Minute))
	if err != nil || autoFlow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED || autoSess == nil {
		t.Fatalf("AUTO_LINK_VERIFIED_EMAIL = (%+v, %+v, %v)", autoFlow, autoSess, err)
	}

	// With 2 linked providers, unlinking oidc-nosignup succeeds; unlinking remaining oidc-jit still blocked until password is set!
	if err := fedRepo.UnlinkUserIdentity(ctx, jitUserID, "oidc-nosignup", now.Add(4*time.Minute)); err != nil {
		t.Fatalf("UnlinkUserIdentity(2nd method) error = %v", err)
	}
	if err := fedRepo.UnlinkUserIdentity(ctx, jitUserID, "oidc-jit", now.Add(4*time.Minute)); !errors.Is(err, biz.ErrLastLoginMethod) {
		t.Fatalf("UnlinkUserIdentity(remaining sole method) = %v, want ErrLastLoginMethod", err)
	}

	// 4. Personal center LinkUserIdentity + cross-user duplicate subject conflict.
	if err := fedRepo.CanStartLink(ctx, jitUserID, "oidc-prompt"); err != nil {
		t.Fatalf("CanStartLink() error = %v", err)
	}
	if err := fedRepo.LinkUserIdentity(ctx, jitUserID, autoSess.ID, "oidc-prompt", biz.ExternalIdentity{
		Subject: "shared-external-sub", Email: "carol@example.com", EmailVerified: true,
	}, now.Add(5*time.Minute)); err != nil {
		t.Fatalf("LinkUserIdentity() error = %v", err)
	}
	// Another user attempting to link the same (oidc-prompt, shared-external-sub) gets ErrIdentityAlreadyLinked.
	makeFlow("f-jit-dave")
	_, daveSess, daveUserID, err := fedRepo.CompleteLoginCallback(ctx, "f-jit-dave", ownerHash, "oidc-jit", biz.ExternalIdentity{
		Subject: "sub-dave", Email: "dave@example.com", EmailVerified: true, Name: "Dave",
	}, 10*time.Minute, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := fedRepo.LinkUserIdentity(ctx, daveUserID, daveSess.ID, "oidc-prompt", biz.ExternalIdentity{
		Subject: "shared-external-sub", Email: "dave@example.com", EmailVerified: true,
	}, now.Add(6*time.Minute)); !errors.Is(err, biz.ErrIdentityAlreadyLinked) {
		t.Fatalf("LinkUserIdentity(cross-user duplicate) = %v, want ErrIdentityAlreadyLinked", err)
	}

	// 5. Passwordless Dave establishes password via PasswordResetTokenRepo; Admin SetPasswordAndRevokeSessions on disabled passwordless user preserves disabled Authenticator state!
	daveResetHash := biz.HashOpaqueSecret("dave-reset-tok")
	if err := resetRepo.Create(ctx, daveUserID, daveResetHash, now.Add(time.Hour)); err != nil {
		t.Fatalf("resetRepo.Create(passwordless) error = %v", err)
	}
	daveProof, err := resetRepo.Peek(ctx, daveResetHash, now.Add(6*time.Minute))
	if err != nil || daveProof.Credential.PasswordHash != "" {
		t.Fatalf("resetRepo.Peek(passwordless) = (%+v, %v)", daveProof, err)
	}
	newDaveHash, err := password.Hash("dave established horse staple")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resetRepo.ConsumeAndReplacePassword(ctx, *daveProof, newDaveHash, now.Add(7*time.Minute)); err != nil {
		t.Fatalf("ConsumeAndReplacePassword(passwordless) error = %v", err)
	}
	if _, err := credRepo.FindActivePassword(ctx, daveUserID); err != nil {
		t.Fatalf("FindActivePassword(after passwordless reset) error = %v", err)
	}

	// Test Admin SetPasswordAndRevokeSessions on a DISABLED passwordless user (Carol after unlinking extra provider).
	if err := fedRepo.UnlinkUserIdentity(ctx, jitUserID, "oidc-prompt", now.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	carolCurrent, err := userRepo.Get(ctx, jitUserID)
	if err != nil {
		t.Fatal(err)
	}
	carolDisabled, err := userRepo.UpdateStatus(ctx, jitUserID, carolCurrent.GetEtag(), userpb.UserStatus_USER_STATUS_DISABLED, now.Add(8*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	adminSetHash, err := password.Hash("admin set on disabled passwordless")
	if err != nil {
		t.Fatal(err)
	}
	if err := credRepo.SetPasswordAndRevokeSessions(ctx, jitUserID, adminSetHash, now.Add(9*time.Minute)); err != nil {
		t.Fatalf("SetPasswordAndRevokeSessions(disabled passwordless) error = %v", err)
	}
	carolAuth := client.Authenticator.Query().Where(authenticator.UserIDEQ(jitUserID)).OnlyX(ctx)
	if carolAuth.State != biz.AuthenticatorDisabled || carolAuth.RevokedTime == nil {
		t.Fatalf("disabled passwordless user authenticator = (state=%q, revoked=%v), want disabled + non-nil revoked_time", carolAuth.State, carolAuth.RevokedTime)
	}
	if _, err := userRepo.UpdateStatus(ctx, jitUserID, carolDisabled.GetEtag(), userpb.UserStatus_USER_STATUS_ACTIVE, now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// 6. Passwordless SoftDelete preserves federated_identities; Expunge physically deletes them.
	makeFlow("f-jit-erin")
	_, erinSess, erinUserID, err := fedRepo.CompleteLoginCallback(ctx, "f-jit-erin", ownerHash, "oidc-jit", biz.ExternalIdentity{
		Subject: "sub-erin", Email: "erin@example.com", EmailVerified: true, Name: "Erin",
	}, 10*time.Minute, now.Add(11*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := userRepo.SoftDelete(ctx, erinUserID, &biz.DeleteAccountProof{
		LoginID:        erinSess.ID,
		Passwordless:   true,
		MaxAuthAge:     10 * time.Minute,
		CanonicalEmail: "erin@example.com",
	}, now.Add(12*time.Minute)); err != nil {
		t.Fatalf("SoftDelete(passwordless Erin) error = %v", err)
	}
	if count := client.FederatedIdentity.Query().Where(federatedidentity.UserIDEQ(erinUserID)).CountX(ctx); count != 1 {
		t.Fatalf("SoftDelete removed federated_identities (count=%d), want 1 preserved", count)
	}
	if err := userRepo.Expunge(ctx, erinUserID); err != nil {
		t.Fatalf("Expunge(Erin) error = %v", err)
	}
	if count := client.FederatedIdentity.Query().Where(federatedidentity.UserIDEQ(erinUserID)).CountX(ctx); count != 0 {
		t.Fatalf("Expunge left federated_identities (count=%d), want 0", count)
	}
}
