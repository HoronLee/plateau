package biz

import (
	"context"
	"errors"
	"fmt"
	"github.com/Servora-Kit/servora/security/loopback"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/HoronLee/plateau/security"
)

var ErrOAuthGrantInvalid = errors.New("OAuth grant is inactive or inconsistent")

// ConcurrentRefreshGraceWindow bounds the overlap window during which an authenticated confidential
// client (such as an Envoy OIDC BFF proxy handling parallel browser requests) may present a just-rotated
// refresh token concurrently without triggering replay revocation, provided no child token was rotated yet.
const ConcurrentRefreshGraceWindow = 5 * time.Second

// OAuthGrant is the verified protocol input rechecked within the issuance transaction.
type OAuthGrant struct {
	CodeID, RefreshTokenID, TokenSessionID string
	Subject, ClientID, LoginID             string
	ActorType                              security.ActorType
	Scopes, Resources, Audiences, AMR      []string
	AuthTime                               time.Time
	Service                                bool
}

// OAuthTokenIssue contains application-generated IDs, hash and issuance deadlines.
type OAuthTokenIssue struct {
	AccessID, RefreshID, RefreshHash            string
	IssuedAt, AccessExpiresAt, RefreshExpiresAt time.Time
}

// OAuthRepo serializes user issuance and revocation with identity changes.
type OAuthRepo interface {
	CompleteAuthorizationRequest(context.Context, string, string, string, string, time.Time) (bool, error)
	SaveAuthorizationCode(context.Context, string, string, string, time.Time, time.Time) error
	Issue(context.Context, OAuthGrant, OAuthTokenIssue) error
	RevokeSession(context.Context, string, time.Time) error
	RevokeClient(context.Context, string, string, time.Time) error
	RevokeToken(context.Context, string, string, string, time.Time) error
	PurgeStaticClient(context.Context, string, time.Time) error
}

// OIDCGroupsResolver resolves OIDC "groups" claim values for a human user and target OAuth client.
type OIDCGroupsResolver func(ctx context.Context, userID, clientID string) ([]string, error)

// NormalizeOIDCIssuer validates and canonicalizes the root OIDC issuer URL (HTTPS, or HTTP on RFC 6761 loopback hosts).
func NormalizeOIDCIssuer(raw string) (string, bool, error) {
	issuer, parsed, err := parseOIDCIssuerURL(raw)
	if err != nil {
		return "", false, err
	}
	if parsed.Path != "" {
		return "", false, fmt.Errorf("OIDC issuer path is unsupported")
	}
	return issuer, parsed.Scheme == "http", nil
}

// NormalizeExternalOIDCIssuer validates and canonicalizes an upstream external OIDC issuer URL, allowing clean non-empty paths.
func NormalizeExternalOIDCIssuer(raw string) (string, error) {
	issuer, parsed, err := parseOIDCIssuerURL(raw)
	if err != nil {
		return "", err
	}
	if parsed.Path != "" && path.Clean(parsed.Path) != parsed.Path {
		return "", fmt.Errorf("OIDC issuer path %q must be canonical", parsed.Path)
	}
	return issuer, nil
}

func parseOIDCIssuerURL(raw string) (string, *url.URL, error) {
	issuer := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", nil, fmt.Errorf("OIDC issuer must be an absolute URL without userinfo, query, or fragment")
	}
	if !isHTTPSOrLoopbackHTTP(parsed) {
		return "", nil, fmt.Errorf("OIDC issuer must use HTTPS except on localhost")
	}
	return issuer, parsed, nil
}

func isHTTPSOrLoopbackHTTP(u *url.URL) bool {
	return u.Scheme == "https" || (u.Scheme == "http" && loopback.IsLoopbackHost(u.Hostname()))
}
