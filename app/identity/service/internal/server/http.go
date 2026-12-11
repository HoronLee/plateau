package server

import (
	"fmt"
	"log/slog"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	"github.com/HoronLee/plateau/app/identity/service/internal/assets"
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	"github.com/HoronLee/plateau/app/identity/service/internal/idp"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc"
	"github.com/HoronLee/plateau/app/identity/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/HoronLee/plateau/security/cap"
	httpsession "github.com/HoronLee/plateau/security/session"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/Servora-Kit/servora/transport/server/http/health"
	"github.com/alexedwards/scs/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer creates the Identity HTTP server.
func NewHTTPServer(c *serverv1.Server, obs *obsv1.Observability, app *bootstrapv1.App, m *metrics.Metrics, captcha *cap.Cap, oidcProvider *oidc.Provider, idpHandler *idp.Handler, manager *scs.SessionManager, sessionAuthn *identityauthn.SessionAuthenticator, auditor audit.Auditor, authorizer *openfga.Authorizer, authn *service.AuthnService, sessions *service.SessionService, account *service.AccountService, l *slog.Logger) (*khttp.Server, error) {
	browserFilter, err := httpsession.NewFilter(manager, httpsession.FilterConfig{
		PublicOrigin:     app.GetExternalUrl(),
		JSONPrefixes:     []string{"/v1/identity/"},
		SameOriginPaths:  []string{"/authorize/callback"},
		CrossOriginPaths: []string{"/authorize", "/end_session"},
	})
	if err != nil {
		return nil, fmt.Errorf("http server: %w", err)
	}

	return svrhttp.NewServer(
		svrhttp.WithConfig(c.GetHttp()),
		svrhttp.WithAPIDocsData(assets.OpenAPI),
		svrhttp.WithObservability(obs, m, l.With("scope", "identity/server/http")),
		svrhttp.WithFilter(browserFilter),
		svrhttp.WithMiddleware(
			session.Server(sessionAuthn, security.WithRulesFuncs(identityv1.AuthnRules)),
			audit.Server(auditor, security.WithRulesFuncs(identityv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(identityv1.AuthzRules)),
		),
		svrhttp.WithHealthCheck(health.NewHandler()),
		svrhttp.WithServices(func(s *khttp.Server) {
			cap.Register(s, captcha)
			oidc.RegisterHTTPServer(s, oidcProvider, auditor)
			idp.RegisterHTTPServer(s, idpHandler, auditor)
			identityv1.RegisterAuthnServiceHTTPServer(s, authn)
			identityv1.RegisterSessionServiceHTTPServer(s, sessions)
			identityv1.RegisterAccountServiceHTTPServer(s, account)
		}),
	)
}
