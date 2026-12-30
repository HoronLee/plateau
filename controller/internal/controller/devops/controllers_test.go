package devops_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	devopscontroller "github.com/HoronLee/plateau/controller/internal/controller/devops"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
)

type fakeRegistryProvisioner struct {
	calls atomic.Int32
}

func (f *fakeRegistryProvisioner) EnsureRegistryDockerConfig(_ context.Context, projectID, registryHost string) ([]byte, error) {
	n := f.calls.Add(1)
	return devopscontroller.BuildDockerConfigJSON(registryHost, "sa_"+projectID, "secret-"+string(rune('0'+n)))
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testRemoteKubeconfigYAML(serverURL, token string) []byte {
	return []byte(`apiVersion: v1
kind: Config
clusters:
- name: remote
  cluster:
    server: ` + serverURL + `
    insecure-skip-tls-verify: true
contexts:
- name: remote
  context:
    cluster: remote
    user: admin
current-context: remote
users:
- name: admin
  user:
    token: ` + token + `
`)
}

func testExecKubeconfigYAML(serverURL string) []byte {
	return []byte(`apiVersion: v1
kind: Config
clusters:
- name: remote
  cluster:
    server: ` + serverURL + `
    insecure-skip-tls-verify: true
contexts:
- name: remote
  context:
    cluster: remote
    user: admin
current-context: remote
users:
- name: admin
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      command: gke-gcloud-auth-plugin
`)
}

func newTestPool(t *testing.T, objects ...runtime.Object) (*k8s.Pool, *k8sfake.Clientset) {
	t.Helper()
	mgmt := k8sfake.NewClientset(objects...)
	if _, err := mgmt.CoreV1().Namespaces().Get(t.Context(), "kube-system", metav1.GetOptions{}); apierrors.IsNotFound(err) {
		_, err = mgmt.CoreV1().Namespaces().Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: "cluster-1"}}, metav1.CreateOptions{})
		require.NoError(t, err)
	}
	var serial atomic.Int32
	mgmt.PrependReactor("create", "namespaces", func(a ktesting.Action) (bool, runtime.Object, error) {
		space := a.(ktesting.CreateAction).GetObject().(*corev1.Namespace)
		space.UID = types.UID(fmt.Sprintf("namespace-%d", serial.Add(1)))
		space.ResourceVersion = "1"
		return false, nil, nil
	})
	pool, cleanup, err := k8s.NewPool(
		t.Context(),
		&k8spb.Cluster{
			Namespace:     proto.String("plateau"),
			LocalFallback: proto.Bool(true),
		},
		quietLogger(),
		k8s.WithManagementClient(mgmt),
		k8s.WithClientOptions(k8s.WithRESTConfig(&rest.Config{Host: "https://in-cluster.local:6443"})),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	return pool, mgmt
}

func newTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(s))
	require.NoError(t, devopsv1alpha1.AddToScheme(s))
	for _, gvk := range []schema.GroupVersionKind{
		{Group: "pipelinesascode.tekton.dev", Version: "v1alpha1", Kind: "Repository"},
		{Group: "pipelinesascode.tekton.dev", Version: "v1alpha1", Kind: "RepositoryList"},
		{Group: "argoproj.io", Version: "v1alpha1", Kind: "AppProject"},
		{Group: "argoproj.io", Version: "v1alpha1", Kind: "AppProjectList"},
		{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"},
		{Group: "argoproj.io", Version: "v1alpha1", Kind: "ApplicationList"},
	} {
		if gvk.Kind[len(gvk.Kind)-4:] == "List" {
			s.AddKnownTypeWithName(gvk, &unstructured.UnstructuredList{})
		} else {
			s.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		}
	}
	return s
}

func newProjectNamespace(name, projectID string) *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			UID:         types.UID("management-" + projectID),
			Labels:      map[string]string{k8s.LabelManagedBy: k8s.ManagedByPlateau, k8s.MetadataKeyProduct: "devops", k8s.MetadataKeyProjectID: projectID},
			Annotations: map[string]string{k8s.MetadataKeyProjectID: projectID},
		},
	}
}

func withGeneratedUIDs() interceptor.Funcs {
	var serial atomic.Int32
	return interceptor.Funcs{Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
		obj.SetUID(types.UID(fmt.Sprintf("created-%d", serial.Add(1))))
		return c.Create(ctx, obj, opts...)
	}}
}

