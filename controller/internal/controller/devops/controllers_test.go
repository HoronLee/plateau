package devops_test

import (
	"context"
	"encoding/json"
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
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	devopscontroller "github.com/HoronLee/plateau/controller/internal/controller/devops"
	"github.com/HoronLee/plateau/infra/k8s"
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

func newProjectNamespace(ns, projectID string) *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: ns,
			Annotations: map[string]string{
				devopscontroller.AnnotationProjectID: projectID,
			},
		},
	}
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
	const projectNS = "pcp-r6xx2dbd5vzbwpgt"
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"

	gitSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "devops-repo-monorepo",
			Namespace: projectNS,
			Labels: map[string]string{
				devopscontroller.LabelManagedBy: "plateau",
				devopscontroller.LabelConnName:  "monorepo",
			},
		},
		Data: map[string][]byte{
			devopscontroller.SecretKeyUsername:      []byte("gitadmin"),
			devopscontroller.SecretKeyToken:         []byte("pat-token-1"),
			devopscontroller.SecretKeyWebhookSecret: []byte("wh-secret-1"),
		},
	}
	conn := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "monorepo",
			Namespace:  projectNS,
			Generation: 1,
		},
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
		Spec: devopsv1alpha1.ApplicationSpec{
			Source: &devopsv1alpha1.SourceSpec{ConnRef: "monorepo", ContextDir: "apps/api"},
		},
	}
	appWorker := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "worker", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.ApplicationSpec{
			Source: &devopsv1alpha1.SourceSpec{ConnRef: "monorepo", ContextDir: "apps/worker"},
			Delivery: &devopsv1alpha1.DeliverySpec{
				Targets: []devopsv1alpha1.DeliveryTarget{
					{Env: "dev", ConnRef: "monorepo", Path: "deploy/worker"},
				},
			},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Application{}, &devopsv1alpha1.Env{}).
		WithObjects(newProjectNamespace(projectNS, projectID), gitSecret, conn, appAPI, appWorker).
		Build()

	rcRec := &devopscontroller.RepoConnReconciler{
		Client:          cl,
		Scheme:          scheme,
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

	// Verify PaC Repository and Argo CD repo Secret were created idempotently.
	pacObj := &unstructured.Unstructured{}
	pacObj.SetGroupVersionKind(schema.GroupVersionKind{Group: "pipelinesascode.tekton.dev", Version: "v1alpha1", Kind: "Repository"})
	require.NoError(t, cl.Get(t.Context(), connKey, pacObj))
	urlVal, _, _ := unstructured.NestedString(pacObj.Object, "spec", "url")
	require.Equal(t, "https://git.plateau.localhost/demo/monorepo", urlVal)
	params, found, paramErr := unstructured.NestedSlice(pacObj.Object, "spec", "params")
	require.NoError(t, paramErr)
	require.True(t, found)
	require.Equal(t, []any{
		map[string]any{
			"name":  "plateau_project_id",
			"value": projectID,
		},
	}, params)

	var argoSec corev1.Secret
	argoSecKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoRepoSecretName(projectNS, "monorepo"),
	}
	require.NoError(t, cl.Get(t.Context(), argoSecKey, &argoSec))
	require.Equal(t, "repository", argoSec.Labels[devopscontroller.ArgoCDSecretTypeLabel])
	require.Equal(t, "pat-token-1", string(argoSec.Data["password"]))

	// Attempt to delete while referenced: finalizer blocks deletion and sets DeletingBlockedInUse.
	require.NoError(t, cl.Delete(t.Context(), &updatedConn))
	_, err := rcRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: connKey})
	require.NoError(t, err)
	require.NoError(t, cl.Get(t.Context(), connKey, &updatedConn))
	require.False(t, updatedConn.DeletionTimestamp.IsZero())
	readyCond := meta.FindStatusCondition(updatedConn.Status.Conditions, "Ready")
	require.NotNil(t, readyCond)
	require.Equal(t, metav1.ConditionFalse, readyCond.Status)
	require.Equal(t, "DeletingBlockedInUse", readyCond.Reason)
	require.NoError(t, cl.Get(t.Context(), argoSecKey, &argoSec))

	// Remove both referencing Applications; next reconcile cleans derived resources and removes finalizer.
	require.NoError(t, cl.Delete(t.Context(), appAPI))
	require.NoError(t, cl.Delete(t.Context(), appWorker))
	_, err = rcRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: connKey})
	require.NoError(t, err)

	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), connKey, &updatedConn)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), connKey, pacObj)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), argoSecKey, &argoSec)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), types.NamespacedName{Namespace: projectNS, Name: gitSecret.Name}, &corev1.Secret{})))
}

