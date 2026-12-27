package server

import (
	"fmt"
	"log/slog"

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/assets"
	"github.com/HoronLee/plateau/app/admin/service/internal/service"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	platmcp "github.com/HoronLee/plateau/transport/server/mcp"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	httpsession "github.com/Servora-Kit/servora/security/session"
	"github.com/Servora-Kit/servora/transport/rules"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	"github.com/alexedwards/scs/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer confines session loading and same-origin JSON writes to browser routes.
func NewHTTPServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
	app *bootstrapv1.App,
	m *metrics.Metrics,
	manager *scs.SessionManager,
	authn *session.UserAuthenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	authSvc *service.AuthService,
	accessSvc *service.AccessService,
	userSvc *service.UserService,
	oauthClientSvc *service.OAuthClientService,
	idpSvc *service.IdentityProviderService,
	auditSvc *service.AuditService,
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
			session.Server(authn, rules.WithFuncs(adminv1.AuthnRules)),
			audit.Server(auditor, rules.WithFuncs(adminv1.AuditRules)),
			openfga.Server(authorizer, rules.WithFuncs(adminv1.AuthzRules)),
			authSvc.RequireAdmin,
		),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithServices(func(s *khttp.Server) {
			authSvc.RegisterOIDCHTTP(s, auditor)
			adminv1.RegisterAuthServiceHTTPServer(s, authSvc)
			adminv1.RegisterAccessServiceHTTPServer(s, accessSvc)
			adminv1.RegisterUserServiceHTTPServer(s, userSvc)
			adminv1.RegisterOAuthClientServiceHTTPServer(s, oauthClientSvc)
			adminv1.RegisterIdentityProviderServiceHTTPServer(s, idpSvc)
			adminv1.RegisterAuditServiceHTTPServer(s, auditSvc)
			platmcp.RegisterHTTPServer(s, mcpSrv)
		}),
	)
}
