package authn

import (
	"context"
	"fmt"
	"strings"

	jwtpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	jwtAuthn "github.com/Servora-Kit/plateau/security/authn/jwt"
	securityjwt "github.com/Servora-Kit/plateau/security/jwt"
)

func NewServiceAuthenticator(config *identityconf.OIDC, verifier *securityjwt.Verifier) (*jwtAuthn.Authenticator, func(), error) {
	if config == nil {
		return nil, nil, fmt.Errorf("identity OIDC config is nil")
	}
	if err := config.Apply(); err != nil {
		return nil, nil, fmt.Errorf("identity OIDC config: %w", err)
	}
	return jwtAuthn.New(context.Background(), &jwtpb.JwtAuthnConfig{
		Issuer: strings.TrimSuffix(strings.TrimSpace(config.GetIssuer()), "/"), Audience: "identity",
	}, jwtAuthn.WithVerifier(verifier))
}
