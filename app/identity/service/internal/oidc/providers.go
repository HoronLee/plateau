package oidc

import (
	"fmt"
	"net/url"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/oidc/cimd"
	"github.com/Servora-Kit/plateau/security"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(NewCIMDResolver, NewOIDCStorage, NewProvider, NewOIDCInitializer, NewJWTVerifier)

// NewCIMDResolver constructs the shared OAuth Client ID Metadata Document resolver for Identity.
func NewCIMDResolver(config *identityconf.OIDC) (*cimd.Resolver, error) {
	if config == nil {
		return nil, fmt.Errorf("OIDC configuration is nil")
	}
	if err := config.Apply(); err != nil {
		return nil, fmt.Errorf("OIDC CIMD config: %w", err)
	}
	normalizedIssuer, insecure, err := biz.NormalizeOIDCIssuer(config.GetIssuer())
	if err != nil {
		return nil, err
	}
	localDev := insecure
	if parsed, parseErr := url.Parse(normalizedIssuer); parseErr == nil && security.IsLoopbackHost(parsed.Hostname()) {
		localDev = true
	}
	enabled := config.CimdEnabled == nil || config.GetCimdEnabled()
	return cimd.NewResolver(
		cimd.WithEnabled(enabled),
		cimd.WithAllowLoopbackHTTP(localDev),
		cimd.WithAllowFakeIP(localDev),
	)
}
