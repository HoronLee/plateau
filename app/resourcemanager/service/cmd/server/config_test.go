package main

import (
	"os"
	"slices"
	"testing"

	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	k8sregv1 "github.com/Servora-Kit/servora/api/go/servora/registry/k8s/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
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

		loaded, err := svrconfig.Load("../../configs")
		if err != nil {
			t.Fatalf("config.Load error = %v", err)
		}
		t.Cleanup(func() { _ = loaded.Close() })

		appCfg := new(bootstrapv1.App)
		obsCfg := new(obsv1.Observability)
		serverCfg := new(serverv1.Server)
		dbCfg := new(dbv1.Database)
		clientCfg := new(clientv1.Client)
		k8sRegCfg := new(k8sregv1.Registry)
		jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
		oidcClientCfg := new(oidcpb.OIDCClient)
		openFGACfg := new(openfgapb.OpenFGA)
		kafkaCfg := new(kafkapb.Kafka)
		auditCfg := new(auditpb.AuditEmitter)
		if err := svrconfig.Scan(loaded, appCfg, obsCfg, serverCfg, dbCfg, clientCfg, jwtAuthnCfg, oidcClientCfg, openFGACfg, kafkaCfg, auditCfg); err != nil {
			t.Fatalf("config.Scan error = %v", err)
		}
		if err := loaded.Value("registry.k8s").Scan(k8sRegCfg); err != nil {
			t.Fatalf("scan registry.k8s error = %v", err)
		}

		if got := serverCfg.GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20030" {
			t.Fatalf("http listen addr = %q, want 0.0.0.0:20030", got)
		}
		if got := serverCfg.GetHttp().GetApiDocs().GetBasePath(); got != "/docs/resourcemanager" {
			t.Fatalf("http api_docs.base_path = %q, want /docs/resourcemanager", got)
		}
		if got := serverCfg.GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20031" {
			t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20031", got)
		}
		if got := appCfg.GetName(); got != "resourcemanager.service" {
			t.Fatalf("app.name = %q, want resourcemanager.service", got)
		}
		if got := appCfg.GetExternalUrl(); got != "https://api.plateau.localhost" {
			t.Fatalf("app.external_url = %q, want https://api.plateau.localhost", got)
		}
		if got := dbCfg.GetDriver(); got != "postgresql" {
			t.Fatalf("database.driver = %q, want postgresql", got)
		}
		if got := dbCfg.GetSource(); got != "postgres://postgres:postgres@postgres:5432/resourcemanager?sslmode=disable" {
			t.Fatalf("database.source = %q", got)
		}
		services := clientCfg.GetServices()
		if len(services) != 1 || services[0].GetName() != "identity.service" ||
			len(services[0].GetEndpoints()) != 1 ||
			services[0].GetEndpoints()[0].GetEndpoint() != "discovery:///identity.service" {
			t.Fatalf("unexpected client.services: %+v", services)
		}
		if got := obsCfg.GetOtlp().GetEndpoint(); got != "otel-collector:4317" {
			t.Fatalf("obs.otlp.endpoint = %q, want otel-collector:4317", got)
		}
		if !k8sRegCfg.GetEnable() {
			t.Fatalf("unexpected registry.k8s config: %+v", k8sRegCfg)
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
		loaded, err := svrconfig.Load("../../configs")
		if err != nil {
			t.Fatalf("config.Load error = %v", err)
		}
		t.Cleanup(func() { _ = loaded.Close() })

		openFGACfg := new(openfgapb.OpenFGA)
		if err := svrconfig.Scan(loaded, openFGACfg); err != nil {
			t.Fatalf("config.Scan error = %v", err)
		}
		if openFGACfg.GetStoreId() != "" || openFGACfg.GetModelId() != "" || openFGACfg.GetStoreName() != "plateau" {
			t.Fatalf("expected empty store/model IDs with store_name=plateau, got %+v", openFGACfg)
		}
	})
}
