package oidc

import (
	"fmt"
	"net/url"

	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc/cimd"
	"github.com/Servora-Kit/servora/security/loopback"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(NewCIMDResolver, NewDefaultOIDCStorage, NewProvider, NewOIDCInitializer, NewJWTVerifier)

// NewDefaultOIDCStorage provides the Wire-injectable OIDCStorage wired with the configured GroupsResolver.
func NewDefaultOIDCStorage(
	client *entmodel.Client,
	config *identityconf.OIDC,
	tokens biz.OAuthRepo,
	cimdResolver *cimd.Resolver,
	groups GroupsResolver,
) (*OIDCStorage, error) {
	return NewOIDCStorage(client, config, tokens, cimdResolver, WithGroupsResolver(groups))
}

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
	if parsed, parseErr := url.Parse(normalizedIssuer); parseErr == nil && loopback.IsLoopbackHost(parsed.Hostname()) {
		localDev = true
	}
	enabled := config.CimdEnabled == nil || config.GetCimdEnabled()
	return cimd.NewResolver(
		cimd.WithEnabled(enabled),
		cimd.WithAllowLoopbackHTTP(localDev),
		cimd.WithAllowFakeIP(localDev),
	)
}