func reconcileTwice(t *testing.T, r interface {
	Reconcile(context.Context, ctrl.Request) (ctrl.Result, error)
}, key types.NamespacedName,
) {
	t.Helper()
	for range 2 {
		_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
		require.NoError(t, err)
	}
}

func TestRepoConnLifecycleAndReferenceProtection(t *testing.T) {
	scheme := newTestScheme(t)
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	projectNS, err := ns.DevOps.Name(projectID)
	require.NoError(t, err)
	ciNS, err := ns.DevOpsCI.Name(projectID)
	require.NoError(t, err)
	pool, mgmt := newTestPool(t)

	gitSecret := &corev1.Secret{
		Type: corev1.SecretTypeOpaque,
		ObjectMeta: metav1.ObjectMeta{
			Name:      "devops-repo-monorepo",
			Namespace: projectNS,
			UID:       "origin-1",
			Annotations: map[string]string{
				k8s.AnnotationOwnerUID:               "connection-1",
				devopsv1alpha1.AnnotationRepoURL:     "https://git.plateau.localhost/demo/monorepo",
				devopsv1alpha1.AnnotationProvider:    "forgejo",
				devopsv1alpha1.AnnotationProviderURL: "https://git.plateau.localhost",
			},
			Labels: map[string]string{
				k8s.LabelManagedBy:           k8s.ManagedByPlateau,
				devopsv1alpha1.LabelConnName: "monorepo",
			},
		},
		Data: map[string][]byte{
			devopsv1alpha1.SecretKeyUsername:      []byte("gitadmin"),
			devopsv1alpha1.SecretKeyToken:         []byte("pat-token-1"),
			devopsv1alpha1.SecretKeyWebhookSecret: []byte("wh-secret-1"),
		},
	}
	conn := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{Name: "monorepo", UID: "connection-1", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.RepoConnSpec{
			DisplayName: "Monorepo",
			RepoURL:     "https://git.plateau.localhost/demo/monorepo",
			Provider:    "forgejo",
			ProviderURL: "https://git.plateau.localhost",
			SecretRef:   &corev1.LocalObjectReference{Name: gitSecret.Name},
		},
	}
	appAPI := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: projectNS, Generation: 1},
		Spec:       devopsv1alpha1.ApplicationSpec{Source: &devopsv1alpha1.SourceSpec{ConnRef: "monorepo", ContextDir: "apps/api"}},
	}
	appWorker := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.ApplicationSpec{
			Source: &devopsv1alpha1.SourceSpec{ConnRef: "monorepo", ContextDir: "apps/worker"},
			Delivery: &devopsv1alpha1.DeliverySpec{
				Targets: []devopsv1alpha1.DeliveryTarget{{Env: "dev", ConnRef: "monorepo", Path: "deploy/worker"}},
			},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithInterceptorFuncs(withGeneratedUIDs()).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Application{}, &devopsv1alpha1.Env{}).
		WithObjects(newProjectNamespace(projectNS, projectID), gitSecret, conn, appAPI, appWorker).
		Build()

	rcRec := &devopscontroller.RepoConnReconciler{
		Client:          cl,
		Scheme:          scheme,
		Pool:            pool,
		Registry:        devopscontroller.NewProjectRegistry("registry.plateau.localhost", &fakeRegistryProvisioner{}),
		ArgoCDNamespace: devopscontroller.DefaultArgoCDNamespace,
	}
	connKey := types.NamespacedName{Namespace: projectNS, Name: "monorepo"}
	reconcileTwice(t, rcRec, connKey)

	var updatedConn devopsv1alpha1.RepoConn
	require.NoError(t, cl.Get(t.Context(), connKey, &updatedConn))
	require.True(t, meta.IsStatusConditionTrue(updatedConn.Status.Conditions, "Ready"))
	require.True(t, updatedConn.Status.HasToken)
	require.True(t, updatedConn.Status.HasWebhookSecret)
	require.Equal(t, "monorepo", updatedConn.Status.PaCRepoName)
	require.Equal(t, []string{"api", "worker"}, updatedConn.Status.ReferencedBy)

	pacObj := &unstructured.Unstructured{}
	pacObj.SetGroupVersionKind(schema.GroupVersionKind{Group: "pipelinesascode.tekton.dev", Version: "v1alpha1", Kind: "Repository"})
	pacKey := client.ObjectKey{Namespace: ciNS, Name: conn.Name}
	require.NoError(t, cl.Get(t.Context(), pacKey, pacObj))
	require.Equal(t, string(conn.UID), pacObj.GetAnnotations()[k8s.AnnotationOwnerUID])
	_, err = mgmt.CoreV1().Secrets(ciNS).Get(t.Context(), devopscontroller.RegistrySecretName, metav1.GetOptions{})
	require.NoError(t, err)
	params, found, paramErr := unstructured.NestedSlice(pacObj.Object, "spec", "params")
	require.NoError(t, paramErr)
	require.True(t, found)
	require.Equal(t, []any{map[string]any{"name": "plateau_project_id", "value": projectID}}, params)

	var argoSec corev1.Secret
	argoSecKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoRepoSecretName(projectNS, "monorepo"),
	}
	require.NoError(t, cl.Get(t.Context(), argoSecKey, &argoSec))
	require.Equal(t, "pat-token-1", string(argoSec.Data["password"]))

	require.NoError(t, cl.Delete(t.Context(), &updatedConn))
	_, err = rcRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: connKey})
	require.NoError(t, err)
	require.NoError(t, cl.Get(t.Context(), connKey, &updatedConn))
	require.Equal(t, "DeletingBlockedInUse", meta.FindStatusCondition(updatedConn.Status.Conditions, "Ready").Reason)

	require.NoError(t, cl.Delete(t.Context(), appAPI))
	require.NoError(t, cl.Delete(t.Context(), appWorker))
	reconcileTwice(t, rcRec, connKey)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), connKey, &updatedConn)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), pacKey, pacObj)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), argoSecKey, &argoSec)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), types.NamespacedName{Namespace: projectNS, Name: gitSecret.Name}, &corev1.Secret{})))
}

