package server

import (
	"fmt"
	"log/slog"
	"strings"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/assets"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	platmcp "github.com/Servora-Kit/plateau/transport/server/mcp"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"google.golang.org/protobuf/proto"
)

// HTTPJWTAuthenticator wraps a JWT Authenticator configured for the Admin HTTP API audience.
type HTTPJWTAuthenticator struct {
	*jwt.Authenticator
}

// NewHTTPJWTAuthenticator constructs the Admin HTTP JWT Authenticator using oidc_client.client_id as audience.
func NewHTTPJWTAuthenticator(jwtCfg *jwtconfpb.JwtAuthnConfig, oidcCfg *oidcpb.OIDCClient) (*HTTPJWTAuthenticator, func(), error) {
	if jwtCfg == nil {
		return nil, nil, fmt.Errorf("admin http jwt authn: jwt config is nil")
	}
	aud := strings.TrimSpace(oidcCfg.GetClientId())
	if aud == "" {
		return nil, nil, fmt.Errorf("admin http jwt authn: oidc_client.client_id is empty")
	}
	cfg := proto.CloneOf(jwtCfg)
	cfg.Audience = aud
	authn, cleanup, err := jwt.NewDefault(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("admin http jwt authn: %w", err)
	}
	return &HTTPJWTAuthenticator{Authenticator: authn}, cleanup, nil
}

// NewHTTPServer creates the stateless Admin HTTP server authenticated by HumanClaims Bearer JWTs.
func NewHTTPServer(
	c *corepb.Server,
	obs *corepb.Observability,
	m *metrics.Metrics,
	httpJWTAuthn *HTTPJWTAuthenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	accessSvc *service.AccessService,
	userSvc *service.UserService,
	oauthClientSvc *service.OAuthClientService,
	idpSvc *service.IdentityProviderService,
	auditSvc *service.AuditService,
	tenantSvc *service.TenantService,
	mcpSrv *platmcp.Server,
	l *slog.Logger,
) (*khttp.Server, error) {
	if httpJWTAuthn == nil || httpJWTAuthn.Authenticator == nil {
		return nil, fmt.Errorf("admin http server: http jwt authenticator is nil")
	}

	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		svrhttp.WithObservability(obs, m, l.With("scope", "admin/server/http")),
		svrhttp.WithMiddleware(
			jwt.ServerFor[jwt.HumanClaims](httpJWTAuthn.Authenticator, security.WithRulesFuncs(adminv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(adminv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(adminv1.AuthzRules)),
		),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithServices(func(s *khttp.Server) {
			adminv1.RegisterAccessServiceHTTPServer(s, accessSvc)
			adminv1.RegisterUserServiceHTTPServer(s, userSvc)
			adminv1.RegisterOAuthClientServiceHTTPServer(s, oauthClientSvc)
			adminv1.RegisterIdentityProviderServiceHTTPServer(s, idpSvc)
			adminv1.RegisterAuditServiceHTTPServer(s, auditSvc)
			adminv1.RegisterTenantServiceHTTPServer(s, tenantSvc)
			platmcp.RegisterHTTPServer(s, mcpSrv)
		}),
	)
}
