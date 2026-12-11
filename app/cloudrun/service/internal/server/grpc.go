package server

import (
	"log/slog"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/service"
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

// NewGRPCServer constructs the CloudRun internal gRPC server (:20051) protected by Service Bearer JWT AuthN.
func NewGRPCServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	locSvc *service.LocationService,
	svcSvc *service.ServiceService,
	revSvc *service.RevisionService,
	l *slog.Logger,
) (*kgrpc.Server, error) {
	return svrgrpc.NewServer(
		svrgrpc.WithConfig(c.GetGrpc()),
		svrgrpc.WithObservability(obs, m, l.With("scope", "cloudrun/server/grpc")),
		svrgrpc.WithMiddleware(
			jwt.ServerFor[jwt.ServiceClaims](jwtAuthn, security.WithRulesFuncs(cloudrunv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(cloudrunv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(cloudrunv1.AuthzRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			cloudrunv1.RegisterLocationServiceServer(s, locSvc)
			cloudrunv1.RegisterServiceServiceServer(s, svcSvc)
			cloudrunv1.RegisterRevisionServiceServer(s, revSvc)
		}),
	)
}
