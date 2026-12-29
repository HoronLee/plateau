package k8s_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"syscall"
	"testing"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
)

func TestWorkloadNSName(t *testing.T) {
	t.Parallel()

	const uuidProjectID = "019ae38f-1234-7abc-89de-0123456789ab"
	ns1, err := k8s.WorkloadNSName(uuidProjectID)
	require.NoError(t, err)
	require.Len(t, ns1, 20)
	require.True(t, strings.HasPrefix(ns1, "pcp-"))
	require.Empty(t, validation.IsDNS1123Label(ns1))

	// Deterministic across calls, distinct across projects.
	ns1Again, err := k8s.WorkloadNSName(uuidProjectID)
	require.NoError(t, err)
	require.Equal(t, ns1, ns1Again)

	ns2, err := k8s.WorkloadNSName("019ae38f-1234-7abc-89de-0123456789ac")
	require.NoError(t, err)
	require.NotEqual(t, ns1, ns2)

	for _, bad := range []string{"", "  ", " leading", "trailing ", "a/b", "-"} {
		_, err := k8s.WorkloadNSName(bad)
		require.Error(t, err)
	}
}

func TestScopedWorkloadNSName(t *testing.T) {
	t.Parallel()

	const uuidProjectID = "019ae38f-1234-7abc-89de-0123456789ab"
	baseNS, err := k8s.WorkloadNSName(uuidProjectID)
	require.NoError(t, err)

	devNS, err := k8s.ScopedWorkloadNSName(uuidProjectID, "devops", "dev")
	require.NoError(t, err)
	require.Len(t, devNS, 20)
	require.True(t, strings.HasPrefix(devNS, "pcp-"))
	require.Empty(t, validation.IsDNS1123Label(devNS))
	require.NotEqual(t, baseNS, devNS)

	prodNS, err := k8s.ScopedWorkloadNSName(uuidProjectID, "devops", "prod")
	require.NoError(t, err)
	require.NotEqual(t, devNS, prodNS)

	otherProductNS, err := k8s.ScopedWorkloadNSName(uuidProjectID, "workspace", "dev")
	require.NoError(t, err)
	require.NotEqual(t, devNS, otherProductNS)

	for _, bad := range [][3]string{
		{"", "devops", "dev"},
		{uuidProjectID, "", "dev"},
		{uuidProjectID, "DevOps", "dev"},
		{uuidProjectID, "devops", ""},
		{uuidProjectID, "devops", "-bad"},
		{uuidProjectID, "devops", "bad/scope"},
	} {
		_, err := k8s.ScopedWorkloadNSName(bad[0], bad[1], bad[2])
		require.Error(t, err)
	}
}

