package server

import (
	"log/slog"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/assets"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the ResourceManager HTTP server (:20030) protected by Tenant Bearer JWT AuthN (human + service_account).
func NewHTTPServer(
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
) (*khttp.Server, error) {
	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithObservability(obs, m, l.With("scope", "resourcemanager/server/http")),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		svrhttp.WithMiddleware(
			jwt.ServerFor[jwt.TenantClaims](jwtAuthn, security.WithRulesFuncs(resourcemanagerv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(resourcemanagerv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(resourcemanagerv1.AuthzRules)),
		),
		svrhttp.WithServices(func(s *khttp.Server) {
			resourcemanagerv1.RegisterOrganizationServiceHTTPServer(s, orgSvc)
			resourcemanagerv1.RegisterProjectServiceHTTPServer(s, projSvc)
			resourcemanagerv1.RegisterMembershipServiceHTTPServer(s, memberSvc)
			resourcemanagerv1.RegisterServiceAccountServiceHTTPServer(s, saSvc)
		}),
	)
}
