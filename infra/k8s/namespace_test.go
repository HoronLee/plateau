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
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	ktesting "k8s.io/client-go/testing"
)

var (
	testControlRule  = k8s.ProjectNsRule{Product: "devops", Prefix: "pdo"}
	testWorkloadRule = k8s.ProjectNsRule{Product: "cloudrun", Prefix: "pcr"}
	testScopedRule   = k8s.ScopedNsRule{Product: "devops", Prefix: "pdod"}
)

func TestNamespaceRulesRejectInvalidNames(t *testing.T) {
	t.Parallel()
	for _, project := range []string{"", "  ", " leading", "trailing ", "a/b", "-"} {
		_, err := testControlRule.Name(project)
		require.Error(t, err)
		_, err = testScopedRule.Name(project, "prod")
		require.Error(t, err)
	}
	_, err := testScopedRule.Name("example", strings.Repeat("a", k8s.MaxNamespaceScopeLength))
	require.NoError(t, err)
	for _, scope := range []string{"", "-bad", "prod/other", "UPPER", strings.Repeat("a", k8s.MaxNamespaceScopeLength+1)} {
		_, err := testScopedRule.Name("example", scope)
		require.Error(t, err)
	}
	for _, r := range []k8s.ProjectNsRule{{Product: "devops"}, {Prefix: "a"}, {Product: "UPPER", Prefix: "a"}, {Product: "app", Prefix: "-"}} {
		_, err := r.Name("project")
		require.Error(t, err)
	}
}

func TestEnsureWorkloadNSLifecycleAndAntiHijack(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const projectID = "019ae38f-1234-7abc-89de-0123456789ab"

	mgmt := fake.NewClientset()
	_, err := testWorkloadRule.Get(ctx, mgmt, projectID, "local")
	require.True(t, apierrors.IsNotFound(err))
	created, err := testWorkloadRule.Ensure(ctx, mgmt, projectID, "local")
	require.NoError(t, err)
	_, err = testWorkloadRule.Get(ctx, mgmt, projectID, "remote")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)
	require.Equal(t, "local", created.Annotations[k8s.LabelLocation])
	require.Equal(t, "true", created.Labels[k8s.LabelWorkloadNamespace])
	require.Equal(t, k8s.ManagedByPlateau, created.Labels[k8s.LabelManagedBy])
	require.Equal(t, projectID, created.Labels[k8s.MetadataKeyProjectID])
	require.Equal(t, projectID, created.Annotations[k8s.MetadataKeyProjectID])

	otherProject := "foreign-project"
	conflictNSName, err := testWorkloadRule.Name(otherProject)
	require.NoError(t, err)
	_, err = mgmt.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:        conflictNSName,
			Annotations: map[string]string{k8s.MetadataKeyProjectID: "someone-else"},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	_, err = testWorkloadRule.Ensure(ctx, mgmt, otherProject, "local")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)

	longProjectID := strings.Repeat("p", 70)
	longNS, err := testWorkloadRule.Ensure(ctx, mgmt, longProjectID, "local")
	require.NoError(t, err)
	require.Equal(t, longProjectID, longNS.Annotations[k8s.MetadataKeyProjectID])
	require.NotContains(t, longNS.Labels, k8s.MetadataKeyProjectID)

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
			Data: map[string][]byte{k8s.SecretDataKubeconfig: testKubeconfigYAML(remoteAPIServer.URL)},
		}
		mgmtRemote := fake.NewClientset(remoteSecret)
		remotePool, remoteCleanup, err := k8s.NewPool(ctx, &k8spb.Cluster{}, quietLogger(), k8s.WithManagementClient(mgmtRemote))
		require.NoError(t, err)
		defer remoteCleanup()

		remote, err := remotePool.ClientFor("asia-east1", testWorkloadRule.Product)
		require.NoError(t, err)
		remoteNS, err := testWorkloadRule.Ensure(ctx, remote, projectID, "asia-east1")
		require.NoError(t, err)
		require.Equal(t, "asia-east1", remoteNS.Annotations[k8s.LabelLocation])
		remoteNS2, err := testWorkloadRule.Ensure(ctx, remote, projectID, "asia-east1")
		require.NoError(t, err)
		require.Equal(t, remoteNS, remoteNS2)
	})
}

func TestScopedWorkloadNSLifecycleAndSafeDelete(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const projectID = "019ae38f-1234-7abc-89de-0123456789ab"

	mgmt := fake.NewClientset()
	created, err := testScopedRule.Ensure(ctx, mgmt, projectID, "prod", "local", "env-a")
	require.NoError(t, err)
	require.Empty(t, validation.IsDNS1123Label(created.Name))
	require.Equal(t, "true", created.Labels[k8s.LabelWorkloadNamespace])
	require.Equal(t, "devops", created.Labels[k8s.MetadataKeyProduct])
	require.Equal(t, "prod", created.Labels[k8s.MetadataKeyScope])
	require.Equal(t, "env-a", created.Annotations[k8s.AnnotationOwnerUID])
	created.UID = "ns-a"
	mgmt = fake.NewClientset(created)
	_, err = testScopedRule.Ensure(ctx, mgmt, projectID, "prod", "local", "env-b")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)

	mgmt.PrependReactor("delete", "namespaces", func(a ktesting.Action) (bool, runtime.Object, error) {
		pre := a.(ktesting.DeleteAction).GetDeleteOptions().Preconditions
		require.NotNil(t, pre)
		require.Equal(t, created.UID, *pre.UID)
		require.Nil(t, pre.ResourceVersion)
		return false, nil, nil
	})
	gone, err := testScopedRule.Delete(ctx, mgmt, projectID, "prod", "local", "env-a")
	require.NoError(t, err)
	require.False(t, gone)
	gone, err = testScopedRule.Delete(ctx, mgmt, projectID, "prod", "local", "env-a")
	require.NoError(t, err)
	require.True(t, gone)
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

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}
