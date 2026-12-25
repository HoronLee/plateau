package devops_test

import (
	"context"
	"encoding/json"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	devopscontroller "github.com/HoronLee/plateau/controller/internal/controller/devops"
)

type fakeRegistryProvisioner struct {
	calls atomic.Int32
}

func (f *fakeRegistryProvisioner) EnsureRegistryDockerConfig(_ context.Context, projectID, registryHost string) ([]byte, error) {
	n := f.calls.Add(1)
	return devopscontroller.BuildDockerConfigJSON(registryHost, "sa_"+projectID, "secret-"+string(rune('0'+n)))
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
					{Environment: "dev", ConnRef: "monorepo", Path: "deploy/worker"},
				},
			},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Application{}).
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

func TestApplicationRegistrySelfHealingAndDeletePolicies(t *testing.T) {
	scheme := newTestScheme(t)
	const projectNS = "pcp-r6xx2dbd5vzbwpgt"
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"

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
	appKeep := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app-keep", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.ApplicationSpec{
			Delivery: &devopsv1alpha1.DeliverySpec{
				Targets: []devopsv1alpha1.DeliveryTarget{
					{Environment: "dev", ConnRef: "deploy-repo", Path: "apps/keep/dev"},
				},
			},
		},
	}
	appCascade := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: "app-cascade", Namespace: projectNS, Generation: 1},
		Spec: devopsv1alpha1.ApplicationSpec{
			Delivery: &devopsv1alpha1.DeliverySpec{
				Targets: []devopsv1alpha1.DeliveryTarget{
					{Environment: "prod", ConnRef: "deploy-repo", Path: "apps/cascade/prod"},
				},
			},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Application{}).
		WithObjects(newProjectNamespace(projectNS, projectID), deployConn, appKeep, appCascade).
		Build()

	rcRec := &devopscontroller.RepoConnReconciler{
		Client:          cl,
		Scheme:          scheme,
		ArgoCDNamespace: devopscontroller.DefaultArgoCDNamespace,
	}
	reconcileTwice(t, rcRec, types.NamespacedName{Namespace: projectNS, Name: "deploy-repo"})

	prov := &fakeRegistryProvisioner{}
	appRec := &devopscontroller.ApplicationReconciler{
		Client:              cl,
		Scheme:              scheme,
		ArgoCDNamespace:     devopscontroller.DefaultArgoCDNamespace,
		RegistryHost:        "https://registry.plateau.localhost",
		RegistryProvisioner: prov,
	}

	keepKey := types.NamespacedName{Namespace: projectNS, Name: "app-keep"}
	cascadeKey := types.NamespacedName{Namespace: projectNS, Name: "app-cascade"}
	reconcileTwice(t, appRec, keepKey)
	reconcileTwice(t, appRec, cascadeKey)

	// Registry Secret should be created once and reused across reconciles without extra RPC calls.
	require.Equal(t, int32(1), prov.calls.Load())
	var regSec corev1.Secret
	regKey := types.NamespacedName{Namespace: projectNS, Name: devopscontroller.RegistrySecretName}
	require.NoError(t, cl.Get(t.Context(), regKey, &regSec))
	require.Equal(t, corev1.SecretTypeDockerConfigJson, regSec.Type)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal(regSec.Data[corev1.DockerConfigJsonKey], &cfg))
	require.Contains(t, cfg, "auths")

	// Self-healing: delete Secret/plateau-registry and reconcile -> recreates with a fresh key.
	require.NoError(t, cl.Delete(t.Context(), &regSec))
	_, err := appRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: keepKey})
	require.NoError(t, err)
	require.Equal(t, int32(2), prov.calls.Load())
	require.NoError(t, cl.Get(t.Context(), regKey, &regSec))

	// Verify AppProject and Argo Applications exist with default autoSync enabled.
	appProj := &unstructured.Unstructured{}
	appProj.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "AppProject"})
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: projectNS}, appProj))
	repos, _, _ := unstructured.NestedStringSlice(appProj.Object, "spec", "sourceRepos")
	require.Contains(t, repos, "https://git.plateau.localhost/demo/deploy-manifests")
	require.Contains(t, repos, "https://git.plateau.localhost/demo/deploy-manifests.git")

	keepArgoKey := types.NamespacedName{
		Namespace: devopscontroller.DefaultArgoCDNamespace,
		Name:      devopscontroller.ArgoApplicationName(projectNS, "app-keep", "dev"),
	}
	keepArgo := &unstructured.Unstructured{}
	keepArgo.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"})
	require.NoError(t, cl.Get(t.Context(), keepArgoKey, keepArgo))
	pruneVal, found, _ := unstructured.NestedBool(keepArgo.Object, "spec", "syncPolicy", "automated", "prune")
	require.True(t, found && pruneVal)

	// Default delete (no cascade annotation): strips Argo cascade finalizer if present and deletes Argo App cleanly.
	keepArgo.SetFinalizers([]string{devopscontroller.ArgoCDResourceFinalizer})
	require.NoError(t, cl.Update(t.Context(), keepArgo))

	var curKeep devopsv1alpha1.Application
	require.NoError(t, cl.Get(t.Context(), keepKey, &curKeep))
	require.NoError(t, cl.Delete(t.Context(), &curKeep))
	_, err = appRec.Reconcile(t.Context(), ctrl.Request{NamespacedName: keepKey})
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), keepKey, &curKeep)))
	require.True(t, apierrors.IsNotFound(cl.Get(t.Context(), keepArgoKey, keepArgo)))

	// Cascade delete (with annotation): attaches Argo cascade finalizer before Delete so Argo CD cleans workloads.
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

	// Shared project resources (plateau-registry Secret & AppProject) remain intact.
	require.NoError(t, cl.Get(t.Context(), regKey, &regSec))
	require.NoError(t, cl.Get(t.Context(), types.NamespacedName{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: projectNS}, appProj))
}
