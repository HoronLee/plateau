package server

import (
	"log/slog"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the ResourceManager internal gRPC server (:20031) protected by Service Bearer JWT AuthN.
func NewGRPCServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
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