func TestClusterSecretProjectionLifecycle(t *testing.T) {
	scheme := newTestScheme(t)

	remoteSec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-shanghai",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                  k8s.SecretTypeCluster,
				k8s.LabelLocation:                    "cn-shanghai",
				k8s.LabelCapabilityPrefix + "devops": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: testRemoteKubeconfigYAML("https://10.20.0.10:6443/", "remote-token-1"),
		},
	}
	inClusterSec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-local",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                  k8s.SecretTypeCluster,
				k8s.LabelLocation:                    "local",
				k8s.LabelInCluster:                   "true",
				k8s.LabelCapabilityPrefix + "devops": "true",
			},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(remoteSec, inClusterSec).
		Build()

	rec := &devopscontroller.ClusterSecretReconciler{
		Client:            cl,
		Scheme:            scheme,
		PlatformNamespace: "plateau",
		ArgoCDNamespace:   devopscontroller.DefaultArgoCDNamespace,
	}

	// Remote DevOps cluster projects 1:1 to argocd/Secret/cluster-cn-shanghai.
	_, err := rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "plateau", Name: "cluster-shanghai"}})
	require.NoError(t, err)

	var projected corev1.Secret
	projKey := types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: "cluster-cn-shanghai"}
	require.NoError(t, cl.Get(t.Context(), projKey, &projected))
	require.Equal(t, "cluster", projected.Labels[devopscontroller.ArgoCDSecretTypeLabel])
	require.Equal(t, "cn-shanghai", string(projected.Data["name"]))
	require.Equal(t, "https://10.20.0.10:6443", string(projected.Data["server"]))
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(projected.Data["config"], &cfg))
	require.Equal(t, "remote-token-1", cfg["bearerToken"])

	// In-cluster secret must NOT create an Argo cluster Secret.
	_, err = rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "plateau", Name: "cluster-local"}})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      "cluster-local",
	}, &corev1.Secret{})))

	// Revoking capability.plateau.dev/devops removes the projected Argo cluster Secret.
	var cur corev1.Secret
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: "plateau", Name: "cluster-shanghai"}, &cur))
	delete(cur.Labels, k8s.LabelCapabilityPrefix+"devops")
	require.NoError(t, cl.Update(t.Context(), &cur))
	_, err = rec.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "plateau", Name: "cluster-shanghai"}})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), projKey, &corev1.Secret{})))
}