func TestEnsureWorkloadNSLifecycleAndAntiHijack(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const projectID = "019ae38f-1234-7abc-89de-0123456789ab"

	// Test 1: Local cluster (using fake.NewClientset as management + local client):
	// create -> idempotent no-op -> repair drifted label -> keep unrelated custom label.
	mgmt := fake.NewClientset()
	pool, cleanup, err := k8s.NewPool(ctx, &k8spb.Cluster{}, quietLogger(), k8s.WithManagementClient(mgmt))
	require.NoError(t, err)
	defer cleanup()

	nsName, err := pool.EnsureWorkloadNS(ctx, "local", "cloudrun", projectID)
	require.NoError(t, err)
	require.Len(t, nsName, 20)

	created, err := mgmt.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "true", created.Labels[k8s.LabelWorkloadNamespace])
	require.Equal(t, k8s.ManagedByPlateau, created.Labels[k8s.LabelManagedBy])
	require.Equal(t, projectID, created.Labels[k8s.MetadataKeyProjectID])
	require.Equal(t, projectID, created.Annotations[k8s.MetadataKeyProjectID])

	// Simulate external drift removing workload-namespace label while adding a custom quota label.
	drifted := created.DeepCopy()
	delete(drifted.Labels, k8s.LabelWorkloadNamespace)
	drifted.Labels["custom.example.com/quota"] = "gold"
	_, err = mgmt.CoreV1().Namespaces().Update(ctx, drifted, metav1.UpdateOptions{})
	require.NoError(t, err)

	repairedName, err := pool.EnsureWorkloadNS(ctx, "local", "cloudrun", projectID)
	require.NoError(t, err)
	require.Equal(t, nsName, repairedName)

	repaired, err := mgmt.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "true", repaired.Labels[k8s.LabelWorkloadNamespace])
	require.Equal(t, "gold", repaired.Labels["custom.example.com/quota"])

	// Test 2: Anti-hijack protection — pre-existing Namespace with same name owned by a different project
	// (or missing plateau.dev/project-id annotation) MUST fail with ErrNamespaceConflict!
	otherProject := "foreign-project"
	conflictNSName, err := k8s.WorkloadNSName(otherProject)
	require.NoError(t, err)
	_, err = mgmt.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: conflictNSName,
			Annotations: map[string]string{
				k8s.MetadataKeyProjectID: "someone-else",
			},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	_, err = pool.EnsureWorkloadNS(ctx, "local", "cloudrun", otherProject)
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)

	// Project ID longer than 63 chars (valid AIP segment, invalid K8s label value):
	// Annotation still records exact project_id while label omits invalid value cleanly.
	longProjectID := strings.Repeat("p", 70)
	longNSName, err := pool.EnsureWorkloadNS(ctx, "local", "cloudrun", longProjectID)
	require.NoError(t, err)
	longNS, err := mgmt.CoreV1().Namespaces().Get(ctx, longNSName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, longProjectID, longNS.Annotations[k8s.MetadataKeyProjectID])
	require.NotContains(t, longNS.Labels, k8s.MetadataKeyProjectID)

	// Test 3: Remote cluster via real HTTP kube-apiserver stub + Cluster Secret kubeconfig.
	t.Run("RemoteHTTPTransport", func(t *testing.T) {
		remoteAPIServer := newNamespaceAPIServerStub(t)
		probeConn, dialErr := net.Dial("tcp", remoteAPIServer.Listener.Addr().String())
		if dialErr != nil && strings.Contains(dialErr.Error(), syscall.EPERM.Error()) {
			t.Skip("loopback TCP connect blocked by sandbox")
		}
		if probeConn != nil {
			_ = probeConn.Close()
		}

		remoteSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "cluster-remote",
				Namespace: "plateau",
				Labels: map[string]string{
					k8s.LabelSecretType:                    k8s.SecretTypeCluster,
					k8s.LabelLocation:                      "asia-east1",
					k8s.LabelCapabilityPrefix + "cloudrun": "true",
				},
			},
			Data: map[string][]byte{
				k8s.SecretDataKubeconfig: testKubeconfigYAML(remoteAPIServer.URL),
			},
		}
		mgmtRemote := fake.NewClientset(remoteSecret)
		remotePool, remoteCleanup, err := k8s.NewPool(ctx, &k8spb.Cluster{}, quietLogger(), k8s.WithManagementClient(mgmtRemote))
		require.NoError(t, err)
		defer remoteCleanup()

		remoteNS, err := remotePool.EnsureWorkloadNS(ctx, "asia-east1", "cloudrun", projectID)
		require.NoError(t, err)
		require.Len(t, remoteNS, 20)

		remoteNS2, err := remotePool.EnsureWorkloadNS(ctx, "asia-east1", "cloudrun", projectID)
		require.NoError(t, err)
		require.Equal(t, remoteNS, remoteNS2)
	})
}

