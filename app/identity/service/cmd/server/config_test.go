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
	kafkapb "github.com/Servora-Kit/servora/api/go/servora/infra/kafka/v1"
	mailpb "github.com/Servora-Kit/servora/api/go/servora/infra/mail/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	redispb "github.com/Servora-Kit/servora/api/go/servora/infra/redis/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	k8sregv1 "github.com/Servora-Kit/servora/api/go/servora/registry/k8s/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
	"github.com/Servora-Kit/servora/security/session"
	"github.com/alexedwards/scs/v2/memstore"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"IDENTITY_DATABASE_DSN",
		"APP_VERSION",
		"APP_ENV",
		"IDENTITY_PUBLIC_ORIGIN",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"IDENTITY_BOOTSTRAP_USER_EMAIL",
		"IDENTITY_BOOTSTRAP_USER_PASSWORD",
		"KAFKA_BROKER_ADDR",
		"AUDIT_KAFKA_TOPIC",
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
		"CLOUD_API_PUBLIC_ORIGIN",
		"IDENTITY_ADMIN_CLIENT_SECRET",
		"IDENTITY_RESOURCEMANAGER_CLIENT_SECRET",
		"ADMIN_OIDC_REDIRECT_URI",
		"ADMIN_OIDC_POST_LOGOUT_REDIRECT_URI",
		"ADMIN_PUBLIC_ORIGIN",
		"IDENTITY_BLOG_CLIENT_SECRET",
		"BLOG_OIDC_REDIRECT_URI",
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
		k8sRegCfg := new(k8sregv1.Registry)
		identityCfg := new(identityconf.Identity)
		oidcCfg := new(identityconf.OIDC)
		capCfg := new(capv1.CAP)
		redisCfg := new(redispb.Redis)
		mailCfg := new(mailpb.Mail)
		openFGA := new(openfgapb.OpenFGA)
		httpSession := new(sessionpb.Session)
		kafkaCfg := new(kafkapb.Kafka)
		auditCfg := new(auditpb.AuditEmitter)
		if err := svrconfig.Scan(loaded, appCfg, obsCfg, serverCfg, dbCfg, identityCfg, oidcCfg, capCfg, redisCfg, mailCfg, openFGA, httpSession, kafkaCfg, auditCfg); err != nil {
			t.Fatal(err)
		}
		if err := loaded.Value("registry.k8s").Scan(k8sRegCfg); err != nil {
			t.Fatal(err)
		}

		if !k8sRegCfg.GetEnable() {
			t.Fatalf("unexpected registry.k8s config: %+v", k8sRegCfg)
		}
		if got := serverCfg.GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20000" {
			t.Fatalf("http listen addr = %q, want 0.0.0.0:20000", got)
		}
		if got := serverCfg.GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20001" {
			t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20001", got)
		}
		if got := dbCfg.GetDsn(); got != "postgres://postgres:postgres@postgres:5432/identity?sslmode=disable" {
			t.Fatalf("database.dsn = %q", got)
		}
		if got := appCfg.GetExternalUrl(); got != "https://id.plateau.localhost" {
			t.Fatalf("app.external_url = %q, want https://id.plateau.localhost", got)
		}
		if got := obsCfg.GetOtlp().GetEndpoint(); got != "otel-collector:4317" {
			t.Fatalf("obs.otlp.endpoint = %q, want otel-collector:4317", got)
		}

		if mailCfg.GetSmtp().GetHost() != "mailpit" || mailCfg.GetSmtp().GetPort() != 1025 || mailCfg.GetSmtp().GetTls() {
			t.Fatalf("unexpected mail smtp defaults: %+v", mailCfg.GetSmtp())
		}
		if redisCfg.GetAddr() != "redis:6379" {
			t.Fatalf("redis.addr = %q, want redis:6379", redisCfg.GetAddr())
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
			identityCfg.GetBootstrapUserEmail() != "admin@plateau.local" ||
			identityCfg.GetBootstrapUserPassword() != "" ||
			oidcCfg.GetIssuer() != "https://id.plateau.localhost" ||
			oidcCfg.GetSigningKeyPath() != "./configs/secrets/oidc-signing.pem" ||
			oidcCfg.GetCryptoKeyPath() != "./configs/secrets/oidc-crypto.key" {
			t.Fatalf("identity/oidc defaults mismatch: identity=%+v oidc=%+v", identityCfg, oidcCfg)
		}
		if openFGA.GetApiUrl() != "http://openfga:8080" || openFGA.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" || openFGA.GetStoreName() != "plateau" {
			t.Fatalf("unexpected OpenFGA config: %+v", openFGA)
		}
		if !slices.Equal(kafkaCfg.GetBrokers(), []string{"kafka:9092"}) ||
			kafkaCfg.GetClientId() != "identity.service" ||
			kafkaCfg.GetRequiredAcks() != kafkapb.RequiredAcks_REQUIRED_ACKS_ALL {
			t.Fatalf("unexpected Kafka config: %+v", kafkaCfg)
		}
		if !auditCfg.GetEnabled() || auditCfg.GetBackend() != "kafka" || auditCfg.GetTopic() != "plateau.audit.events" {
			t.Fatalf("unexpected AuditEmitter config: %+v", auditCfg)
		}
		if !slices.Equal(oidcCfg.GetAllowedResources(), []string{"https://admin.plateau.localhost/mcp", "https://api.plateau.localhost"}) || !oidcCfg.GetCimdEnabled() {
			t.Fatalf("unexpected OIDC allowed_resources / cimd_enabled: %+v", oidcCfg)
		}
		if len(oidcCfg.GetClients()) != 4 {
			t.Fatalf("expected 4 static OIDC clients, got %d", len(oidcCfg.GetClients()))
		}
		adminClient := oidcCfg.GetClients()[0]
		if adminClient.GetClientId() != "admin" ||
			!adminClient.GetTrusted() ||
			!slices.Equal(adminClient.GetRedirectUris(), []string{"https://admin.plateau.localhost/oauth2/callback"}) ||
			!slices.Equal(adminClient.GetPostLogoutRedirectUris(), []string{"https://admin.plateau.localhost/", "https://admin.plateau.localhost"}) ||
			!slices.Equal(adminClient.GetAllowedScopes(), []string{"openid", "profile", "email", "offline_access"}) ||
			!slices.Equal(adminClient.GetAllowedGrantTypes(), []string{"authorization_code", "refresh_token", "client_credentials"}) ||
			!slices.Equal(adminClient.GetAudiences(), []string{"identity", "audit", "https://api.plateau.localhost"}) {
			t.Fatalf("unexpected admin OIDC client config: %+v", adminClient)
		}
		consoleClient := oidcCfg.GetClients()[1]
		if consoleClient.GetClientId() != "console" ||
			!consoleClient.GetTrusted() ||
			!slices.Equal(consoleClient.GetRedirectUris(), []string{"https://console.plateau.localhost/oauth2/callback"}) ||
			!slices.Equal(consoleClient.GetPostLogoutRedirectUris(), []string{"https://console.plateau.localhost/", "https://console.plateau.localhost"}) ||
			!slices.Equal(consoleClient.GetAllowedScopes(), []string{"openid", "profile", "email", "offline_access"}) ||
			!slices.Equal(consoleClient.GetAllowedGrantTypes(), []string{"authorization_code", "refresh_token"}) ||
			!slices.Equal(consoleClient.GetAudiences(), []string{"https://api.plateau.localhost"}) {
			t.Fatalf("unexpected console OIDC client config: %+v", consoleClient)
		}
		rmClient := oidcCfg.GetClients()[2]
		if rmClient.GetClientId() != "resourcemanager" ||
			!rmClient.GetTrusted() ||
			!slices.Equal(rmClient.GetAllowedGrantTypes(), []string{"client_credentials"}) ||
			!slices.Equal(rmClient.GetAudiences(), []string{"identity"}) {
			t.Fatalf("unexpected resourcemanager OIDC client config: %+v", rmClient)
		}
		blogClient := oidcCfg.GetClients()[3]
		if blogClient.GetClientId() != "blog" ||
			!blogClient.GetTrusted() ||
			!slices.Equal(blogClient.GetRedirectUris(), []string{"https://blog.plateau.localhost/v1/blog/auth/callback"}) {
			t.Fatalf("unexpected blog OIDC client config: %+v", blogClient)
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
