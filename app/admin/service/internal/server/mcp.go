package server

import (
	"fmt"
	"log/slog"

	adminauditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/audit/v1"
	adminclientpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/client/v1"
	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	adminuserpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/user/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	platmcp "github.com/Servora-Kit/plateau/transport/server/mcp"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	"github.com/Servora-Kit/servora/transport/server/middleware"
)

// TODO: adminMCPInstructions 常量是否有更好的声明方式
const adminMCPInstructions = `Plateau Admin MCP Calling Conventions:
1. Resource names use canonical AIP patterns: "users/{user}", "oauthClients/{oauth_client}", "identityProviders/{identity_provider}", "events/{event}".
2. Request JSON keys and FieldMask ("updateMask") use ProtoJSON lowerCamelCase (e.g. "profile.givenName,profile.nickname", "displayName,redirectUris").
3. List "filter" and "orderBy" follow AIP-160 / AIP-132 using Proto snake_case field paths (e.g. orderBy: "create_time desc", filter: "profile.given_name = \"Alice\"").
   - Enum literals in "filter" are unquoted enum identifiers (e.g. status = USER_STATUS_ACTIVE).
   - String prefix/suffix/substring matching uses edge "*" wildcards with = or != (e.g. email = "*@example.com", display_name = "*admin*"); the ":" operator is not used for singular strings.
4. "admin_update_*" tools require the current resource "etag" inside the resource object for optimistic concurrency control; fetch it via "admin_get_*" or "admin_list_*" first.
5. "admin_list_events" uses dedicated typed filter parameters (such as "category", "service" like "//admin.service", "clientId", "resourceType", "resourceName", "success", "startTime", "endTime") rather than a "filter" string.`

// NewMCPServer creates the Admin MCP server.
func NewMCPServer(
	obs *corepb.Observability,
	app *corepb.App,
	jwtCfg *jwtconfpb.JwtAuthnConfig,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	userSvc *service.UserService,
	oauthClientSvc *service.OAuthClientService,
	idpSvc *service.IdentityProviderService,
	auditSvc *service.AuditService,
	l *slog.Logger,
) (*platmcp.Server, error) {
	log := l.With("scope", "admin/server/mcp")
	authzRules := security.WithRulesFuncs(adminuserpb.AuthzRules, adminclientpb.AuthzRules, adminidpv1.AuthzRules, adminauditpb.AuthzRules)
	auditRules := security.WithRulesFuncs(adminuserpb.AuditRules, adminclientpb.AuditRules, adminidpv1.AuditRules, adminauditpb.AuditRules)

	ms := middleware.NewChainBuilder(log).
		WithTrace(obs.GetTrace()).
		WithMetrics(m).
		Build()
	ms = append(
		ms,
		audit.Server(auditor, auditRules),
		openfga.Server(authorizer, authzRules),
	)

	srv, err := platmcp.NewServer(
		platmcp.WithApp(app),
		platmcp.WithJWTAuthn(jwtCfg, jwtAuthn),
		platmcp.WithInstructions(adminMCPInstructions),
		platmcp.WithLogger(log),
		platmcp.WithMiddleware(ms...),
		platmcp.WithOperationFilter(openfga.NewOperationFilter(authorizer, authzRules)),
		platmcp.WithServices(func(s *platmcp.Server) {
			adminuserpb.RegisterUserServiceMCPServer(s, userSvc)
			adminclientpb.RegisterOAuthClientServiceMCPServer(s, oauthClientSvc)
			adminidpv1.RegisterIdentityProviderServiceMCPServer(s, idpSvc)
			adminauditpb.RegisterAuditServiceMCPServer(s, auditSvc)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("admin mcp server: %w", err)
	}
	return srv, nil
}
