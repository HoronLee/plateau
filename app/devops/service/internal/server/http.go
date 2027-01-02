package server

import (
	"log/slog"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/assets"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	"github.com/Servora-Kit/servora/transport/rules"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the DevOps HTTP server (:20060) serving control-plane APIs and Zot GET /v2/token.
func NewHTTPServer(
	c *serverv1.Server,
	obs *obsv1.Observability,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	ociTokenSvc *service.OCITokenService,
	locSvc *service.LocationService,
	repoConnSvc *service.RepoConnService,
	envSvc *service.EnvService,
	appSvc *service.ApplicationService,
	pipelineSvc *service.PipelineService,
	pipelineRunSvc *service.PipelineRunService,
	artifactSvc *service.ArtifactService,
	deploymentSvc *service.DeploymentService,
	l *slog.Logger,
) (*khttp.Server, error) {
	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithObservability(obs, m, l.With("scope", "devops/server/http")),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		svrhttp.WithMiddleware(
			jwt.ServerFor[jwt.TenantClaims](jwtAuthn, rules.WithFuncs(devopsv1.AuthnRules)),
			audit.Server(auditor, rules.WithFuncs(devopsv1.AuditRules)),
			openfga.Server(authorizer, rules.WithFuncs(devopsv1.AuthzRules)),
		),
		svrhttp.WithServices(func(s *khttp.Server) {
			s.Handle(
				"/v2/token",
				audit.HTTPHandler(
					auditor,
					"plateau.devops.zot.token.v1",
					audit.CategoryAuthn,
					audit.WithHTTPOnlyErrors(),
				)(ociTokenSvc),
			)
			devopsv1.RegisterLocationServiceHTTPServer(s, locSvc)
			devopsv1.RegisterRepoConnServiceHTTPServer(s, repoConnSvc)
			devopsv1.RegisterEnvServiceHTTPServer(s, envSvc)
			devopsv1.RegisterApplicationServiceHTTPServer(s, appSvc)
			devopsv1.RegisterPipelineServiceHTTPServer(s, pipelineSvc)
			devopsv1.RegisterPipelineRunServiceHTTPServer(s, pipelineRunSvc)
			devopsv1.RegisterArtifactServiceHTTPServer(s, artifactSvc)
			devopsv1.RegisterDeploymentServiceHTTPServer(s, deploymentSvc)
		}),
	)
}
