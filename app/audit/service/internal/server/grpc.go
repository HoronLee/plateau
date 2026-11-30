package server

import (
	"log/slog"

	auditeventpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/event/v1"
	"github.com/Servora-Kit/plateau/app/audit/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the internal gRPC server protected by Service JWT AuthN and OpenFGA AuthZ.
func NewGRPCServer(
	c *corepb.Server,
	obs *corepb.Observability,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	authorizer *openfga.Authorizer,
	events *service.EventService,
	l *slog.Logger,
) (*kgrpc.Server, error) {
	return svrgrpc.NewServer(
		svrgrpc.WithConfig(c.GetGrpc()),
		svrgrpc.WithObservability(obs, m, l.With("scope", "audit/server/grpc")),
		svrgrpc.WithMiddleware(
			jwt.ServerFor[jwt.ServiceClaims](jwtAuthn, security.WithRulesFuncs(auditeventpb.AuthnRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(auditeventpb.AuthzRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			auditeventpb.RegisterEventServiceServer(s, events)
		}),
	)
}
