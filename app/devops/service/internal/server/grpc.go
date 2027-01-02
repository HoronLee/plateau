package server

import (
	"log/slog"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	"github.com/Servora-Kit/servora/transport/rules"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the DevOps internal gRPC server (:20061) protected by Service Bearer JWT AuthN.
func NewGRPCServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	locSvc *service.LocationService,
	repoConnSvc *service.RepoConnService,
	envSvc *service.EnvService,
	appSvc *service.ApplicationService,
	pipelineSvc *service.PipelineService,
	pipelineRunSvc *service.PipelineRunService,
	artifactSvc *service.ArtifactService,
	deploymentSvc *service.DeploymentService,
	l *slog.Logger,
) (*kgrpc.Server, error) {
	return svrgrpc.NewServer(
		svrgrpc.WithConfig(c.GetGrpc()),
		svrgrpc.WithObservability(obs, m, l.With("scope", "devops/server/grpc")),
		svrgrpc.WithMiddleware(
			jwt.ServerFor[jwt.ServiceClaims](jwtAuthn, rules.WithFuncs(devopsv1.AuthnRules)),
			audit.Server(auditor, rules.WithFuncs(devopsv1.AuditRules)),
			openfga.Server(authorizer, rules.WithFuncs(devopsv1.AuthzRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			devopsv1.RegisterLocationServiceServer(s, locSvc)
			devopsv1.RegisterRepoConnServiceServer(s, repoConnSvc)
			devopsv1.RegisterEnvServiceServer(s, envSvc)
			devopsv1.RegisterApplicationServiceServer(s, appSvc)
			devopsv1.RegisterPipelineServiceServer(s, pipelineSvc)
			devopsv1.RegisterPipelineRunServiceServer(s, pipelineRunSvc)
			devopsv1.RegisterArtifactServiceServer(s, artifactSvc)
			devopsv1.RegisterDeploymentServiceServer(s, deploymentSvc)
		}),
	)
}
