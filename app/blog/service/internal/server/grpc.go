package server

import (
	"log/slog"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	"github.com/HoronLee/plateau/app/blog/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the Blog gRPC server (:20991).
func NewGRPCServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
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