func TestClusterSecretProjectionLifecycle(t *testing.T) {
	scheme := newTestScheme(t)
	remoteSec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: "cluster-shanghai", UID: "source-cluster-1", Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                  k8s.SecretTypeCluster,
				k8s.LabelLocation:                    "cn-shanghai",
				k8s.LabelCapabilityPrefix + "devops": "true",
			},
		},
		Data: map[string][]byte{k8s.SecretDataKubeconfig: testRemoteKubeconfigYAML("https://10.20.0.10:6443/", "remote-token-1")},
	}
	inClusterSec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: "cluster-local", UID: "source-cluster-2", Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                  k8s.SecretTypeCluster,
				k8s.LabelLocation:                    "local",
				k8s.LabelInCluster:                   "true",
				k8s.LabelCapabilityPrefix + "devops": "true",
			},
		},
	}

	cl := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(withGeneratedUIDs()).WithObjects(remoteSec, inClusterSec).Build()
	rec := &devopscontroller.ClusterSecretReconciler{Client: cl, Scheme: scheme, PlatformNamespace: "plateau", ArgoCDNamespace: devopscontroller.DefaultArgoCDNamespace}

	shanghaiKey := types.NamespacedName{Namespace: "plateau", Name: "cluster-shanghai"}
	_, err := rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: shanghaiKey})
	require.NoError(t, err)

	var projected corev1.Secret
	projKey := types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: "cluster-cn-shanghai"}
	require.NoError(t, cl.Get(t.Context(), projKey, &projected))
	require.Equal(t, "https://10.20.0.10:6443", string(projected.Data["server"]))
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(projected.Data["config"], &cfg))
	require.Equal(t, "remote-token-1", cfg["bearerToken"])

	_, err = rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "plateau", Name: "cluster-local"}})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: "cluster-local"}, &corev1.Secret{})))

	// Deleting the source Secret cleans up the projected Argo cluster Secret.
	require.NoError(t, cl.Delete(t.Context(), remoteSec))
	_, err = rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: shanghaiKey})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), projKey, &corev1.Secret{})))

	// Conflicting recreated source Secret refuses to overwrite foreign projection.
	recreated := remoteSec.DeepCopy()
	recreated.ResourceVersion = ""
	recreated.UID = "recreated-uid"
	foreignProj := projected.DeepCopy()
	foreignProj.ResourceVersion = ""
	require.NoError(t, cl.Create(t.Context(), recreated))
	require.NoError(t, cl.Create(t.Context(), foreignProj))
	_, err = rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: shanghaiKey})
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)
}

