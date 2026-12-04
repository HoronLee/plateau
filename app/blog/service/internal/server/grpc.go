package server

import (
	"log/slog"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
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

// NewGRPCServer constructs the Blog gRPC server (:20991).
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
			session.Server(sessionAuthn, security.WithRulesFuncs(blogv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(blogv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(blogv1.AuthzRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			blogv1.RegisterProfileServiceServer(s, profileSvc)
			blogv1.RegisterSiteServiceServer(s, siteSvc)
			blogv1.RegisterCategoryServiceServer(s, categorySvc)
			blogv1.RegisterTagServiceServer(s, tagSvc)
			blogv1.RegisterPostServiceServer(s, postSvc)
			blogv1.RegisterAttachmentServiceServer(s, attachmentSvc)
			blogv1.RegisterPageServiceServer(s, pageSvc)
			blogv1.RegisterLinkServiceServer(s, linkSvc)
			blogv1.RegisterCommentServiceServer(s, commentSvc)
		}),
	)
}
