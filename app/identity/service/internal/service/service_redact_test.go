package service

import (
	"strings"
	"testing"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security/audit"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestIdentityRequestRedactionDoesNotExposeSecrets(t *testing.T) {
	tests := []struct {
		name    string
		redact  func() string
		secrets []string
	}{
		{name: "submit password flow", redact: func() string {
			return (&identityv1.SubmitPasswordRequest{FlowId: "flow-1", Email: "person@example.com", Password: "login-password"}).Redact()
		}, secrets: []string{"login-password"}},
		{name: "complete update password flow", redact: func() string {
			return (&identityv1.CompleteUpdatePasswordRequest{FlowId: "flow-1", NewPassword: "new-password-secret"}).Redact()
		}, secrets: []string{"new-password-secret"}},
		{name: "registration password and CAP", redact: func() string {
			return (&identityv1.RegisterRequest{Email: "person@example.com", Password: "register-password", CapToken: "cap-secret"}).Redact()
		}, secrets: []string{"register-password", "cap-secret"}},
		{name: "email verification token", redact: func() string { return (&identityv1.VerifyEmailRequest{Token: "verification-secret"}).Redact() }, secrets: []string{"verification-secret"}},
		{name: "password change", redact: func() string {
			return (&identityv1.ChangePasswordRequest{CurrentPassword: "current-password", NewPassword: "new-password"}).Redact()
		}, secrets: []string{"current-password", "new-password"}},
		{name: "password reset token", redact: func() string {
			return (&identityv1.ConfirmPasswordResetRequest{Token: "reset-secret", NewPassword: "reset-password"}).Redact()
		}, secrets: []string{"reset-secret", "reset-password"}},
		{name: "account self-delete password", redact: func() string {
			return (&identityv1.DeleteAccountRequest{CurrentPassword: "delete-password-secret"}).Redact()
		}, secrets: []string{"delete-password-secret"}},
		{name: "admin create user password", redact: func() string {
			return (&identityv1.CreateUserRequest{Password: "admin-create-secret"}).Redact()
		}, secrets: []string{"admin-create-secret"}},
		{name: "admin set user password", redact: func() string {
			return (&identityv1.SetUserPasswordRequest{Name: "users/user-1", NewPassword: "admin-set-secret"}).Redact()
		}, secrets: []string{"admin-set-secret"}},
		{name: "register oauth client response secret", redact: func() string {
			return (&identityv1.RegisterOAuthClientResponse{
				Client:       &identityv1.OAuthClient{Name: "oauthClients/cli-1", ClientId: "cli-1"},
				ClientSecret: "pcs_top_secret_initial_value",
			}).Redact()
		}, secrets: []string{"pcs_top_secret_initial_value"}},
		{name: "create oauth client secret response value", redact: func() string {
			return (&identityv1.CreateOAuthClientSecretResponse{
				Secret:      &identityv1.OAuthClientSecret{SecretId: "sec-1", SecretPrefix: "pcs_abcd1234"},
				SecretValue: "pcs_abcd1234_rotated_plaintext_secret",
			}).Redact()
		}, secrets: []string{"pcs_abcd1234_rotated_plaintext_secret"}},
		{name: "static oidc config client secret", redact: func() string {
			return (&identityconf.OAuthClient{
				ClientId:     new("admin"),
				ClientSecret: new("static-yaml-client-secret-32-bytes"),
			}).Redact()
		}, secrets: []string{"static-yaml-client-secret-32-bytes"}},
		{name: "audit redact clone strips oauth client secrets", redact: func() string {
			regClone := audit.RedactClone(&identityv1.RegisterOAuthClientResponse{
				ClientSecret: "pcs_audit_clone_initial_secret",
			})
			rotClone := audit.RedactClone(&identityv1.CreateOAuthClientSecretResponse{
				SecretValue: "pcs_audit_clone_rotated_secret",
			})
			return protojson.Format(regClone) + " " + protojson.Format(rotClone)
		}, secrets: []string{"pcs_audit_clone_initial_secret", "pcs_audit_clone_rotated_secret"}},
		{name: "identity provider create and update client secrets", redact: func() string {
			provider := &identityv1.IdentityProvider{
				ClientId:     new("google-client-id"),
				ClientSecret: new("GOCSPX-direct-idp-secret-value"),
			}
			createReq := &identityv1.CreateIdentityProviderRequest{
				IdentityProviderId: "google",
				IdentityProvider: &identityv1.IdentityProvider{
					ClientId:     new("google-client-id"),
					ClientSecret: new("GOCSPX-create-idp-secret-value"),
				},
			}
			updateReq := &identityv1.UpdateIdentityProviderRequest{
				IdentityProvider: &identityv1.IdentityProvider{
					Name:         "identityProviders/google",
					ClientSecret: new("GOCSPX-rotate-idp-secret-value"),
				},
			}
			return provider.Redact() + " " +
				protojson.Format(audit.RedactClone(createReq)) + " " +
				protojson.Format(audit.RedactClone(updateReq))
		}, secrets: []string{"GOCSPX-direct-idp-secret-value", "GOCSPX-create-idp-secret-value", "GOCSPX-rotate-idp-secret-value"}},
		{name: "confirm idp link and set password requests", redact: func() string {
			confirmReq := &identityv1.ConfirmIdpLinkRequest{FlowId: "flow-1", Password: "confirm-link-secret-pwd"}
			setPwdReq := &identityv1.SetPasswordRequest{NewPassword: "initial-set-secret-pwd"}
			return confirmReq.Redact() + " " + setPwdReq.Redact() + " " +
				protojson.Format(audit.RedactClone(confirmReq)) + " " +
				protojson.Format(audit.RedactClone(setPwdReq))
		}, secrets: []string{"confirm-link-secret-pwd", "initial-set-secret-pwd"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			redacted := test.redact()
			for _, secret := range test.secrets {
				if strings.Contains(redacted, secret) {
					t.Fatalf("redacted request exposes %q: %q", secret, redacted)
				}
			}
		})
	}
}
