package server

import (
	"fmt"
	"log/slog"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/assets"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	httpsession "github.com/Servora-Kit/plateau/security/session"
	platmcp "github.com/Servora-Kit/plateau/transport/server/mcp"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	"github.com/alexedwards/scs/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer creates the Admin HTTP server.
func NewHTTPServer(
	c *corepb.Server,
	obs *corepb.Observability,
	app *corepb.App,
	m *metrics.Metrics,
	manager *scs.SessionManager,
	sessionAuthn *session.UserAuthenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	authSvc *service.AuthService,
	userSvc *service.UserService,
	oauthClientSvc *service.OAuthClientService,
	idpSvc *service.IdentityProviderService,
	auditSvc *service.AuditService,
	tenantSvc *service.TenantService,
	mcpSrv *platmcp.Server,
	l *slog.Logger,
) (*khttp.Server, error) {
	browserFilter, err := httpsession.NewFilter(manager, httpsession.FilterConfig{
		PublicOrigin: app.GetExternalUrl(),
		JSONPrefixes: []string{"/v1/admin/"},
	})
	if err != nil {
		return nil, fmt.Errorf("admin http server: %w", err)
	}

	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		svrhttp.WithObservability(obs, m, l.With("scope", "admin/server/http")),
		svrhttp.WithFilter(browserFilter),
		svrhttp.WithMiddleware(
			session.Server(sessionAuthn, security.WithRulesFuncs(adminv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(adminv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(adminv1.AuthzRules)),
		),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithServices(func(s *khttp.Server) {
			authSvc.RegisterOIDCHTTP(s, auditor)
			adminv1.RegisterAuthServiceHTTPServer(s, authSvc)
			adminv1.RegisterUserServiceHTTPServer(s, userSvc)
			adminv1.RegisterOAuthClientServiceHTTPServer(s, oauthClientSvc)
			adminv1.RegisterIdentityProviderServiceHTTPServer(s, idpSvc)
			adminv1.RegisterAuditServiceHTTPServer(s, auditSvc)
			adminv1.RegisterTenantServiceHTTPServer(s, tenantSvc)
			platmcp.RegisterHTTPServer(s, mcpSrv)
		}),
	)
}
