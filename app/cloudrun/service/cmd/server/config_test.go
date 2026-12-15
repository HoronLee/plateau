package main

import (
	"os"
	"slices"
	"testing"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	kafkapb "github.com/Servora-Kit/servora/api/go/servora/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	k8sregv1 "github.com/Servora-Kit/servora/api/go/servora/registry/k8s/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
	"github.com/stretchr/testify/require"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"CLOUDRUN_DATABASE_DSN",
		"CLICKHOUSE_ADDR",
		"CLICKHOUSE_USER",
		"CLICKHOUSE_PASSWORD",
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
		"CLOUDRUN_MAX_CPU_MILLI",
		"CLOUDRUN_MAX_MEMORY",
		"CLOUDRUN_MAX_INSTANCE_COUNT_LIMIT",
		"CLOUDRUN_MAX_CONCURRENCY_LIMIT",
		"CLOUDRUN_MAX_TIMEOUT_SECONDS",
		"CLOUDRUN_LOG_RETENTION_DAYS",
	} {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}

	t.Run("defaults", func(t *testing.T) {
		t.Setenv("CLICKHOUSE_DB", "audit")
		t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
		t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

		loaded, err := svrconfig.Load("../../configs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close() })

		appCfg := new(bootstrapv1.App)
		obsCfg := new(obsv1.Observability)
		serverCfg := new(serverv1.Server)
		dbCfg := new(dbv1.Database)
		logCfg := new(clickhousepb.ClickHouse)
		k8sRegCfg := new(k8sregv1.Registry)
		cloudrunCfg := new(conf.Cloudrun)
		clusterCfg := new(k8spb.Cluster)
		jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
		openFGACfg := new(openfgapb.OpenFGA)
		kafkaCfg := new(kafkapb.Kafka)
		auditCfg := new(auditpb.AuditEmitter)
		require.NoError(t, svrconfig.Scan(loaded, appCfg, obsCfg, serverCfg, dbCfg, logCfg, cloudrunCfg, clusterCfg, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg))
		require.NoError(t, loaded.Value("registry.k8s").Scan(k8sRegCfg))
		clientMap, _ := loaded.Value("client").Map()

		require.Equal(t, "0.0.0.0:20050", serverCfg.GetHttp().GetListen().GetAddr())
		require.Equal(t, "/docs/cloudrun", serverCfg.GetHttp().GetApiDocs().GetBasePath())
		require.Equal(t, "0.0.0.0:20051", serverCfg.GetGrpc().GetListen().GetAddr())
		require.Equal(t, "cloudrun.service", appCfg.GetName())
		require.Equal(t, "https://api.plateau.localhost", appCfg.GetExternalUrl())
		require.Equal(t, "postgres://postgres:postgres@postgres:5432/cloudrun?sslmode=disable", dbCfg.GetDsn())
		require.Equal(t, "logging", logCfg.GetDatabase())
		require.Equal(t, []string{"clickhouse:9000"}, logCfg.GetAddrs())
		require.Empty(t, clientMap)
		require.Equal(t, "otel-collector:4317", obsCfg.GetOtlp().GetEndpoint())
		require.True(t, k8sRegCfg.GetEnable())

		require.Equal(t, int32(500), cloudrunCfg.GetDefaultCpuMilli())
		require.Equal(t, int32(100), cloudrunCfg.GetMinCpuMilli())
		require.Equal(t, int32(4000), cloudrunCfg.GetMaxCpuMilli())
		require.Equal(t, "512Mi", cloudrunCfg.GetDefaultMemory())
		require.Equal(t, "128Mi", cloudrunCfg.GetMinMemory())
		require.Equal(t, "8Gi", cloudrunCfg.GetMaxMemory())
		require.Equal(t, int32(0), cloudrunCfg.GetDefaultMinInstanceCount())
		require.Equal(t, int32(20), cloudrunCfg.GetMaxMinInstanceCount())
		require.Equal(t, int32(10), cloudrunCfg.GetDefaultMaxInstanceCount())
		require.Equal(t, int32(100), cloudrunCfg.GetMaxInstanceCountLimit())
		require.Equal(t, int32(80), cloudrunCfg.GetDefaultMaxConcurrency())
		require.Equal(t, int32(1000), cloudrunCfg.GetMaxConcurrencyLimit())
		require.Equal(t, int32(300), cloudrunCfg.GetDefaultTimeoutSeconds())
		require.Equal(t, int32(600), cloudrunCfg.GetMaxTimeoutSeconds())
		require.Equal(t, int32(7), cloudrunCfg.GetLogRetentionDays())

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
		require.Equal(t, kafkapb.RequiredAcks_REQUIRED_ACKS_ALL, kafkaCfg.GetRequiredAcks())

		require.True(t, auditCfg.GetEnabled())
		require.Equal(t, "kafka", auditCfg.GetBackend())
		require.Equal(t, "plateau.audit.events", auditCfg.GetTopic())
	})

	t.Run("store_name_discovery_without_store_id", func(t *testing.T) {
		loaded, err := svrconfig.Load("../../configs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close() })

		openFGACfg := new(openfgapb.OpenFGA)
		require.NoError(t, svrconfig.Scan(loaded, openFGACfg))
		require.Empty(t, openFGACfg.GetStoreId())
		require.Empty(t, openFGACfg.GetModelId())
		require.Equal(t, "plateau", openFGACfg.GetStoreName())
	})

	t.Run("cloudrun_env_overrides", func(t *testing.T) {
		t.Setenv("CLOUDRUN_MAX_CPU_MILLI", "8000")
		t.Setenv("CLOUDRUN_MAX_MEMORY", "16Gi")
		t.Setenv("CLOUDRUN_MAX_INSTANCE_COUNT_LIMIT", "250")
		t.Setenv("CLOUDRUN_MAX_CONCURRENCY_LIMIT", "2000")
		t.Setenv("CLOUDRUN_MAX_TIMEOUT_SECONDS", "900")
		t.Setenv("CLOUDRUN_LOG_RETENTION_DAYS", "3")

		loaded, err := svrconfig.Load("../../configs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close() })

		cloudrunCfg := new(conf.Cloudrun)
		require.NoError(t, svrconfig.Scan(loaded, cloudrunCfg))
		require.Equal(t, int32(500), cloudrunCfg.GetDefaultCpuMilli())
		require.Equal(t, int32(8000), cloudrunCfg.GetMaxCpuMilli())
		require.Equal(t, "16Gi", cloudrunCfg.GetMaxMemory())
		require.Equal(t, int32(250), cloudrunCfg.GetMaxInstanceCountLimit())
		require.Equal(t, int32(2000), cloudrunCfg.GetMaxConcurrencyLimit())
		require.Equal(t, int32(900), cloudrunCfg.GetMaxTimeoutSeconds())
		require.Equal(t, int32(3), cloudrunCfg.GetLogRetentionDays())
	})

	for _, value := range []string{"0", "-1"} {
		t.Run("invalid_log_retention_days_"+value, func(t *testing.T) {
			t.Setenv("CLOUDRUN_LOG_RETENTION_DAYS", value)
			loaded, err := svrconfig.Load("../../configs")
			require.NoError(t, err)
			t.Cleanup(func() { _ = loaded.Close() })
			require.ErrorContains(t, svrconfig.Scan(loaded, new(conf.Cloudrun)), "log_retention_days")
		})
	}
}
