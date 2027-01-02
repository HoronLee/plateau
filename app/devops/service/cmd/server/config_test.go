package main

import (
	"os"
	"slices"
	"testing"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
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
		"APP_VERSION",
		"APP_ENV",
		"CLOUD_API_PUBLIC_ORIGIN",
		"CLOUD_API_AUDIENCE",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"K8S_KUBECONFIG",
		"K8S_CLUSTER_SECRET_NAMESPACE",
		"K8S_LOCAL_FALLBACK",
		"FORGEJO_PUBLIC_ORIGIN",
		"FORGEJO_INTERNAL_ORIGIN",
		"REGISTRY_PUBLIC_ORIGIN",
		"REGISTRY_URL",
		"PAC_WEBHOOK_URL",
		"PAC_PUBLIC_WEBHOOK_URL",
		"ARGOCD_PUBLIC_ORIGIN",
		"ARGOCD_INTERNAL_ORIGIN",
		"IDENTITY_INTERNAL_ORIGIN",
		"IDENTITY_DEVOPS_CLIENT_SECRET",
		"TEKTON_RESULTS_URL",
		"TEKTON_RESULTS_TLS_SECRET_NAMESPACE",
		"TEKTON_RESULTS_TLS_SECRET_NAME",
		"TEKTON_RESULTS_CA_PATH",
		"ZOT_TOKEN_SERVICE",
		"ZOT_TOKEN_SIGNING_KEY_PATH",
		"ZOT_TOKEN_CERT_PATH",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_JWKS_URI",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
		"NATS_URL",
		"NATS_TOKEN",
		"AUDIT_NATS_SUBJECT",
	} {
		t.Setenv(key, "")
		require.NoError(t, os.Unsetenv(key))
	}

	t.Run("defaults", func(t *testing.T) {
		t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
		t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

		loaded, err := svrconfig.Load("../../configs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = loaded.Close() })

		appCfg := new(bootstrapv1.App)
		obsCfg := new(obsv1.Observability)
		serverCfg := new(serverv1.Server)
		k8sRegCfg := new(k8sregv1.Registry)
		devopsCfg := new(conf.Devops)
		clusterCfg := new(k8spb.Cluster)
		jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
		oidcClientCfg := new(oidcpb.OIDCClient)
		openFGACfg := new(openfgapb.OpenFGA)
		natsCfg := new(natspb.NATS)
		auditCfg := new(auditpb.AuditEmitter)
		require.NoError(t, svrconfig.Scan(loaded, appCfg, obsCfg, serverCfg, devopsCfg, clusterCfg, jwtAuthnCfg, oidcClientCfg, openFGACfg, natsCfg, auditCfg))
		require.NoError(t, loaded.Value("registry.k8s").Scan(k8sRegCfg))

		require.Equal(t, "0.0.0.0:20060", serverCfg.GetHttp().GetListen().GetAddr())
		require.Equal(t, "/docs/devops", serverCfg.GetHttp().GetApiDocs().GetBasePath())
		require.Equal(t, "0.0.0.0:20061", serverCfg.GetGrpc().GetListen().GetAddr())
		require.Equal(t, "devops.service", appCfg.GetName())
		require.Equal(t, "https://api.plateau.localhost", appCfg.GetExternalUrl())
		require.Equal(t, "otel-collector:4317", obsCfg.GetOtlp().GetEndpoint())
		require.True(t, k8sRegCfg.GetEnable())

		require.Equal(t, "https://git.plateau.localhost", devopsCfg.GetForgejoPublicUrl())
		require.Equal(t, "http://forgejo-http.plateau.svc.cluster.local:3000", devopsCfg.GetForgejoInternalUrl())
		require.Equal(t, "https://registry.plateau.localhost", devopsCfg.GetRegistryPublicUrl())
		require.Equal(t, "http://zot.plateau.svc.cluster.local:5000", devopsCfg.GetRegistryUrl())
		require.Equal(t, "http://pipelines-as-code-controller.pipelines-as-code.svc.cluster.local:8080", devopsCfg.GetPacWebhookUrl())
		require.Empty(t, devopsCfg.GetPacPublicWebhookUrl())
		require.Equal(t, "https://argocd.plateau.localhost", devopsCfg.GetArgocdPublicUrl())
		require.Equal(t, "http://argocd-server.argocd.svc.cluster.local", devopsCfg.GetArgocdInternalUrl())
		require.Equal(t, "devops", oidcClientCfg.GetClientId())
		require.Equal(t, "https://id.plateau.localhost", oidcClientCfg.GetIssuer())
		require.Equal(t, "http://identity-service:20000", oidcClientCfg.GetInternalUrl())
		require.Equal(t, "http://identity-service:20000", devopsCfg.GetIdentityInternalUrl())
		require.Equal(t, "https://tekton-results-api-service.tekton-pipelines.svc.cluster.local:8080", devopsCfg.GetTektonResultsUrl())
		require.Equal(t, "tekton-pipelines", devopsCfg.GetTektonResultsTlsSecretNamespace())
		require.Equal(t, "tekton-results-tls", devopsCfg.GetTektonResultsTlsSecretName())
		require.Empty(t, devopsCfg.GetTektonResultsCaPath())
		require.Equal(t, "zot", devopsCfg.GetZotToken().GetService())
		require.Equal(t, "./configs/secrets/zot-token.key", devopsCfg.GetZotToken().GetSigningKeyPath())
		require.Equal(t, "./configs/secrets/zot-token.crt", devopsCfg.GetZotToken().GetCertPath())
		require.Equal(t, int32(300), devopsCfg.GetZotToken().GetTtlSeconds())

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

		require.True(t, slices.Equal(natsCfg.GetUrls(), []string{"nats://nats:4222"}))
		require.Equal(t, "devops.service", natsCfg.GetName())

		require.True(t, auditCfg.GetEnabled())
		require.Equal(t, "plateau.audit.events", auditCfg.GetSubject())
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
}
