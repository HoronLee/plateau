package server

import (
	"log/slog"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the ResourceManager internal gRPC server (:20031) protected by Service Bearer JWT AuthN.
func NewGRPCServer(
	c *corepb.Server,
	obs *corepb.Observability,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	orgSvc *service.OrganizationService,
	projSvc *service.ProjectService,
	memberSvc *service.MembershipService,
	saSvc *service.ServiceAccountService,
	l *slog.Logger,
) (*kgrpc.Server, error) {
	return svrgrpc.NewServer(
		svrgrpc.WithConfig(c.GetGrpc()),
		svrgrpc.WithObservability(obs, m, l.With("scope", "resourcemanager/server/grpc")),
		svrgrpc.WithMiddleware(
			jwt.ServerFor[jwt.ServiceClaims](jwtAuthn, security.WithRulesFuncs(resourcemanagerv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(resourcemanagerv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(resourcemanagerv1.AuthzRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			resourcemanagerv1.RegisterOrganizationServiceServer(s, orgSvc)
			resourcemanagerv1.RegisterProjectServiceServer(s, projSvc)
			resourcemanagerv1.RegisterMembershipServiceServer(s, memberSvc)
			resourcemanagerv1.RegisterServiceAccountServiceServer(s, saSvc)
		}),
	)
}