func TestEnvAndAppReconcileIsolationRBACAndRefProtection(t *testing.T) {
	scheme := newTestScheme(t)
	const projectNS = "pcp-r6xx2dbd5vzbwpgt"
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"

	execSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cluster-exec",
			Namespace: "plateau",
			Labels: map[string]string{
				k8s.LabelSecretType:                  k8s.SecretTypeCluster,
				k8s.LabelLocation:                    "exec-remote",
				k8s.LabelCapabilityPrefix + "devops": "true",
			},
		},
		Data: map[string][]byte{
			k8s.SecretDataKubeconfig: testExecKubeconfigYAML("https://10.99.0.10:6443"),
		},
	}
	pool, mgmt := newTestPool(t, execSecret)

	deployConn := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "deploy-repo",
			Namespace:  projectNS,
			Generation: 1,
		},
		Spec: devopsv1alpha1.RepoConnSpec{
			RepoURL:  "https://git.plateau.localhost/demo/deploy-manifests",
			Provider: "forgejo",
		},
	}
	envDev := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "dev", Namespace: projectNS, Generation: 1},
		Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Development", Location: "local"},
	}
	envProd := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "prod", Namespace: projectNS, Generation: 1},
		Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Production", Location: "local"},
	}
	envBadLoc := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "broken", Namespace: projectNS, Generation: 1},
		Spec:       devopsv1alpha1.EnvSpec{Location: "non-existent"},
	}
	envExecAuth := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Name: "exec-env", Namespace: projectNS, Generation: 1},
		Spec:       devopsv1alpha1.EnvSpec{Location: "exec-remote"},
	}
	appKeep := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app-keep", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.ApplicationSpec{
			Delivery: &devopsv1alpha1.DeliverySpec{
				Targets: []devopsv1alpha1.DeliveryTarget{
					{Env: "dev", ConnRef: "deploy-repo", Path: "apps/keep/dev"},
				},
			},
		},
	}
	appCascade := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app-cascade", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.ApplicationSpec{
			Delivery: &devopsv1alpha1.DeliverySpec{
				Targets: []devopsv1alpha1.DeliveryTarget{
					{Env: "prod", ConnRef: "deploy-repo", Path: "apps/cascade/prod"},
				},
			},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Env{}, &devopsv1alpha1.Application{}).
		WithObjects(
			newProjectNamespace(projectNS, projectID),
			deployConn,
			envDev,
			envProd,
			envBadLoc,
			envExecAuth,
			appKeep,
			appCascade,
		).
		Build()

	rcRec := &devopscontroller.RepoConnReconciler{
		Client:          cl,
		Scheme:          scheme,
		ArgoCDNamespace: devopscontroller.DefaultArgoCDNamespace,
	}
	reconcileTwice(t, rcRec, types.NamespacedName{Namespace: projectNS, Name: "deploy-repo"})

	prov := &fakeRegistryProvisioner{}
	envRec := &devopscontroller.EnvReconciler{
		Client:              cl,
		Scheme:              scheme,
		Pool:                pool,
		PlatformNamespace:   "plateau",
		ArgoCDNamespace:     devopscontroller.DefaultArgoCDNamespace,
		RegistryHost:        "https://registry.plateau.localhost",
		RegistryProvisioner: prov,
	}
	appRec := &devopscontroller.AppReconciler{
		Client:              cl,
		Scheme:              scheme,
		Pool:                pool,
		ArgoCDNamespace:     devopscontroller.DefaultArgoCDNamespace,
		RegistryHost:        "https://registry.plateau.localhost",
		RegistryProvisioner: prov,
	}

	devEnvKey := types.NamespacedName{Namespace: projectNS, Name: "dev"}
	prodEnvKey := types.NamespacedName{Namespace: projectNS, Name: "prod"}
	badEnvKey := types.NamespacedName{Namespace: projectNS, Name: "broken"}
	execEnvKey := types.NamespacedName{Namespace: projectNS, Name: "exec-env"}

	reconcileTwice(t, envRec, devEnvKey)
	reconcileTwice(t, envRec, prodEnvKey)
	reconcileTwice(t, envRec, badEnvKey)
	reconcileTwice(t, envRec, execEnvKey)

	// Distinct 20-char scoped workload Namespaces created on target cluster with registry Secret.
	expectedDevNS, err := k8s.ScopedWorkloadNSName(projectID, "devops", "dev")
	require.NoError(t, err)
	expectedProdNS, err := k8s.ScopedWorkloadNSName(projectID, "devops", "prod")
	require.NoError(t, err)
	require.NotEqual(t, expectedDevNS, expectedProdNS)
	require.NotEqual(t, projectNS, expectedDevNS)

	var gotDevEnv, gotProdEnv, gotBadEnv, gotExecEnv devopsv1alpha1.Env
	require.NoError(t, cl.Get(t.Context(), devEnvKey, &gotDevEnv))
	require.True(t, meta.IsStatusConditionTrue(gotDevEnv.Status.Conditions, "Ready"))
	require.Equal(t, expectedDevNS, gotDevEnv.Status.TargetNamespace)
	require.Equal(t, []string{"app-keep"}, gotDevEnv.Status.ReferencedBy)

	require.NoError(t, cl.Get(t.Context(), prodEnvKey, &gotProdEnv))
	require.True(t, meta.IsStatusConditionTrue(gotProdEnv.Status.Conditions, "Ready"))
	require.Equal(t, expectedProdNS, gotProdEnv.Status.TargetNamespace)
	require.Equal(t, []string{"app-cascade"}, gotProdEnv.Status.ReferencedBy)

	// Target namespaces and registry Secrets exist in the pool's target cluster.
	_, err = mgmt.CoreV1().Namespaces().Get(t.Context(), expectedDevNS, metav1.GetOptions{})
	require.NoError(t, err)
	devRegSec, err := mgmt.CoreV1().Secrets(expectedDevNS).Get(t.Context(), devopscontroller.RegistrySecretName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, corev1.SecretTypeDockerConfigJson, devRegSec.Type)

	// Missing or non-portable cluster locations MUST fail explicitly and never fall back to local.
	require.NoError(t, cl.Get(t.Context(), badEnvKey, &gotBadEnv))
	require.False(t, meta.IsStatusConditionTrue(gotBadEnv.Status.Conditions, "Ready"))
	badClusterCond := meta.FindStatusCondition(gotBadEnv.Status.Conditions, "ClusterReady")
	require.NotNil(t, badClusterCond)
	require.Equal(t, "LocationNotFound", badClusterCond.Reason)
	require.Empty(t, gotBadEnv.Status.TargetNamespace)

	require.NoError(t, cl.Get(t.Context(), execEnvKey, &gotExecEnv))
	require.False(t, meta.IsStatusConditionTrue(gotExecEnv.Status.Conditions, "Ready"))
	execClusterCond := meta.FindStatusCondition(gotExecEnv.Status.Conditions, "ClusterReady")
	require.NotNil(t, execClusterCond)
	require.Equal(t, "UnsupportedClusterAuth", execClusterCond.Reason)

	// Reconcile both Applications.
	keepKey := types.NamespacedName{Namespace: projectNS, Name: "app-keep"}
	cascadeKey := types.NamespacedName{Namespace: projectNS, Name: "app-cascade"}
	reconcileTwice(t, appRec, keepKey)
	reconcileTwice(t, appRec, cascadeKey)

	// Verify AppProject has both scoped destinations and viewer/editor fine-grained roles.
	appProj := &unstructured.Unstructured{}
	appProj.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "AppProject"})
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: projectNS}, appProj))
	repos, _, _ := unstructured.NestedStringSlice(appProj.Object, "spec", "sourceRepos")
	require.Contains(t, repos, "https://git.plateau.localhost/demo/deploy-manifests")
	require.Contains(t, repos, "https://git.plateau.localhost/demo/deploy-manifests.git")

	dests, found, err := unstructured.NestedSlice(appProj.Object, "spec", "destinations")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, dests, 2)
	require.Contains(t, dests, map[string]any{"server": devopscontroller.DefaultInClusterServer, "namespace": expectedDevNS})
	require.Contains(t, dests, map[string]any{"server": devopscontroller.DefaultInClusterServer, "namespace": expectedProdNS})

	roles, found, err := unstructured.NestedSlice(appProj.Object, "spec", "roles")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, roles, 2)
	viewerRole := roles[0].(map[string]any)
	require.Equal(t, "viewer", viewerRole["name"])
	require.Equal(t, []any{"project:" + projectID + ":can_view_devops"}, viewerRole["groups"])
	editorRole := roles[1].(map[string]any)
	require.Equal(t, "editor", editorRole["name"])
	require.Equal(t, []any{"project:" + projectID + ":can_manage_devops"}, editorRole["groups"])
	editorPolicies := editorRole["policies"].([]any)
	require.Contains(t, editorPolicies, "p, proj:"+projectNS+":editor, applications, update/*, "+projectNS+"/*, allow")
	require.Contains(t, editorPolicies, "p, proj:"+projectNS+":editor, applications, delete/*, "+projectNS+"/*, allow")
	require.NotContains(t, editorPolicies, "p, proj:"+projectNS+":editor, applications, update, "+projectNS+"/*, allow")
	require.NotContains(t, editorPolicies, "p, proj:"+projectNS+":editor, applications, delete, "+projectNS+"/*, allow")

	// Verify derived Argo Application points to the Env's isolated scoped namespace.
	keepArgoKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoApplicationName(projectNS, "app-keep", "dev"),
	}
	keepArgo := &unstructured.Unstructured{}
	keepArgo.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"})
	require.NoError(t, cl.Get(t.Context(), keepArgoKey, keepArgo))
	destNS, _, _ := unstructured.NestedString(keepArgo.Object, "spec", "destination", "namespace")
	require.Equal(t, expectedDevNS, destNS)

	// Deleting an in-use Env is blocked by EnvFinalizer and keeps the scoped namespace intact.
	require.NoError(t, cl.Delete(t.Context(), &gotDevEnv))
	_, err = envRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: devEnvKey})
	require.NoError(t, err)
	require.NoError(t, cl.Get(t.Context(), devEnvKey, &gotDevEnv))
	require.False(t, gotDevEnv.DeletionTimestamp.IsZero())
	readyCond := meta.FindStatusCondition(gotDevEnv.Status.Conditions, "Ready")
	require.NotNil(t, readyCond)
	require.Equal(t, "DeletingBlockedInUse", readyCond.Reason)
	_, err = mgmt.CoreV1().Namespaces().Get(t.Context(), expectedDevNS, metav1.GetOptions{})
	require.NoError(t, err)

	// Default Application delete removes Argo App; subsequent Env reconcile reclaims dev's scoped namespace!
	var curKeep devopsv1alpha1.Application
	require.NoError(t, cl.Get(t.Context(), keepKey, &curKeep))
	require.NoError(t, cl.Delete(t.Context(), &curKeep))
	_, err = appRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: keepKey})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), keepKey, &curKeep)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), keepArgoKey, keepArgo)))

	_, err = envRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: devEnvKey})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), devEnvKey, &gotDevEnv)))
	_, err = mgmt.CoreV1().Namespaces().Get(t.Context(), expectedDevNS, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))

	// Cascade delete on app-cascade attaches Argo cascade finalizer before deleting Argo App.
	var curCascade devopsv1alpha1.Application
	require.NoError(t, cl.Get(t.Context(), cascadeKey, &curCascade))
	curCascade.Annotations = map[string]string{
		devopscontroller.AnnotationDeletePolicy: devopscontroller.DeletePolicyCascade,
	}
	require.NoError(t, cl.Update(t.Context(), &curCascade))
	require.NoError(t, cl.Delete(t.Context(), &curCascade))
	_, err = appRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: cascadeKey})
	require.NoError(t, err)

	cascadeArgoKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoApplicationName(projectNS, "app-cascade", "prod"),
	}
	cascadeArgo := &unstructured.Unstructured{}
	cascadeArgo.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"})
	require.NoError(t, cl.Get(t.Context(), cascadeArgoKey, cascadeArgo))
	require.False(t, cascadeArgo.GetDeletionTimestamp().IsZero())
	require.True(t, slices.Contains(cascadeArgo.GetFinalizers(), devopscontroller.ArgoCDResourceFinalizer))
}
