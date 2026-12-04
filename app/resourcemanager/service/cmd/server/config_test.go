package main

import (
	"os"
	"strings"
	"testing"

	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/Servora-Kit/servora/core/bootstrap/config"
)

func clearResourceManagerEnvOverrides(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"RESOURCEMANAGER_PUBLIC_ORIGIN",
		"RESOURCEMANAGER_AUDIENCE",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_JWKS_URI",
		"FGA_API_URL",
		"FGA_STORE_NAME",
		"KAFKA_BROKER_ADDR",
		"AUDIT_KAFKA_TOPIC",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
}

func TestDevelopmentConfigScan(t *testing.T) {
	tests := []struct {
		env          string
		wantIssuer   string
		wantAudience string
		wantJWKS     string
		wantFGAURL   string
		wantBroker   string
		wantExtURL   string
	}{
		{
			env:          "local",
			wantIssuer:   "https://id.plateau.localhost:8443",
			wantAudience: "https://rm.plateau.localhost:8443",
			wantJWKS:     "http://127.0.0.1:20000/keys",
			wantFGAURL:   "http://localhost:18080",
			wantBroker:   "127.0.0.1:29092",
			wantExtURL:   "https://rm.plateau.localhost:8443",
		},
		{
			env:          "docker",
			wantIssuer:   "https://id.plateau.local",
			wantAudience: "https://rm.plateau.local",
			wantJWKS:     "https://id.plateau.local/keys",
			wantFGAURL:   "http://openfga:8080",
			wantBroker:   "kafka:9092",
			wantExtURL:   "https://rm.plateau.local",
		},
	}

	for _, tc := range tests {
		t.Run(tc.env, func(t *testing.T) {
			clearResourceManagerEnvOverrides(t)
			t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
			t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

			bc, loaded, err := config.LoadBootstrap("../../configs/"+tc.env, Name, false)
			if err != nil {
				t.Fatalf("config.LoadBootstrap(%s) error = %v", tc.env, err)
			}
			t.Cleanup(func() { _ = loaded.Close() })

			if got := bc.GetServer().GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20030" {
				t.Fatalf("http listen addr = %q, want 0.0.0.0:20030", got)
			}
			if got := bc.GetServer().GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20031" {
				t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20031", got)
			}
			if got := bc.GetApp().GetName(); got != "resourcemanager.service" {
				t.Fatalf("app.name = %q, want resourcemanager.service", got)
			}
			if got := bc.GetApp().GetExternalUrl(); got != tc.wantExtURL {
				t.Fatalf("app.external_url = %q, want %q", got, tc.wantExtURL)
			}
			if got := bc.GetData().GetDatabase().GetDriver(); got != "postgresql" {
				t.Fatalf("database.driver = %q, want postgresql", got)
			}
			for _, tag := range bc.GetRegistry().GetConsul().GetTags() {
				if strings.Contains(tag, "${") {
					t.Fatalf("unexpanded placeholder in %s consul tag: %q", tc.env, tag)
				}
			}

			jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
			openFGACfg := new(openfgapb.OpenFGA)
			kafkaCfg := new(kafkapb.Kafka)
			auditCfg := new(auditpb.AuditEmitter)
			if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg); err != nil {
				t.Fatalf("bootstrap.Scan(%s) error = %v", tc.env, err)
			}

			if jwtAuthnCfg.GetIssuer() != tc.wantIssuer ||
				jwtAuthnCfg.GetAudience() != tc.wantAudience ||
				jwtAuthnCfg.GetJwks().GetUri() != tc.wantJWKS {
				t.Fatalf("unexpected jwt_authn_config (%s): %+v", tc.env, jwtAuthnCfg)
			}
			if openFGACfg.GetApiUrl() != tc.wantFGAURL ||
				openFGACfg.GetStoreName() != "plateau" ||
				openFGACfg.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" ||
				openFGACfg.GetModelId() != "01M2AZ23CANE94JEQ5K56CS0P3" {
				t.Fatalf("unexpected open_fga (%s): %+v", tc.env, openFGACfg)
			}
			if len(kafkaCfg.GetBrokers()) != 1 ||
				kafkaCfg.GetBrokers()[0] != tc.wantBroker ||
				kafkaCfg.GetClientId() != "resourcemanager.service" ||
				kafkaCfg.GetRequiredAcks() != -1 {
				t.Fatalf("unexpected kafka (%s): %+v", tc.env, kafkaCfg)
			}
			if !auditCfg.GetEnabled() ||
				auditCfg.GetBackend() != "kafka" ||
				auditCfg.GetTopic() != "plateau.audit.events" {
				t.Fatalf("unexpected audit_emitter (%s): %+v", tc.env, auditCfg)
			}
		})
	}
}

func TestDockerConfigAllowsStoreNameDiscoveryWithoutStoreID(t *testing.T) {
	clearResourceManagerEnvOverrides(t)
	t.Setenv("FGA_STORE_ID", "")
	t.Setenv("FGA_MODEL_ID", "")

	bc, loaded, err := config.LoadBootstrap("../../configs/docker", Name, false)
	if err != nil {
		t.Fatalf("config.LoadBootstrap(docker) error = %v", err)
	}
	t.Cleanup(func() { _ = loaded.Close() })

	openFGACfg := new(openfgapb.OpenFGA)
	if err := bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, openFGACfg); err != nil {
		t.Fatalf("bootstrap.Scan(docker) error = %v", err)
	}
	if openFGACfg.GetStoreId() != "" || openFGACfg.GetModelId() != "" || openFGACfg.GetStoreName() != "plateau" {
		t.Fatalf("expected empty store/model IDs with store_name=plateau, got %+v", openFGACfg)
	}
}
