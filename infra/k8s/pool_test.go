package k8s_test

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/infra/location"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestPoolHotReloadCapabilitiesAndFaultIsolation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// NewPoolOptional returns (nil, nil, nil) when cfg is nil.
	nilPool, nilCleanup, err := k8s.NewPoolOptional(ctx, nil, quietLogger())
	require.NoError(t, err)
	require.Nil(t, nilPool)
	require.Nil(t, nilCleanup)

	// Seed management fake client with:
	// 1. Valid remote cluster for asia-east1 (supports cloudrun + cloudsql)
	// 2. Valid Cluster API style "value" Secret for us-west1 (supports cloudrun only)
	// 3. Duplicate asia-east1 Secret ("cluster-z-dup") that loses lexically to "cluster-a-asia"
	// 4. Malformed Secret (invalid kubeconfig) that must be isolated without blocking startup
	secretAsia := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-a-asia",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "asia-east1",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
				k8s.LabelCapabilityPrefix + "cloudsql": "true",
			},
			Annotations: map[string]string{
				k8s.AnnotationDisplayName:    "Asia East (Taiwan)",
				k8s.AnnotationLocationLabels: `{"tier":"prod"}`,
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: testKubeconfigYAML("https://asia-a.example.internal:6443"),
		},
	}
	secretAsiaDup := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-z-dup",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "asia-east1",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: testKubeconfigYAML("https://asia-dup-ignored.example.internal:6443"),
		},
	}
	secretUS := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-b-us",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "us-west1",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataClusterAPIValue: testKubeconfigYAML("https://us-west1.example.internal:6443"),
		},
	}
	secretBroken := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-c-broken",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "eu-broken1",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: []byte("corrupted-kubeconfig"),
		},
	}

	mgmt := fake.NewClientset(secretAsia, secretAsiaDup, secretUS, secretBroken)

	pool, cleanup, err := k8s.NewPool(
		ctx,
		&k8spb.Cluster{},
		quietLogger(),
		k8s.WithManagementClient(mgmt),
		k8s.WithClientOptions(k8s.WithRESTConfig(&rest.Config{Host: "https://in-cluster.local:6443"})),
	)
	require.NoError(t, err)
	defer cleanup()

	// CloudRun sees: asia-east1, local (fallback), us-west1 (eu-broken1 isolated).
	runLocs := pool.ListLocations("cloudrun")
	require.Len(t, runLocs, 3)
	require.Equal(t, "asia-east1", runLocs[0].LocationID)
	require.Equal(t, "Asia East (Taiwan)", runLocs[0].DisplayName)
	require.Equal(t, map[string]string{"tier": "prod"}, runLocs[0].Labels)
	require.Equal(t, "local", runLocs[1].LocationID)
	require.Equal(t, "us-west1", runLocs[2].LocationID)

	// Duplicate tie-breaker chose cluster-a-asia over cluster-z-dup.
	asiaRC, err := pool.RESTConfigFor("asia-east1", "cloudrun")
	require.NoError(t, err)
	require.Equal(t, "https://asia-a.example.internal:6443", asiaRC.Host)

	// IsInCluster distinguishes local fallback / in-cluster Secrets from remote kubeconfigs.
	localInCluster, err := pool.IsInCluster("local", "cloudrun")
	require.NoError(t, err)
	require.True(t, localInCluster)

	asiaInCluster, err := pool.IsInCluster("asia-east1", "cloudrun")
	require.NoError(t, err)
	require.False(t, asiaInCluster)

	_, err = pool.IsInCluster("us-west1", "cloudsql")
	require.ErrorIs(t, err, k8s.ErrLocationNotFound)

	// CloudSQL sees only asia-east1 and local (fallback); us-west1 is rejected by capability whitelist.
	sqlLocs := pool.ListLocations("cloudsql")
	require.Len(t, sqlLocs, 2)
	require.Equal(t, "asia-east1", sqlLocs[0].LocationID)
	require.Equal(t, "local", sqlLocs[1].LocationID)

	_, err = pool.ClientFor("us-west1", "cloudsql")
	require.ErrorIs(t, err, k8s.ErrLocationNotFound)

	// End-to-end integration with infra/location.Handler.
	locHandler, err := location.NewHandler(pool, "cloudsql")
	require.NoError(t, err)
	resp, err := locHandler.ListLocations(ctx, &locationv1.ListLocationsRequest{Parent: "projects/p-demo"})
	require.NoError(t, err)
	require.Len(t, resp.GetLocations(), 2)

	// Hot-reload test 1: Explicit in-cluster Secret overrides "local" fallback restricting it to cloudrun only!
	localOverride := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-local-override",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "local",
				k8s.LabelInCluster:                     "true",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
			Annotations: map[string]string{
				k8s.AnnotationDisplayName: "Local Override",
			},
		},
	}
	_, err = mgmt.CoreV1().Secrets("plateau").Create(ctx, localOverride, metav1.CreateOptions{})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		_, ok := pool.GetLocation("local", "cloudsql")
		desc, runOK := pool.GetLocation("local", "cloudrun")
		return !ok && runOK && desc.DisplayName == "Local Override"
	}, 3*time.Second, 20*time.Millisecond)

	// Hot-reload test 2: Delete us-west1 Secret -> disappears dynamically.
	require.NoError(t, mgmt.CoreV1().Secrets("plateau").Delete(ctx, "cluster-b-us", metav1.DeleteOptions{}))
	require.Eventually(t, func() bool {
		_, ok := pool.GetLocation("us-west1", "cloudrun")
		return !ok
	}, 3*time.Second, 20*time.Millisecond)
}