func TestScopedWorkloadNSLifecycleAndSafeDelete(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const projectID = "019ae38f-1234-7abc-89de-0123456789ab"

	mgmt := fake.NewClientset()
	pool, cleanup, err := k8s.NewPool(ctx, &k8spb.Cluster{}, quietLogger(), k8s.WithManagementClient(mgmt))
	require.NoError(t, err)
	defer cleanup()

	nsName, err := pool.EnsureScopedWorkloadNS(ctx, "local", "devops", projectID, "prod")
	require.NoError(t, err)
	require.Len(t, nsName, 20)

	created, err := mgmt.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, "true", created.Labels[k8s.LabelWorkloadNamespace])
	require.Equal(t, k8s.ManagedByPlateau, created.Labels[k8s.LabelManagedBy])
	require.Equal(t, projectID, created.Labels[k8s.MetadataKeyProjectID])
	require.Equal(t, "devops", created.Labels[k8s.MetadataKeyProduct])
	require.Equal(t, "prod", created.Labels[k8s.MetadataKeyScope])
	require.Equal(t, projectID, created.Annotations[k8s.MetadataKeyProjectID])
	require.Equal(t, "devops", created.Annotations[k8s.MetadataKeyProduct])
	require.Equal(t, "prod", created.Annotations[k8s.MetadataKeyScope])

	// Deleting a matching managed scoped namespace succeeds and is idempotent.
	require.NoError(t, pool.DeleteScopedWorkloadNS(ctx, "local", "devops", projectID, "prod"))
	_, err = mgmt.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))
	require.NoError(t, pool.DeleteScopedWorkloadNS(ctx, "local", "devops", projectID, "prod"))

	// Ownership mismatch blocks both EnsureScopedWorkloadNS and DeleteScopedWorkloadNS.
	devNSName, err := k8s.ScopedWorkloadNSName(projectID, "devops", "dev")
	require.NoError(t, err)
	_, err = mgmt.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: devNSName,
			Labels: map[string]string{
				k8s.LabelManagedBy: k8s.ManagedByPlateau,
			},
			Annotations: map[string]string{
				k8s.MetadataKeyProjectID: projectID,
				k8s.MetadataKeyProduct:   "devops",
				k8s.MetadataKeyScope:     "other-env",
			},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	_, err = pool.EnsureScopedWorkloadNS(ctx, "local", "devops", projectID, "dev")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)
	err = pool.DeleteScopedWorkloadNS(ctx, "local", "devops", projectID, "dev")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)

	// Unmanaged namespace (missing managed-by=plateau label) refuses deletion.
	stagingNSName, err := k8s.ScopedWorkloadNSName(projectID, "devops", "staging")
	require.NoError(t, err)
	_, err = mgmt.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: stagingNSName,
			Annotations: map[string]string{
				k8s.MetadataKeyProjectID: projectID,
				k8s.MetadataKeyProduct:   "devops",
				k8s.MetadataKeyScope:     "staging",
			},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)

	err = pool.DeleteScopedWorkloadNS(ctx, "local", "devops", projectID, "staging")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)
}

func newNamespaceAPIServerStub(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	store := make(map[string]*corev1.Namespace)

	decoder := scheme.Codecs.UniversalDeserializer()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces":
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var ns corev1.Namespace
			if _, _, err := decoder.Decode(raw, nil, &ns); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if _, exists := store[ns.Name]; exists {
				status := apierrors.NewAlreadyExists(schema.GroupResource{Resource: "namespaces"}, ns.Name).Status()
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(status)
				return
			}
			ns.APIVersion = "v1"
			ns.Kind = "Namespace"
			store[ns.Name] = ns.DeepCopy()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(&ns)

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/"):
			name := strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/")
			ns, exists := store[name]
			if !exists {
				status := apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, name).Status()
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(status)
				return
			}
			_ = json.NewEncoder(w).Encode(ns)

		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/"):
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			var ns corev1.Namespace
			if _, _, err := decoder.Decode(raw, nil, &ns); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			ns.APIVersion = "v1"
			ns.Kind = "Namespace"
			store[ns.Name] = ns.DeepCopy()
			_ = json.NewEncoder(w).Encode(&ns)

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}
