package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	securityoidc "github.com/HoronLee/plateau/security/oidc"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	k8sregv1 "github.com/Servora-Kit/servora/api/go/servora/registry/k8s/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"APP_VERSION",
		"APP_ENV",
		"ADMIN_PUBLIC_ORIGIN",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"IDENTITY_GRPC_ENDPOINT",
		"AUDIT_GRPC_ENDPOINT",
		"RESOURCEMANAGER_GRPC_ENDPOINT",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_INTERNAL_ORIGIN",
		"ADMIN_MCP_RESOURCE_URI",
		"IDENTITY_JWKS_URI",
		"KAFKA_BROKER_ADDR",
		"AUDIT_KAFKA_TOPIC",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Setenv("IDENTITY_ADMIN_CLIENT_SECRET", "admin-secret-at-least-32-bytes!!")
	t.Setenv("IDENTITY_BOOTSTRAP_USER_EMAIL", "seed@example.com")
	t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
	t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

	entries, err := os.ReadDir("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatalf("expected flat ../../configs directory, found subdirectory %q", entry.Name())
		}
		if entry.Name() == "session.yaml" {
			t.Fatal("stateless admin service must not retain session.yaml")
		}
		raw, readErr := os.ReadFile(filepath.Join("../../configs", entry.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.Contains(string(raw), ":8443") {
			t.Fatalf("config file %s still contains legacy :8443 port", entry.Name())
		}
	}

	loaded, err := svrconfig.Load("../../configs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = loaded.Close() })

	if m, _ := loaded.Value("database").Map(); len(m) > 0 {
		t.Fatalf("stateless admin service must not configure database, got %+v", m)
	}
	appCfg := new(bootstrapv1.App)
	clientCfg := new(clientv1.Client)
	k8sRegCfg := new(k8sregv1.Registry)
	adminCfg := new(adminconf.Admin)
	oidcCfg := new(oidcpb.OIDCClient)
	openFGA := new(openfgapb.OpenFGA)
	kafkaCfg := new(kafkapb.Kafka)
	auditCfg := new(auditpb.AuditEmitter)
	jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
	if err := svrconfig.Scan(loaded, appCfg, clientCfg, adminCfg, oidcCfg, openFGA, kafkaCfg, auditCfg, jwtAuthnCfg); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Value("registry.k8s").Scan(k8sRegCfg); err != nil {
		t.Fatal(err)
	}
	if !k8sRegCfg.GetEnable() {
		t.Fatalf("expected registry.k8s.enable == true, got %+v", k8sRegCfg)
	}
	if appCfg.GetExternalUrl() != "https://admin.plateau.localhost" {
		t.Fatalf("app.external_url = %q, want https://admin.plateau.localhost", appCfg.GetExternalUrl())
	}

	if oidcCfg.GetClientId() != "admin" ||
		oidcCfg.GetIssuer() != "https://id.plateau.localhost" ||
		oidcCfg.GetInternalUrl() != "http://identity-service:20000" {
		t.Fatalf("unexpected oidc_client: %+v", oidcCfg)
	}
	if _, cleanup, err := securityoidc.NewServiceTokenMiddleware(oidcCfg); err != nil {
		t.Fatalf("NewServiceTokenMiddleware() error = %v", err)
	} else {
		cleanup()
	}

	if adminCfg.GetBootstrapAdminEmail() != "seed@example.com" {
		t.Fatalf("bootstrap_admin_email = %q, want seed@example.com", adminCfg.GetBootstrapAdminEmail())
	}
	if openFGA.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" || openFGA.GetApiUrl() != "http://openfga:8080" {
		t.Fatalf("unexpected OpenFGA config: %+v", openFGA)
	}
	if len(kafkaCfg.GetBrokers()) == 0 || kafkaCfg.GetClientId() != "admin.service" {
		t.Fatalf("Kafka config did not load: %+v", kafkaCfg)
	}
	if !auditCfg.GetEnabled() || auditCfg.GetBackend() != "kafka" || auditCfg.GetTopic() != "plateau.audit.events" {
		t.Fatalf("AuditEmitter config did not load: %+v", auditCfg)
	}
	if jwtAuthnCfg.GetIssuer() != "https://id.plateau.localhost" ||
		jwtAuthnCfg.GetAudience() != "https://admin.plateau.localhost/mcp" ||
		jwtAuthnCfg.GetJwks().GetUri() != "http://identity-service:20000/keys" {
		t.Fatalf("unexpected JwtAuthnConfig: %+v", jwtAuthnCfg)
	}
	services := clientCfg.GetServices()
	if len(services) < 3 || services[0].GetName() != "identity.service" || services[1].GetName() != "audit.service" || services[2].GetName() != "resourcemanager.service" {
		t.Fatalf("expected identity.service, audit.service, and resourcemanager.service in client.services, got %+v", services)
	}
}
