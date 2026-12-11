package server

import (
	"fmt"
	"log/slog"

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	platmcp "github.com/HoronLee/plateau/transport/server/mcp"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
)

// TODO: adminMCPInstructions 常量是否有更好的声明方式
const adminMCPInstructions = `Plateau Admin MCP Calling Conventions:
1. Resource names use canonical AIP patterns: "users/{user}", "oauthClients/{oauth_client}", "identityProviders/{identity_provider}", "events/{event}", "organizations/{organization}", "projects/{project}".
2. Request JSON keys and FieldMask ("updateMask") use ProtoJSON lowerCamelCase (e.g. "profile.givenName,profile.nickname", "displayName,redirectUris").
3. List "filter" and "orderBy" follow AIP-160 / AIP-132 using Proto snake_case field paths (e.g. orderBy: "create_time desc", filter: "profile.given_name = \"Alice\"").
   - Enum literals in "filter" are unquoted enum identifiers (e.g. status = USER_STATUS_ACTIVE, kind = ORGANIZATION_KIND_TEAM, state = ORGANIZATION_STATE_FROZEN).
   - String prefix/suffix/substring matching uses edge "*" wildcards with = or != (e.g. email = "*@example.com", display_name = "*admin*"); the ":" operator is not used for singular strings.
   - To inspect soft-deleted organizations, pass showDeleted=true with filter "delete_time != null"; to list projects under a soft-deleted organization, also pass showDeleted=true.
4. "admin_update_*", "admin_freeze_organization", and "admin_unfreeze_organization" accept/require the current resource "etag" for optimistic concurrency control; fetch it via "admin_get_*" or "admin_list_*" first. "reason" on "admin_freeze_organization" is optional (empty omits a user-facing reason).
5. "admin_list_events" uses dedicated typed filter parameters (such as "category", "service" like "//admin.service", "clientId", "resourceType", "resourceName", "success", "startTime", "endTime") rather than a "filter" string.`

// NewMCPServer creates the Admin MCP server.
func NewMCPServer(
	obs *obsv1.Observability,
	app *bootstrapv1.App,
	jwtCfg *jwtconfpb.JwtAuthnConfig,
	m *metrics.Metrics,
	jwtAuthn *jwt.Authenticator,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	userSvc *service.UserService,
	oauthClientSvc *service.OAuthClientService,
	idpSvc *service.IdentityProviderService,
	auditSvc *service.AuditService,
	tenantSvc *service.TenantService,
	l *slog.Logger,
) (*platmcp.Server, error) {
	authzRules := security.WithRulesFuncs(adminv1.AuthzRules)
	auditRules := security.WithRulesFuncs(adminv1.AuditRules)

	srv, err := platmcp.NewServer(
		platmcp.WithApp(app),
		platmcp.WithObservability(obs, m, l.With("scope", "admin/server/mcp")),
		platmcp.WithJWTAuthn(jwtCfg, jwtAuthn),
		platmcp.WithInstructions(adminMCPInstructions),
		platmcp.WithMiddleware(
			audit.Server(auditor, auditRules),
			openfga.Server(authorizer, authzRules),
		),
		platmcp.WithOperationFilter(openfga.NewOperationFilter(authorizer, authzRules)),
		platmcp.WithServices(func(s *platmcp.Server) {
			adminv1.RegisterUserServiceMCPServer(s, userSvc)
			adminv1.RegisterOAuthClientServiceMCPServer(s, oauthClientSvc)
			adminv1.RegisterIdentityProviderServiceMCPServer(s, idpSvc)
			adminv1.RegisterAuditServiceMCPServer(s, auditSvc)
			adminv1.RegisterTenantServiceMCPServer(s, tenantSvc)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("admin mcp server: %w", err)
	}
	return srv, nil
}
