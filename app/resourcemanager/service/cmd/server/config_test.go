package main

import (
	"os"
	"slices"
	"testing"

	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/Servora-Kit/servora/core/bootstrap/config"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"RESOURCEMANAGER_DATABASE_SOURCE",
		"IDENTITY_GRPC_ENDPOINT",
		"APP_VERSION",
		"APP_ENV",
		"CLOUD_API_PUBLIC_ORIGIN",
		"CLOUD_API_AUDIENCE",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_INTERNAL_ORIGIN",
		"IDENTITY_JWKS_URI",
		"IDENTITY_RESOURCEMANAGER_CLIENT_SECRET",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
		"KAFKA_BROKER_ADDR",
		"AUDIT_KAFKA_TOPIC",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}

	t.Run("defaults", func(t *testing.T) {
		t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
		t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

		bc, loaded, err := config.LoadBootstrap("../../configs", Name, false)
		if err != nil {
			t.Fatalf("config.LoadBootstrap error = %v", err)
		}
		t.Cleanup(func() { _ = loaded.Close() })

		if got := bc.GetServer().GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20030" {
			t.Fatalf("http listen addr = %q, want 0.0.0.0:20030", got)
		}
		if got := bc.GetServer().GetHttp().GetApiDocs().GetBasePath(); got != "/docs/resourcemanager" {
			t.Fatalf("http api_docs.base_path = %q, want /docs/resourcemanager", got)
		}
		if got := bc.GetServer().GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20031" {
			t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20031", got)
		}
		if got := bc.GetApp().GetName(); got != "resourcemanager.service" {
			t.Fatalf("app.name = %q, want resourcemanager.service", got)
		}
		if got := bc.GetApp().GetExternalUrl(); got != "https://api.plateau.localhost" {
			t.Fatalf("app.external_url = %q, want https://api.plateau.localhost", got)
		}
		if got := bc.GetData().GetDatabase().GetDriver(); got != "postgresql" {
			t.Fatalf("database.driver = %q, want postgresql", got)
		}
		if got := bc.GetData().GetDatabase().GetSource(); got != "postgres://postgres:postgres@postgres:5432/resourcemanager?sslmode=disable" {
			t.Fatalf("database.source = %q", got)
		}
		services := bc.GetData().GetClient().GetServices()
		if len(services) != 1 || services[0].GetName() != "identity.service" ||
			len(services[0].GetEndpoints()) != 1 ||
			services[0].GetEndpoints()[0].GetEndpoint() != "discovery:///identity.service" {
			t.Fatalf("unexpected data.client.services: %+v", services)
		}
		if got := bc.GetObs().GetOtlp().GetEndpoint(); got != "otel-collector:4317" {
			t.Fatalf("obs.otlp.endpoint = %q, want otel-collector:4317", got)
		}
		if !bc.GetRegistry().GetKubernetes().GetEnable() || bc.GetRegistry().GetConsul() != nil {
			t.Fatalf("unexpected registry config: %+v", bc.GetRegistry())
		}

		jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
		oidcClientCfg := new(oidcpb.OIDCClient)
		openFGACfg := new(openfgapb.OpenFGA)
		kafkaCfg := new(kafkapb.Kafka)
		auditCfg := new(auditpb.AuditEmitter)
		if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, jwtAuthnCfg, oidcClientCfg, openFGACfg, kafkaCfg, auditCfg); err != nil {
			t.Fatalf("bootstrap.Scan error = %v", err)
		}

		if jwtAuthnCfg.GetIssuer() != "https://id.plateau.localhost" ||
			jwtAuthnCfg.GetAudience() != "https://api.plateau.localhost" ||
			jwtAuthnCfg.GetJwks().GetUri() != "http://identity-service:20000/keys" {
			t.Fatalf("unexpected jwt_authn_config: %+v", jwtAuthnCfg)
		}
		if oidcClientCfg.GetIssuer() != "https://id.plateau.localhost" ||
			oidcClientCfg.GetInternalUrl() != "http://identity-service:20000" ||
			oidcClientCfg.GetClientId() != "resourcemanager" ||
			oidcClientCfg.GetClientSecret() != "dev-rm-oidc-client-secret-32bytes" {
			t.Fatalf("unexpected oidc_client: %+v", oidcClientCfg)
		}
		if openFGACfg.GetApiUrl() != "http://openfga:8080" ||
			openFGACfg.GetStoreName() != "plateau" ||
			openFGACfg.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" ||
			openFGACfg.GetModelId() != "01M2AZ23CANE94JEQ5K56CS0P3" {
			t.Fatalf("unexpected open_fga: %+v", openFGACfg)
		}
		if !slices.Equal(kafkaCfg.GetBrokers(), []string{"kafka:9092"}) ||
			kafkaCfg.GetClientId() != "resourcemanager.service" ||
			kafkaCfg.GetRequiredAcks() != -1 {
			t.Fatalf("unexpected kafka: %+v", kafkaCfg)
		}
		if !auditCfg.GetEnabled() ||
			auditCfg.GetBackend() != "kafka" ||
			auditCfg.GetTopic() != "plateau.audit.events" {
			t.Fatalf("unexpected audit_emitter: %+v", auditCfg)
		}
	})

	t.Run("store_name_discovery_without_store_id", func(t *testing.T) {
		bc, loaded, err := config.LoadBootstrap("../../configs", Name, false)
		if err != nil {
			t.Fatalf("config.LoadBootstrap error = %v", err)
		}
		t.Cleanup(func() { _ = loaded.Close() })

		openFGACfg := new(openfgapb.OpenFGA)
		if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, openFGACfg); err != nil {
			t.Fatalf("bootstrap.Scan error = %v", err)
		}
		if openFGACfg.GetStoreId() != "" || openFGACfg.GetModelId() != "" || openFGACfg.GetStoreName() != "plateau" {
			t.Fatalf("expected empty store/model IDs with store_name=plateau, got %+v", openFGACfg)
		}
	})
}
