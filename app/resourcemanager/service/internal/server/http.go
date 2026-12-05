package server

import (
	"log/slog"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/assets"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the ResourceManager HTTP server (:20030) protected by Tenant Bearer JWT AuthN (human + service_account).
func NewHTTPServer(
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
