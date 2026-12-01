package server

import (
	"log/slog"

	blogattachmentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/attachment/v1"
	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	blogcommentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/comment/v1"
	bloglinkv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/link/v1"
	blogpagev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/page/v1"
	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogsitev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/site/v1"
	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the Blog gRPC server (:10031).
func NewGRPCServer(
	c *corepb.Server,
	obs *corepb.Observability,
	m *metrics.Metrics,
	sessionAuthn *session.UserAuthenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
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
) (*kgrpc.Server, error) {
	return svrgrpc.NewServer(
		svrgrpc.WithConfig(c.GetGrpc()),
		svrgrpc.WithObservability(obs, m, l.With("scope", "blog/server/grpc")),
		svrgrpc.WithMiddleware(
			session.Server(sessionAuthn, security.WithRulesFuncs(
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
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			blogprofilev1.RegisterProfileServiceServer(s, profileSvc)
			blogsitev1.RegisterSiteServiceServer(s, siteSvc)
			blogcategoryv1.RegisterCategoryServiceServer(s, categorySvc)
			blogtagv1.RegisterTagServiceServer(s, tagSvc)
			blogpostv1.RegisterPostServiceServer(s, postSvc)
			blogattachmentv1.RegisterAttachmentServiceServer(s, attachmentSvc)
			blogpagev1.RegisterPageServiceServer(s, pageSvc)
			bloglinkv1.RegisterLinkServiceServer(s, linkSvc)
			blogcommentv1.RegisterCommentServiceServer(s, commentSvc)
		}),
	)
}
