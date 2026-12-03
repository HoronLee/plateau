package server

import (
	"log/slog"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer creates the Identity gRPC server.
func NewGRPCServer(c *corepb.Server, obs *corepb.Observability, m *metrics.Metrics, jwtAuthn *jwt.Authenticator, auditor audit.Auditor, authorizer *openfga.Authorizer, users *service.UserService, oauthClients *service.OAuthClientService, idps *service.IdentityProviderService, l *slog.Logger) (*kgrpc.Server, error) {
	return svrgrpc.NewServer(
		svrgrpc.WithConfig(c.GetGrpc()),
		svrgrpc.WithObservability(obs, m, l.With("scope", "identity/server/grpc")),
		svrgrpc.WithMiddleware(
			jwt.ServerFor[jwt.ServiceClaims](jwtAuthn, security.WithRulesFuncs(identityv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(identityv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(identityv1.AuthzRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			identityv1.RegisterUserServiceServer(s, users)
			identityv1.RegisterOAuthClientServiceServer(s, oauthClients)
			identityv1.RegisterIdentityProviderServiceServer(s, idps)
		}),
	)
}
