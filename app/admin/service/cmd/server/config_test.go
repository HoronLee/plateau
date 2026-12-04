package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	sessionpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/session/v1"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	securityoidc "github.com/Servora-Kit/plateau/security/oidc"
	"github.com/Servora-Kit/plateau/security/session"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/Servora-Kit/servora/core/bootstrap/config"
	"github.com/alexedwards/scs/v2/memstore"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func TestDevelopmentConfigScan(t *testing.T) {
	for _, environment := range []string{"local", "docker"} {
		t.Run(environment, func(t *testing.T) {
			t.Setenv("IDENTITY_ADMIN_CLIENT_SECRET", "admin-secret-at-least-32-bytes!!")
			t.Setenv("ADMIN_OIDC_COOKIE_SECRET", "admin-cookie-secret-at-least-32-bytes")
			t.Setenv("IDENTITY_BOOTSTRAP_USER_EMAIL", "seed@example.com")
			t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
			t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

			bc, loaded, err := config.LoadBootstrap("../../configs/"+environment, "admin.service", false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = loaded.Close() })

			adminCfg := new(adminconf.Admin)
			oidcCfg := new(oidcpb.OIDCClient)
			openFGA := new(openfgapb.OpenFGA)
			httpSession := new(sessionpb.Session)
			kafkaCfg := new(kafkapb.Kafka)
			auditCfg := new(auditpb.AuditEmitter)
			jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
			if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, adminCfg, oidcCfg, openFGA, httpSession, kafkaCfg, auditCfg, jwtAuthnCfg); err != nil {
				t.Fatal(err)
			}

			store := memstore.NewWithCleanupInterval(0)
			manager, err := session.New(httpSession, store)
			if err != nil {
				t.Fatal(err)
			}
			if manager.Lifetime != 24*time.Hour || manager.IdleTimeout != 8*time.Hour || !manager.Cookie.Secure || !manager.Cookie.HttpOnly {
				t.Fatalf("unexpected session manager config for %s: lifetime=%v idle=%v secure=%v", environment, manager.Lifetime, manager.IdleTimeout, manager.Cookie.Secure)
			}

			issuer := strings.TrimRight(oidcCfg.GetIssuer(), "/")
			stubHTTP := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(
						`{"issuer":"` + issuer + `","authorization_endpoint":"` + issuer + `/authorize","token_endpoint":"` + issuer + `/oauth/token","jwks_uri":"` + issuer + `/keys"}`,
					)),
				}, nil
			})}
			if _, err := securityoidc.NewRelyingParty(t.Context(), oidcCfg, securityoidc.WithHTTPClient(stubHTTP)); err != nil {
				t.Fatalf("NewRelyingParty(%s) error = %v", environment, err)
			}
			if _, cleanup, err := securityoidc.NewServiceTokenMiddleware(oidcCfg); err != nil {
				t.Fatalf("NewServiceTokenMiddleware(%s) error = %v", environment, err)
			} else {
				cleanup()
			}

			if adminCfg.GetBootstrapAdminEmail() != "seed@example.com" {
				t.Fatalf("bootstrap_admin_email = %q, want seed@example.com", adminCfg.GetBootstrapAdminEmail())
			}
			if openFGA.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" || openFGA.GetApiUrl() == "" {
				t.Fatal("OpenFGA config did not load")
			}
			if len(kafkaCfg.GetBrokers()) == 0 || kafkaCfg.GetClientId() != "admin.service" {
				t.Fatalf("Kafka config did not load: %+v", kafkaCfg)
			}
			if !auditCfg.GetEnabled() || auditCfg.GetBackend() != "kafka" || auditCfg.GetTopic() != "plateau.audit.events" {
				t.Fatalf("AuditEmitter config did not load: %+v", auditCfg)
			}
			if jwtAuthnCfg.GetIssuer() == "" || !strings.HasSuffix(jwtAuthnCfg.GetAudience(), "/mcp") || jwtAuthnCfg.GetJwks().GetUri() == "" {
				t.Fatalf("JwtAuthnConfig did not load: %+v", jwtAuthnCfg)
			}
			services := bc.GetData().GetClient().GetServices()
			if len(services) < 3 || services[0].GetName() != "identity.service" || services[1].GetName() != "audit.service" || services[2].GetName() != "resourcemanager.service" {
				t.Fatalf("expected identity.service, audit.service, and resourcemanager.service in data.client.services, got %+v", services)
			}
		})
	}
}
