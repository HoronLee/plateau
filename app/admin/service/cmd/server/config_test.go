package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	securityoidc "github.com/HoronLee/plateau/security/oidc"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
	"github.com/Servora-Kit/servora/security/session"
	"github.com/alexedwards/scs/v2/memstore"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE", "APP_VERSION", "APP_ENV", "LOG_LEVEL", "ADMIN_PUBLIC_ORIGIN", "ADMIN_OIDC_REDIRECT_URI",
		"ADMIN_SESSION_COOKIE_NAME", "SESSION_COOKIE_SECURE",
		"IDENTITY_GRPC_ENDPOINT", "AUDIT_GRPC_ENDPOINT", "IDENTITY_PUBLIC_ORIGIN", "IDENTITY_INTERNAL_ORIGIN",
		"ADMIN_MCP_RESOURCE_URI", "IDENTITY_JWKS_URI", "NATS_URL", "NATS_TOKEN", "AUDIT_NATS_SUBJECT",
		"FGA_API_URL", "FGA_STORE_NAME", "FGA_API_TOKEN",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	const dsn = "postgres://127.0.0.1:5432/admin_test?sslmode=disable"
	t.Setenv("ADMIN_DATABASE_SOURCE", dsn)
	t.Setenv("ADMIN_OIDC_COOKIE_SECRET", strings.Repeat("x", 32))
	t.Setenv("IDENTITY_ADMIN_CLIENT_SECRET", "admin-secret-at-least-32-bytes!!")
	t.Setenv("IDENTITY_BOOTSTRAP_USER_EMAIL", "seed@example.com")
	t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
	t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

	loaded, err := svrconfig.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loaded.Close() })

	appCfg := new(bootstrapv1.App)
	clientCfg := new(clientv1.Client)
	dbCfg := new(dbv1.Database)
	sessionCfg := new(sessionpb.Session)
	obs := new(obsv1.Observability)
	adminCfg := new(adminconf.Admin)
	oidcCfg := new(oidcpb.OIDCClient)
	openFGA := new(openfgapb.OpenFGA)
	natsCfg := new(natspb.NATS)
	auditCfg := new(auditpb.AuditEmitter)
	jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
	if err := svrconfig.Scan(loaded, appCfg, clientCfg, dbCfg, sessionCfg, obs, adminCfg, oidcCfg, openFGA, natsCfg, auditCfg, jwtAuthnCfg); err != nil {
		t.Fatal(err)
	}
	if dbCfg.GetDsn() != dsn || adminCfg.GetBootstrapAdminEmail() != "seed@example.com" {
		t.Fatal("Admin database or initial administrator override was not applied")
	}
	manager, err := session.New(sessionCfg, memstore.NewWithCleanupInterval(0))
	if err != nil {
		t.Fatal(err)
	}
	if manager.IdleTimeout != 0 {
		t.Fatal("sliding idle expiry would re-commit in-flight sessions after logout")
	}
	if c := manager.Cookie; c.Name != "__Host-admin_session" || c.Domain != "" || c.Path != "/" || !c.Secure || !c.HttpOnly {
		t.Fatalf("insecure admin session cookie: %+v", c)
	}
	if obs.GetTrace().GetEnable() || obs.GetMetrics().GetOtlp().GetEnable() {
		t.Fatal("offline deployment should not push telemetry")
	}
	if appCfg.GetExternalUrl() != "https://admin.framework.localhost" || oidcCfg.GetClientId() != "admin" ||
		oidcCfg.GetIssuer() != "https://id.framework.localhost" || oidcCfg.GetInternalUrl() != "http://127.0.0.1:20000" ||
		oidcCfg.GetRedirectUri() != appCfg.GetExternalUrl()+"/v1/admin/auth/callback" || len(oidcCfg.GetCookieSecret()) != 32 {
		t.Fatal("unexpected browser OIDC origin, callback or handshake configuration")
	}
	_, cleanup, err := securityoidc.NewServiceTokenMiddleware(oidcCfg)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if openFGA.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" || openFGA.GetApiUrl() != "http://127.0.0.1:18080" {
		t.Fatal("unexpected OpenFGA configuration")
	}
	if !slices.Equal(natsCfg.GetUrls(), []string{"nats://127.0.0.1:4222"}) || natsCfg.GetName() != "admin.service" ||
		!auditCfg.GetEnabled() || auditCfg.GetSubject() != "plateau.audit.events" {
		t.Fatal("unexpected audit emitter configuration")
	}
	if jwtAuthnCfg.GetIssuer() != oidcCfg.GetIssuer() || jwtAuthnCfg.GetAudience() != appCfg.GetExternalUrl()+"/mcp" ||
		jwtAuthnCfg.GetJwks().GetUri() != oidcCfg.GetInternalUrl()+"/keys" {
		t.Fatal("MCP must verify public issuer and resource via the internal JWKS endpoint")
	}
	services := clientCfg.GetServices()
	if len(services) != 2 {
		t.Fatalf("unexpected downstream services: %v", services)
	}
	endpoints := map[string]string{"identity.service": "127.0.0.1:20001", "audit.service": "127.0.0.1:20011"}
	for _, svc := range services {
		want := endpoints[svc.GetName()]
		delete(endpoints, svc.GetName())
		if want == "" || len(svc.GetEndpoints()) != 1 || svc.GetEndpoints()[0].GetEndpoint() != want {
			t.Fatalf("unexpected direct endpoint: %v", svc)
		}
	}
}