func TestPoolLocalFallbackDisabled(t *testing.T) {
	t.Parallel()

	disabled := false
	mgmt := fake.NewClientset()
	pool, cleanup, err := k8s.NewPool(
		context.Background(),
		&k8spb.Cluster{LocalFallback: &disabled},
		quietLogger(),
		k8s.WithManagementClient(mgmt),
	)
	require.NoError(t, err)
	defer cleanup()

	require.Empty(t, pool.ListLocations("cloudrun"))
	_, err = pool.ClientFor("local", "cloudrun")
	require.ErrorIs(t, err, k8s.ErrLocationNotFound)
}

func TestClientCacheRotationAndCapabilityIsolation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	disabled := false
	secretAsia := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-asia",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                    k8s.SecretTypeCluster,
				k8s.LabelLocation:                      "asia-east1",
				k8s.LabelCapabilityPrefix + "cloudrun": "true",
			},
			Annotations: map[string]string{
				k8s.AnnotationDisplayName: "Asia East v1",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: testKubeconfigYAML("https://asia-v1.example.internal:6443"),
		},
	}

	mgmt := fake.NewClientset(secretAsia)
	pool, cleanup, err := k8s.NewPool(
		ctx,
		&k8spb.Cluster{LocalFallback: &disabled},
		quietLogger(),
		k8s.WithManagementClient(mgmt),
	)
	require.NoError(t, err)
	defer cleanup()

	type fakeCRDClient struct {
		host string
		seq  int32
	}
	var builds atomic.Int32
	cache, err := k8s.NewClientCache(pool, "cloudrun", func(rc *rest.Config) (*fakeCRDClient, error) {
		n := builds.Add(1)
		rc.UserAgent = "mutated-by-factory"
		return &fakeCRDClient{host: rc.Host, seq: n}, nil
	})
	require.NoError(t, err)

	// Initial call builds once; subsequent calls hit cache without re-running factory.
	first, err := cache.ClientFor("asia-east1")
	require.NoError(t, err)
	require.Equal(t, "https://asia-v1.example.internal:6443", first.host)
	require.Equal(t, int32(1), first.seq)

	second, err := cache.ClientFor("asia-east1")
	require.NoError(t, err)
	require.Same(t, first, second)
	require.Equal(t, int32(1), builds.Load())

	// Non-credential metadata update (display name change, identical kubeconfig) preserves cached instance.
	metaOnly := secretAsia.DeepCopy()
	metaOnly.Annotations[k8s.AnnotationDisplayName] = "Asia East Renamed"
	_, err = mgmt.CoreV1().Secrets("plateau").Update(ctx, metaOnly, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		desc, ok := pool.GetLocation("asia-east1", "cloudrun")
		return ok && desc.DisplayName == "Asia East Renamed"
	}, 3*time.Second, 20*time.Millisecond)

	afterMeta, err := cache.ClientFor("asia-east1")
	require.NoError(t, err)
	require.Same(t, first, afterMeta)
	require.Equal(t, int32(1), builds.Load())

	// Credential rotation (new kubeconfig) invalidates cache and constructs a fresh typed client.
	rotated := metaOnly.DeepCopy()
	rotated.Data[k8s.SecretDataKubeconfig] = testKubeconfigYAML("https://asia-v2.example.internal:6443")
	_, err = mgmt.CoreV1().Secrets("plateau").Update(ctx, rotated, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		c, cErr := cache.ClientFor("asia-east1")
		return cErr == nil && c.host == "https://asia-v2.example.internal:6443"
	}, 3*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(2), builds.Load())

	// Revoking product capability label blocks access immediately.
	revoked := rotated.DeepCopy()
	delete(revoked.Labels, k8s.LabelCapabilityPrefix+"cloudrun")
	_, err = mgmt.CoreV1().Secrets("plateau").Update(ctx, revoked, metav1.UpdateOptions{})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		_, cErr := cache.ClientFor("asia-east1")
		return cErr != nil
	}, 3*time.Second, 20*time.Millisecond)
	_, err = cache.ClientFor("asia-east1")
	require.ErrorIs(t, err, k8s.ErrLocationNotFound)
}

func TestPoolClusterUID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	mgmt := fake.NewClientset(&corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "kube-system",
			UID:  "cluster-uid-local-001",
		},
	})

	pool, cleanup, err := k8s.NewPool(
		ctx,
		&k8spb.Cluster{},
		quietLogger(),
		k8s.WithManagementClient(mgmt),
		k8s.WithClientOptions(k8s.WithRESTConfig(&rest.Config{Host: "https://in-cluster.local:6443"})),
	)
	require.NoError(t, err)
	defer cleanup()

	uid, err := pool.ClusterUID(ctx, k8s.DefaultLocalLocationID, "cloudrun")
	require.NoError(t, err)
	require.Equal(t, "cluster-uid-local-001", uid)

	_, err = pool.ClusterUID(ctx, "missing-region", "cloudrun")
	require.ErrorIs(t, err, k8s.ErrLocationNotFound)
}
