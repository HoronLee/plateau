package oidc

import (
	"fmt"
	"net/url"

	oidcconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/oidc/conf/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/oidc/cimd"
	"github.com/Servora-Kit/plateau/security"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(NewCIMDResolver, NewOIDCStorage, NewIAMProvider, NewOIDCInitializer, NewJWTVerifier)

// NewCIMDResolver constructs the shared OAuth Client ID Metadata Document resolver for IAM.
func NewCIMDResolver(config *oidcconfpb.OIDC) (*cimd.Resolver, error) {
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
