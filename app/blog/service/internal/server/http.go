package server

import (
	"fmt"
	"log/slog"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	"github.com/HoronLee/plateau/app/blog/service/internal/assets"
	"github.com/HoronLee/plateau/app/blog/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	httpsession "github.com/HoronLee/plateau/security/session"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	"github.com/alexedwards/scs/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the Blog HTTP server (:20990).
func NewHTTPServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
	app *bootstrapv1.App,
	m *metrics.Metrics,
	manager *scs.SessionManager,
	sessionAuthn *session.UserAuthenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	authSvc *service.AuthService,
	profileSvc *service.ProfileService,
	siteSvc *service.SiteService,
	categorySvc *service.CategoryService,
	tagSvc *service.TagService,
	postSvc *service.PostService,
	attachmentSvc *service.AttachmentService,
	pageSvc *service.PageService,
	linkSvc *service.LinkService,
	commentSvc *service.CommentService,
	l *slog.Logger,
) (*khttp.Server, error) {
	// Scope SCS LoadAndSave strictly to /v1/blog/auth/ and /v1/blog/studio/ so public reader traffic stays zero-session-IO.
	browserFilter, err := httpsession.NewFilter(manager, httpsession.FilterConfig{
		PublicOrigin: app.GetExternalUrl(),
		JSONPrefixes: []string{"/v1/blog/auth/", "/v1/blog/studio/"},
	})
	if err != nil {
		return nil, fmt.Errorf("blog http server: %w", err)
	}

	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		svrhttp.WithObservability(obs, m, l.With("scope", "blog/server/http")),
		svrhttp.WithFilter(browserFilter),
		svrhttp.WithMiddleware(
			session.Server(sessionAuthn, security.WithRulesFuncs(blogv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(blogv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(blogv1.AuthzRules)),
		),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithServices(func(s *khttp.Server) {
			authSvc.RegisterOIDCHTTP(s, auditor)
			blogv1.RegisterAuthServiceHTTPServer(s, authSvc)
			blogv1.RegisterProfileServiceHTTPServer(s, profileSvc)
			blogv1.RegisterSiteServiceHTTPServer(s, siteSvc)
			blogv1.RegisterCategoryServiceHTTPServer(s, categorySvc)
			blogv1.RegisterTagServiceHTTPServer(s, tagSvc)
			blogv1.RegisterPostServiceHTTPServer(s, postSvc)
			blogv1.RegisterAttachmentServiceHTTPServer(s, attachmentSvc)
			blogv1.RegisterPageServiceHTTPServer(s, pageSvc)
			blogv1.RegisterLinkServiceHTTPServer(s, linkSvc)
			blogv1.RegisterCommentServiceHTTPServer(s, commentSvc)
		}),
	)
}
