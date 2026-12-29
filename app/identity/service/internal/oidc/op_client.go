package oidc

import (
	"github.com/Servora-Kit/servora/security/loopback"
	"net/url"
	"slices"
	"time"

	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc/cimd"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type client struct {
	entity *entmodel.OAuthClient
}

func (client *client) GetID() string { return client.entity.ID }

func (client *client) RedirectURIs() []string { return slices.Clone(client.entity.RedirectUris) }

func (client *client) PostLogoutRedirectURIs() []string {
	return slices.Clone(client.entity.PostLogoutRedirectUris)
}

func (client *client) ApplicationType() op.ApplicationType {
	switch client.entity.ApplicationType {
	case biz.AppTypeUserAgent:
		return op.ApplicationTypeUserAgent
	case biz.AppTypeNative:
		return op.ApplicationTypeNative
	default:
		return op.ApplicationTypeWeb
	}
}

func (client *client) AuthMethod() oidc.AuthMethod {
	switch client.entity.TokenEndpointAuthMethod {
	case biz.AuthMethodPost:
		return oidc.AuthMethodPost
	case biz.AuthMethodNone:
		return oidc.AuthMethodNone
	default:
		return oidc.AuthMethodBasic
	}
}

func (client *client) ResponseTypes() []oidc.ResponseType {
	return toOIDCResponseTypes(client.entity.AllowedResponseTypes)
}

func (client *client) GrantTypes() []oidc.GrantType {
	return toOIDCGrantTypes(client.entity.AllowedGrantTypes)
}

func (client *client) LoginURL(requestID string) string {
	return loginCallbackURL(requestID)
}

func (client *client) AccessTokenType() op.AccessTokenType { return op.AccessTokenTypeJWT }

func (client *client) IDTokenLifetime() time.Duration { return idTokenTTL }

func (client *client) DevMode() bool {
	return hasLoopbackHTTPRedirect(slices.Concat(client.entity.RedirectUris, client.entity.PostLogoutRedirectUris))
}

func (client *client) RestrictAdditionalIdTokenScopes() func([]string) []string {
	return cloneScopesFilter
}

func (client *client) RestrictAdditionalAccessTokenScopes() func([]string) []string {
	return cloneScopesFilter
}

func (client *client) IsScopeAllowed(scope string) bool {
	return slices.Contains(client.entity.AllowedScopes, scope)
}

func (client *client) IDTokenUserinfoClaimsAssertion() bool { return client.entity.Trusted }

func (client *client) ClockSkew() time.Duration { return 0 }

type cimdClient struct {
	meta          *cimd.Metadata
	allowedScopes []string
}

func newCIMDClient(meta *cimd.Metadata) *cimdClient {
	cimdScopes := make([]string, 0, len(supportedScopes))
	for _, s := range supportedScopes {
		if s != ScopeGroups {
			cimdScopes = append(cimdScopes, s)
		}
	}
	declared := meta.AllowedScopes(cimdScopes)
	allowed := make([]string, 0, len(declared))
	for _, s := range declared {
		if s != ScopeGroups && slices.Contains(cimdScopes, s) && !slices.Contains(allowed, s) {
			allowed = append(allowed, s)
		}
	}
	return &cimdClient{meta: meta, allowedScopes: allowed}
}

func (c *cimdClient) GetID() string { return c.meta.ClientID }

func (c *cimdClient) RedirectURIs() []string { return slices.Clone(c.meta.RedirectURIs) }

func (c *cimdClient) PostLogoutRedirectURIs() []string { return nil }

func (c *cimdClient) ApplicationType() op.ApplicationType { return op.ApplicationTypeNative }

func (c *cimdClient) AuthMethod() oidc.AuthMethod { return oidc.AuthMethodNone }

func (c *cimdClient) ResponseTypes() []oidc.ResponseType {
	return toOIDCResponseTypes(c.meta.AllowedResponseTypes())
}

func (c *cimdClient) GrantTypes() []oidc.GrantType {
	return toOIDCGrantTypes(c.meta.AllowedGrantTypes())
}

func (c *cimdClient) LoginURL(requestID string) string {
	return loginCallbackURL(requestID)
}

func (c *cimdClient) AccessTokenType() op.AccessTokenType { return op.AccessTokenTypeJWT }

func (c *cimdClient) IDTokenLifetime() time.Duration { return idTokenTTL }

func (c *cimdClient) DevMode() bool { return hasLoopbackHTTPRedirect(c.meta.RedirectURIs) }

func (c *cimdClient) RestrictAdditionalIdTokenScopes() func([]string) []string {
	return cloneScopesFilter
}

func (c *cimdClient) RestrictAdditionalAccessTokenScopes() func([]string) []string {
	return cloneScopesFilter
}

func (c *cimdClient) IsScopeAllowed(scope string) bool {
	return slices.Contains(c.allowedScopes, scope)
}

func (c *cimdClient) IDTokenUserinfoClaimsAssertion() bool { return false }

func (c *cimdClient) ClockSkew() time.Duration { return 0 }

func loginCallbackURL(requestID string) string {
	return "/authorize/callback?id=" + url.QueryEscape(requestID)
}

func cloneScopesFilter(scopes []string) []string {
	return slices.Clone(scopes)
}

func toOIDCResponseTypes(values []string) []oidc.ResponseType {
	result := make([]oidc.ResponseType, len(values))
	for i, v := range values {
		result[i] = oidc.ResponseType(v)
	}
	return result
}

func toOIDCGrantTypes(values []string) []oidc.GrantType {
	result := make([]oidc.GrantType, len(values))
	for i, v := range values {
		result[i] = oidc.GrantType(v)
	}
	return result
}

func hasLoopbackHTTPRedirect(uris []string) bool {
	hasHTTP := false
	for _, raw := range uris {
		parsed, err := url.Parse(raw)
		if err != nil {
			return false
		}
		if parsed.Scheme == "http" {
			if !loopback.IsLoopbackHost(parsed.Hostname()) {
				return false
			}
			hasHTTP = true
		}
	}
	return hasHTTP
}