func TestEnvAndAppReconcileIsolationRBACAndRefProtection(t *testing.T) {
	scheme := newTestScheme(t)
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	projectNS, err := ns.DevOps.Name(projectID)
	require.NoError(t, err)

	execSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name: "cluster-exec", Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                  k8s.SecretTypeCluster,
				k8s.LabelLocation:                    "exec-remote",
				k8s.LabelCapabilityPrefix + "devops": "true",
			},
		},
		Data: map[string][]byte{k8s.SecretDataKubeconfig: testExecKubeconfigYAML("https://10.99.0.10:6443")},
	}
	pool, mgmt := newTestPool(t, execSecret)

	deployConn := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{Name: "deploy-repo", UID: "deploy-conn", Namespace: projectNS, Generation: 1},
		Spec:       devopsv1alpha1.RepoConnSpec{RepoURL: "https://git.plateau.localhost/demo/deploy-manifests", Provider: "forgejo"},
	}
	envDev := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "dev", Namespace: projectNS, Generation: 1, UID: "env-dev"},
		Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Development", Location: "local"},
	}
	envProd := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "prod", Namespace: projectNS, Generation: 1, UID: "env-prod"},
		Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Production", Location: "local"},
	}
	envBadLoc := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "broken", Namespace: projectNS, Generation: 1, UID: "env-broken"},
		Spec:       devopsv1alpha1.EnvSpec{Location: "non-existent"},
	}
	envExecAuth := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "exec-env", Namespace: projectNS, Generation: 1, UID: "env-exec"},
		Spec:       devopsv1alpha1.EnvSpec{Location: "exec-remote"},
	}
	appKeep := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app-keep", Namespace: projectNS, Generation: 1, UID: "app-a"},
		Spec: devopsv1alpha1.ApplicationSpec{
			Delivery: &devopsv1alpha1.DeliverySpec{Targets: []devopsv1alpha1.DeliveryTarget{{Env: "dev", ConnRef: "deploy-repo", Path: "apps/keep/dev"}}},
		},
	}
	appCascade := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app-cascade", Namespace: projectNS, Generation: 1, UID: "app-b"},
		Spec: devopsv1alpha1.ApplicationSpec{
			Delivery: &devopsv1alpha1.DeliverySpec{Targets: []devopsv1alpha1.DeliveryTarget{{Env: "prod", ConnRef: "deploy-repo", Path: "apps/cascade/prod"}}},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithInterceptorFuncs(withGeneratedUIDs()).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Env{}, &devopsv1alpha1.Application{}).
		WithObjects(newProjectNamespace(projectNS, projectID), deployConn, envDev, envProd, envBadLoc, envExecAuth, appKeep, appCascade).
		Build()

	prov := &fakeRegistryProvisioner{}
	registry := devopscontroller.NewProjectRegistry("https://registry.plateau.localhost", prov)
	rcRec := &devopscontroller.RepoConnReconciler{Client: cl, Scheme: scheme, Pool: pool, Registry: registry}
	envRec := &devopscontroller.EnvReconciler{Client: cl, Scheme: scheme, Pool: pool, PlatformNamespace: "plateau", Registry: registry}
	appRec := &devopscontroller.AppReconciler{Client: cl, Scheme: scheme, Pool: pool, Registry: registry}

	reconcileTwice(t, rcRec, types.NamespacedName{Namespace: projectNS, Name: "deploy-repo"})

	devEnvKey := types.NamespacedName{Namespace: projectNS, Name: "dev"}
	prodEnvKey := types.NamespacedName{Namespace: projectNS, Name: "prod"}
	badEnvKey := types.NamespacedName{Namespace: projectNS, Name: "broken"}
	execEnvKey := types.NamespacedName{Namespace: projectNS, Name: "exec-env"}

	reconcileTwice(t, envRec, devEnvKey)
	reconcileTwice(t, envRec, prodEnvKey)
	reconcileTwice(t, envRec, badEnvKey)
	reconcileTwice(t, envRec, execEnvKey)

	_, err = ns.DevOpsCI.Get(t.Context(), mgmt, projectID, "")
	require.True(t, apierrors.IsNotFound(err))
	expectedDevNS, err := ns.DevOpsCD.Name(projectID, "dev")
	require.NoError(t, err)
	expectedProdNS, err := ns.DevOpsCD.Name(projectID, "prod")
	require.NoError(t, err)

	var gotDevEnv, gotProdEnv, gotBadEnv, gotExecEnv devopsv1alpha1.Env
	require.NoError(t, cl.Get(t.Context(), devEnvKey, &gotDevEnv))
	require.True(t, meta.IsStatusConditionTrue(gotDevEnv.Status.Conditions, "Ready"))
	require.Equal(t, expectedDevNS, gotDevEnv.Status.TargetNamespace)
	require.Equal(t, []string{"app-keep"}, gotDevEnv.Status.ReferencedBy)

	require.NoError(t, cl.Get(t.Context(), prodEnvKey, &gotProdEnv))
	require.True(t, meta.IsStatusConditionTrue(gotProdEnv.Status.Conditions, "Ready"))
	require.Equal(t, expectedProdNS, gotProdEnv.Status.TargetNamespace)

	devRegSec, err := mgmt.CoreV1().Secrets(expectedDevNS).Get(t.Context(), devopscontroller.RegistrySecretName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, string(envDev.UID), devRegSec.Annotations[k8s.AnnotationOwnerUID])
	require.Equal(t, int32(1), prov.calls.Load())

	require.NoError(t, cl.Get(t.Context(), badEnvKey, &gotBadEnv))
	require.Equal(t, "LocationNotFound", meta.FindStatusCondition(gotBadEnv.Status.Conditions, "ClusterReady").Reason)
	require.NoError(t, cl.Get(t.Context(), execEnvKey, &gotExecEnv))
	require.Equal(t, "UnsupportedClusterAuth", meta.FindStatusCondition(gotExecEnv.Status.Conditions, "ClusterReady").Reason)

	keepKey := types.NamespacedName{Namespace: projectNS, Name: "app-keep"}
	cascadeKey := types.NamespacedName{Namespace: projectNS, Name: "app-cascade"}
	reconcileTwice(t, appRec, keepKey)
	reconcileTwice(t, appRec, cascadeKey)

	appProj := &unstructured.Unstructured{}
	appProj.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "AppProject"})
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: projectNS}, appProj))
	dests, found, err := unstructured.NestedSlice(appProj.Object, "spec", "destinations")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, dests, 2)

	keepArgoKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoApplicationName(projectID, "app-keep", "dev"),
	}
	keepArgo := &unstructured.Unstructured{}
	keepArgo.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"})
	require.NoError(t, cl.Get(t.Context(), keepArgoKey, keepArgo))

	require.NoError(t, cl.Delete(t.Context(), &gotDevEnv))
	_, err = envRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: devEnvKey})
	require.NoError(t, err)
	require.NoError(t, cl.Get(t.Context(), devEnvKey, &gotDevEnv))
	require.Equal(t, "DeletingBlockedInUse", meta.FindStatusCondition(gotDevEnv.Status.Conditions, "Ready").Reason)

	var curKeep devopsv1alpha1.Application
	require.NoError(t, cl.Get(t.Context(), keepKey, &curKeep))
	require.NoError(t, cl.Delete(t.Context(), &curKeep))
	reconcileTwice(t, appRec, keepKey)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), keepKey, &curKeep)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), keepArgoKey, keepArgo)))

	reconcileTwice(t, envRec, devEnvKey)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), devEnvKey, &gotDevEnv)))
	_, err = mgmt.CoreV1().Namespaces().Get(t.Context(), expectedDevNS, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))

	var curCascade devopsv1alpha1.Application
	require.NoError(t, cl.Get(t.Context(), cascadeKey, &curCascade))
	curCascade.Annotations = map[string]string{devopsv1alpha1.AnnotationDeletePolicy: devopsv1alpha1.DeletePolicyCascade}
	require.NoError(t, cl.Update(t.Context(), &curCascade))
	require.NoError(t, cl.Delete(t.Context(), &curCascade))
	_, err = appRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: cascadeKey})
	require.NoError(t, err)

	cascadeArgoKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoApplicationName(projectID, "app-cascade", "prod"),
	}
	cascadeArgo := &unstructured.Unstructured{}
	cascadeArgo.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"})
	require.NoError(t, cl.Get(t.Context(), cascadeArgoKey, cascadeArgo))
	require.False(t, cascadeArgo.GetDeletionTimestamp().IsZero())
	require.True(t, slices.Contains(cascadeArgo.GetFinalizers(), devopscontroller.ArgoCDResourceFinalizer))
}
