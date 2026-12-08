package k8s_test

import (
	"os"
	"path/filepath"
	"testing"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/rest"
)

func testKubeconfigYAML(serverURL string) []byte {
	return []byte(`apiVersion: v1
kind: Config
clusters:
- name: test-cluster
  cluster:
    server: ` + serverURL + `
contexts:
- name: test-ctx
  context:
    cluster: test-cluster
    user: test-user
current-context: test-ctx
users:
- name: test-user
  user:
    token: test-token
`)
}

func TestClientNewAndNewOptional(t *testing.T) {
	t.Parallel()

	// NewOptional returns (nil, nil) when unconfigured.
	optClient, err := k8s.NewOptional(nil)
	require.NoError(t, err)
	require.Nil(t, optClient)

	// New fails when cfg is nil.
	_, err = k8s.New(nil)
	require.Error(t, err)

	// Explicit kubeconfig file works without mutating input proto.
	tmpFile := filepath.Join(t.TempDir(), "kubeconfig")
	require.NoError(t, os.WriteFile(tmpFile, testKubeconfigYAML("https://127.0.0.1:6443"), 0o600))

	inputCfg := &k8spb.Cluster{Kubeconfig: tmpFile}
	rc, err := k8s.NewRESTConfig(inputCfg, k8s.WithQPS(80, 160), k8s.WithUserAgent("plateau-test/1.0"))
	require.NoError(t, err)
	require.Equal(t, "https://127.0.0.1:6443", rc.Host)
	require.Equal(t, float32(80), rc.QPS)
	require.Equal(t, 160, rc.Burst)
	require.Equal(t, "plateau-test/1.0", rc.UserAgent)
	// Input proto was cloned before Apply(), so optional defaults were not written back.
	require.Nil(t, inputCfg.Namespace)
	require.Nil(t, inputCfg.LocalFallback)

	client, err := k8s.NewOptional(inputCfg)
	require.NoError(t, err)
	require.NotNil(t, client)

	// Invalid kubeconfig file fails cleanly.
	_, err = k8s.NewOptional(&k8spb.Cluster{Kubeconfig: filepath.Join(t.TempDir(), "missing")})
	require.Error(t, err)

	// Empty explicit namespace is rejected.
	emptyNS := "   "
	_, err = k8s.New(&k8spb.Cluster{
		Kubeconfig: tmpFile,
		Namespace:  &emptyNS,
	}, k8s.WithRESTConfig(&rest.Config{Host: "https://127.0.0.1:6443"}))
	require.Error(t, err)

	// RESTConfigFromKubeconfig parses raw bytes and rejects empty/malformed payloads.
	parsedRC, err := k8s.RESTConfigFromKubeconfig(testKubeconfigYAML("https://10.0.0.10:6443"))
	require.NoError(t, err)
	require.Equal(t, "https://10.0.0.10:6443", parsedRC.Host)
	require.Equal(t, k8s.DefaultQPS, parsedRC.QPS)
	require.Equal(t, k8s.DefaultBurst, parsedRC.Burst)

	_, err = k8s.RESTConfigFromKubeconfig(nil)
	require.Error(t, err)
	_, err = k8s.RESTConfigFromKubeconfig([]byte("not: valid: kubeconfig: ["))
	require.Error(t, err)
}
