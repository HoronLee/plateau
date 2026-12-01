package server

import (
	"fmt"
	"log/slog"

	blogattachmentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/attachment/v1"
	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	blogcommentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/comment/v1"
	bloglinkv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/link/v1"
	blogpagev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/page/v1"
	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/assets"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	httpsession "github.com/Servora-Kit/plateau/security/session"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	"github.com/alexedwards/scs/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the Blog HTTP server (:10030).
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
			session.Server(sessionAuthn, security.WithRulesFuncs(
				blogauthv1.AuthnRules,
				blogprofilev1.AuthnRules,
				blogsitev1.AuthnRules,
				blogcategoryv1.AuthnRules,
				blogtagv1.AuthnRules,
				blogpostv1.AuthnRules,
				blogattachmentv1.AuthnRules,
				blogpagev1.AuthnRules,
				bloglinkv1.AuthnRules,
				blogcommentv1.AuthnRules,
			)),
			audit.Server(auditor, security.WithRulesFuncs(
				blogauthv1.AuditRules,
				blogprofilev1.AuditRules,
				blogsitev1.AuditRules,
				blogcategoryv1.AuditRules,
				blogtagv1.AuditRules,
				blogpostv1.AuditRules,
				blogattachmentv1.AuditRules,
				blogpagev1.AuditRules,
				bloglinkv1.AuditRules,
				blogcommentv1.AuditRules,
			)),
			openfga.Server(authorizer, security.WithRulesFuncs(
				blogauthv1.AuthzRules,
				blogprofilev1.AuthzRules,
				blogsitev1.AuthzRules,
				blogcategoryv1.AuthzRules,
				blogtagv1.AuthzRules,
				blogpostv1.AuthzRules,
				blogattachmentv1.AuthzRules,
				blogpagev1.AuthzRules,
				bloglinkv1.AuthzRules,
				blogcommentv1.AuthzRules,
			)),
		),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithServices(func(s *khttp.Server) {
			authSvc.RegisterOIDCHTTP(s, auditor)
			blogauthv1.RegisterAuthServiceHTTPServer(s, authSvc)
			blogprofilev1.RegisterProfileServiceHTTPServer(s, profileSvc)
			blogsitev1.RegisterSiteServiceHTTPServer(s, siteSvc)
			blogcategoryv1.RegisterCategoryServiceHTTPServer(s, categorySvc)
			blogtagv1.RegisterTagServiceHTTPServer(s, tagSvc)
			blogpostv1.RegisterPostServiceHTTPServer(s, postSvc)
			blogattachmentv1.RegisterAttachmentServiceHTTPServer(s, attachmentSvc)
			blogpagev1.RegisterPageServiceHTTPServer(s, pageSvc)
			bloglinkv1.RegisterLinkServiceHTTPServer(s, linkSvc)
			blogcommentv1.RegisterCommentServiceHTTPServer(s, commentSvc)
		}),
	)
}
