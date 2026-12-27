package main

import (
	"os"
	"slices"
	"testing"
	"time"

	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	capv1 "github.com/HoronLee/plateau/api/gen/go/plateau/security/cap/v1"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	mailpb "github.com/Servora-Kit/servora/api/go/servora/infra/mail/v1"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	redispb "github.com/Servora-Kit/servora/api/go/servora/infra/redis/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
	"github.com/Servora-Kit/servora/security/session"
	"github.com/alexedwards/scs/v2/memstore"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"IDENTITY_DATABASE_SOURCE",
		"APP_VERSION",
		"APP_ENV",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_SESSION_COOKIE_NAME",
		"SESSION_COOKIE_SECURE",
		"LOG_LEVEL",
		"IDENTITY_BOOTSTRAP_USER_EMAIL",
		"IDENTITY_BOOTSTRAP_USER_PASSWORD",
		"NATS_URL",
		"NATS_TOKEN",
		"AUDIT_NATS_SUBJECT",
		"IDENTITY_SMTP_HOST",
		"IDENTITY_SMTP_PORT",
		"IDENTITY_SMTP_USERNAME",
		"IDENTITY_SMTP_PASSWORD",
		"IDENTITY_SMTP_TLS",
		"IDENTITY_SMTP_SKIP_VERIFY_SSL",
		"IDENTITY_MAIL_FROM_ADDRESS",
		"IDENTITY_MAIL_FROM_NAME",
		"IDENTITY_OIDC_SIGNING_KEY_PATH",
		"IDENTITY_OIDC_CRYPTO_KEY_PATH",
		"ADMIN_MCP_RESOURCE_URI",
		"IDENTITY_ADMIN_CLIENT_SECRET",
		"ADMIN_OIDC_REDIRECT_URI",
		"ADMIN_PUBLIC_ORIGIN",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
		"IDENTITY_REDIS_ADDR",
		"IDENTITY_REDIS_PASSWORD",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Setenv("IDENTITY_CAP_SIGNING_SECRET", "cap-signing-secret-at-least-32-bytes")

	t.Run("defaults", func(t *testing.T) {
		t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
		t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

		loaded, err := svrconfig.Load("../../configs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = loaded.Close() })

		appCfg := new(bootstrapv1.App)
		obsCfg := new(obsv1.Observability)
		serverCfg := new(serverv1.Server)
		dbCfg := new(dbv1.Database)
		identityCfg := new(identityconf.Identity)
		oidcCfg := new(identityconf.OIDC)
		capCfg := new(capv1.CAP)
		redisCfg := new(redispb.Redis)
		mailCfg := new(mailpb.Mail)
		openFGA := new(openfgapb.OpenFGA)
		httpSession := new(sessionpb.Session)
		natsCfg := new(natspb.NATS)
		auditCfg := new(auditpb.AuditEmitter)
		if err := svrconfig.Scan(loaded, appCfg, obsCfg, serverCfg, dbCfg, identityCfg, oidcCfg, capCfg, redisCfg, mailCfg, openFGA, httpSession, natsCfg, auditCfg); err != nil {
			t.Fatal(err)
		}

		if got := serverCfg.GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20000" {
			t.Fatalf("http listen addr = %q, want 0.0.0.0:20000", got)
		}
		if got := serverCfg.GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20001" {
			t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20001", got)
		}
		if dbCfg.GetDsn() != "postgres://postgres:postgres@127.0.0.1:5432/identity?sslmode=disable" {
			t.Fatal("unexpected Identity database source")
		}
		if got := appCfg.GetExternalUrl(); got != "https://id.framework.localhost" {
			t.Fatalf("app.external_url = %q, want https://id.framework.localhost", got)
		}
		backends := obsCfg.GetLog().GetBackends()
		if len(backends) != 2 || backends[0].GetStdout() == nil || backends[1].GetFile().GetPath() != "./logs/identity.log" ||
			obsCfg.GetTrace().GetEnable() || obsCfg.GetMetrics().GetOtlp().GetEnable() {
			t.Fatal("expected local stdout and file logging without telemetry export")
		}

		if mailCfg.GetSmtp().GetHost() != "127.0.0.1" || mailCfg.GetSmtp().GetPort() != 1025 || mailCfg.GetSmtp().GetTls() {
			t.Fatalf("unexpected mail smtp defaults: %+v", mailCfg.GetSmtp())
		}
		if redisCfg.GetAddr() != "127.0.0.1:6379" {
			t.Fatalf("redis.addr = %q, want 127.0.0.1:6379", redisCfg.GetAddr())
		}
		store := memstore.NewWithCleanupInterval(0)
		manager, err := session.New(httpSession, store)
		if err != nil {
			t.Fatal(err)
		}
		if manager.Lifetime != 30*24*time.Hour || manager.IdleTimeout != 7*24*time.Hour || !manager.Cookie.Secure || !manager.Cookie.HttpOnly {
			t.Fatal("session configuration/defaults did not load")
		}
		if oidcCfg.GetServiceAccessTokenTtl().AsDuration() != 5*time.Minute ||
			identityCfg.GetBootstrapUserEmail() != "admin@framework.local" ||
			identityCfg.GetBootstrapUserPassword() != "" ||
			oidcCfg.GetIssuer() != appCfg.GetExternalUrl() ||
			oidcCfg.GetSigningKeyPath() != "./configs/secrets/oidc-signing.pem" ||
			oidcCfg.GetCryptoKeyPath() != "./configs/secrets/oidc-crypto.key" {
			t.Fatal("identity/oidc defaults mismatch")
		}
		if openFGA.GetApiUrl() != "http://127.0.0.1:18080" || openFGA.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" || openFGA.GetStoreName() != "plateau" {
			t.Fatalf("unexpected OpenFGA config: %+v", openFGA)
		}
		if !slices.Equal(natsCfg.GetUrls(), []string{"nats://127.0.0.1:4222"}) ||
			natsCfg.GetName() != "identity.service" {
			t.Fatalf("unexpected NATS config: %+v", natsCfg)
		}
		if !auditCfg.GetEnabled() || auditCfg.GetSubject() != "plateau.audit.events" {
			t.Fatalf("unexpected AuditEmitter config: %+v", auditCfg)
		}
		if !slices.Equal(oidcCfg.GetAllowedResources(), []string{"https://admin.framework.localhost/mcp"}) || !oidcCfg.GetCimdEnabled() {
			t.Fatal("expected only the Admin MCP resource with CIMD enabled")
		}
		if len(oidcCfg.GetClients()) != 1 {
			t.Fatalf("expected only the Admin client, got %d static OIDC clients", len(oidcCfg.GetClients()))
		}
		adminClient := oidcCfg.GetClients()[0]
		if adminClient.GetClientId() != "admin" ||
			!adminClient.GetTrusted() ||
			!slices.Equal(adminClient.GetRedirectUris(), []string{"https://admin.framework.localhost/v1/admin/auth/callback"}) ||
			!slices.Equal(adminClient.GetPostLogoutRedirectUris(), []string{"https://admin.framework.localhost"}) ||
			!slices.Equal(adminClient.GetAllowedScopes(), []string{"openid", "profile", "email", "offline_access"}) ||
			!slices.Equal(adminClient.GetAllowedGrantTypes(), []string{"authorization_code", "refresh_token", "client_credentials"}) ||
			!slices.Equal(adminClient.GetAudiences(), []string{"identity", "audit"}) {
			t.Fatal("unexpected Admin OIDC client configuration")
		}
	})

	t.Run("deployment_origins", func(t *testing.T) {
		const source = "postgres://identity@postgres:5432/identity?sslmode=disable"
		const issuer = "https://id.example.org"
		const admin = "https://admin.example.org"
		t.Setenv("IDENTITY_DATABASE_SOURCE", source)
		t.Setenv("IDENTITY_PUBLIC_ORIGIN", issuer)
		t.Setenv("ADMIN_PUBLIC_ORIGIN", admin)
		t.Setenv("ADMIN_OIDC_REDIRECT_URI", admin+"/v1/admin/auth/callback")
		t.Setenv("ADMIN_MCP_RESOURCE_URI", admin+"/mcp")
		t.Setenv("IDENTITY_ADMIN_CLIENT_SECRET", "test-client-secret-for-deployment-origins")

		loaded, err := svrconfig.Load("../../configs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = loaded.Close() })
		app := new(bootstrapv1.App)
		db := new(dbv1.Database)
		oidc := new(identityconf.OIDC)
		if err := svrconfig.Scan(loaded, app, db, oidc); err != nil {
			t.Fatal(err)
		}
		if db.GetDsn() != source || app.GetExternalUrl() != issuer || oidc.GetIssuer() != issuer ||
			!slices.Equal(oidc.GetAllowedResources(), []string{admin + "/mcp"}) || len(oidc.GetClients()) != 1 {
			t.Fatal("deployment must use the internal database and public issuer and resource")
		}
		client := oidc.GetClients()[0]
		if client.GetClientSecret() != os.Getenv("IDENTITY_ADMIN_CLIENT_SECRET") ||
			!slices.Equal(client.GetRedirectUris(), []string{admin + "/v1/admin/auth/callback"}) ||
			!slices.Equal(client.GetPostLogoutRedirectUris(), []string{admin}) {
			t.Fatal("Admin registration must use the deployment credentials and public redirects")
		}
	})

	t.Run("store_name_discovery_without_store_id", func(t *testing.T) {
		loaded, err := svrconfig.Load("../../configs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = loaded.Close() })

		openFGA := new(openfgapb.OpenFGA)
		if err := svrconfig.Scan(loaded, openFGA); err != nil {
			t.Fatal(err)
		}
		if openFGA.GetStoreId() != "" || openFGA.GetModelId() != "" || openFGA.GetStoreName() != "plateau" {
			t.Fatalf("expected empty store/model IDs with store_name=plateau, got %+v", openFGA)
		}
	})
}
