package main

import (
	"os"
	"slices"
	"testing"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/Servora-Kit/servora/core/bootstrap/config"
	"github.com/stretchr/testify/require"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"CLOUDRUN_DATABASE_SOURCE",
		"APP_VERSION",
		"APP_ENV",
		"CLOUD_API_PUBLIC_ORIGIN",
		"CLOUD_API_AUDIENCE",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"K8S_KUBECONFIG",
		"K8S_CLUSTER_SECRET_NAMESPACE",
		"K8S_LOCAL_FALLBACK",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_JWKS_URI",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
		"KAFKA_BROKER_ADDR",
		"AUDIT_KAFKA_TOPIC",
	} {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}

	t.Run("defaults", func(t *testing.T) {
		t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
		t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

		bc, loaded, err := config.LoadBootstrap("../../configs", Name, false)
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close() })

		require.Equal(t, "0.0.0.0:20050", bc.GetServer().GetHttp().GetListen().GetAddr())
		require.Equal(t, "/docs/cloudrun", bc.GetServer().GetHttp().GetApiDocs().GetBasePath())
		require.Equal(t, "0.0.0.0:20051", bc.GetServer().GetGrpc().GetListen().GetAddr())
		require.Equal(t, "cloudrun.service", bc.GetApp().GetName())
		require.Equal(t, "https://api.plateau.localhost", bc.GetApp().GetExternalUrl())
		require.Equal(t, "postgresql", bc.GetData().GetDatabase().GetDriver())
		require.Equal(t, "postgres://postgres:postgres@postgres:5432/cloudrun?sslmode=disable", bc.GetData().GetDatabase().GetSource())
		require.Empty(t, bc.GetData().GetClient().GetServices())
		require.Equal(t, "otel-collector:4317", bc.GetObs().GetOtlp().GetEndpoint())
		require.True(t, bc.GetRegistry().GetKubernetes().GetEnable())
		require.Nil(t, bc.GetRegistry().GetConsul())

		clusterCfg := new(k8spb.Cluster)
		jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
		openFGACfg := new(openfgapb.OpenFGA)
		kafkaCfg := new(kafkapb.Kafka)
		auditCfg := new(auditpb.AuditEmitter)
		require.NoError(t, bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, clusterCfg, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg))

		require.Empty(t, clusterCfg.GetKubeconfig())
		require.Equal(t, "plateau", clusterCfg.GetNamespace())
		require.True(t, clusterCfg.GetLocalFallback())

		require.Equal(t, "https://id.plateau.localhost", jwtAuthnCfg.GetIssuer())
		require.Equal(t, "https://api.plateau.localhost", jwtAuthnCfg.GetAudience())
		require.Equal(t, "http://identity-service:20000/keys", jwtAuthnCfg.GetJwks().GetUri())

		require.Equal(t, "http://openfga:8080", openFGACfg.GetApiUrl())
		require.Equal(t, "plateau", openFGACfg.GetStoreName())
		require.Equal(t, "01M2AY5F5K50N3M0Z9B911E84B", openFGACfg.GetStoreId())
		require.Equal(t, "01M2AZ23CANE94JEQ5K56CS0P3", openFGACfg.GetModelId())

		require.True(t, slices.Equal(kafkaCfg.GetBrokers(), []string{"kafka:9092"}))
		require.Equal(t, "cloudrun.service", kafkaCfg.GetClientId())
		require.Equal(t, int32(-1), kafkaCfg.GetRequiredAcks())

		require.True(t, auditCfg.GetEnabled())
		require.Equal(t, "kafka", auditCfg.GetBackend())
		require.Equal(t, "plateau.audit.events", auditCfg.GetTopic())
	})

	t.Run("store_name_discovery_without_store_id", func(t *testing.T) {
		bc, loaded, err := config.LoadBootstrap("../../configs", Name, false)
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close() })

		openFGACfg := new(openfgapb.OpenFGA)
		require.NoError(t, bootstrap.Scan(&bootstrap.Runtime{Bootstrap: bc, Config: loaded}, openFGACfg))
		require.Empty(t, openFGACfg.GetStoreId())
		require.Empty(t, openFGACfg.GetModelId())
		require.Equal(t, "plateau", openFGACfg.GetStoreName())
	})
}
