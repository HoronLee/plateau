package devops_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	devopscontroller "github.com/HoronLee/plateau/controller/internal/controller/devops"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
)

const pacProjectID = "demo-shop"

type pacFixture struct {
	client.WithWatch
	control                        kubernetes.Interface
	reconciler                     *devopscontroller.RepoConnReconciler
	provisioner                    *fakeRegistryProvisioner
	conn, origin, repo, copy, argo client.ObjectKey
}

func newPaCFixture(t *testing.T) *pacFixture {
	t.Helper()
	project, err := ns.DevOps.Name(pacProjectID)
	require.NoError(t, err)
	ci, err := ns.DevOpsCI.Name(pacProjectID)
	require.NoError(t, err)
	pool, control := newTestPool(t)
	git := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: project, Name: "devops-repo-main", UID: "git-origin",
			Labels: map[string]string{k8s.LabelManagedBy: k8s.ManagedByPlateau, devopsv1alpha1.LabelConnName: "main"},
			Annotations: map[string]string{
				k8s.AnnotationOwnerUID:               "connection-1",
				devopsv1alpha1.AnnotationRepoURL:     "https://git.example.org/shop/main",
				devopsv1alpha1.AnnotationProvider:    "forgejo",
				devopsv1alpha1.AnnotationProviderURL: "https://git.example.org",
			},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{"username": []byte("builder"), "token": []byte("pat-1")},
	}
	conn := &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: project, Name: "main", UID: "connection-1", Generation: 2,
			Finalizers: []string{devopsv1alpha1.RepoConnFinalizer},
		},
		Spec: devopsv1alpha1.RepoConnSpec{
			RepoURL: "https://git.example.org/shop/main", Provider: "forgejo", ProviderURL: "https://git.example.org",
			SecretRef: &corev1.LocalObjectReference{Name: git.Name},
		},
	}
	scheme := newTestScheme(t)
	cl := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(withGeneratedUIDs()).
		WithStatusSubresource(&devopsv1alpha1.RepoConn{}).
		WithObjects(newProjectNamespace(project, pacProjectID), git, conn).Build()
	prov := &fakeRegistryProvisioner{}
	return &pacFixture{
		WithWatch: cl, control: control, provisioner: prov,
		reconciler: &devopscontroller.RepoConnReconciler{
			Client:   cl,
			Scheme:   scheme,
			Pool:     pool,
			Registry: devopscontroller.NewProjectRegistry("registry.example.org", prov),
		},
		conn: client.ObjectKeyFromObject(conn), origin: client.ObjectKeyFromObject(git),
		repo: client.ObjectKey{Namespace: ci, Name: conn.Name},
		copy: client.ObjectKey{Namespace: ci, Name: git.Name},
		argo: client.ObjectKey{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: devopscontroller.ArgoRepoSecretName(project, conn.Name)},
	}
}

func (f *pacFixture) reconcile(t *testing.T) {
	t.Helper()
	_, err := f.reconciler.Reconcile(t.Context(), ctrl.Request{NamespacedName: f.conn})
	require.NoError(t, err)
}

func (f *pacFixture) secret(t *testing.T, key client.ObjectKey) *corev1.Secret {
	t.Helper()
	var sec corev1.Secret
	require.NoError(t, f.Get(t.Context(), key, &sec))
	return &sec
}

func (f *pacFixture) connection(t *testing.T) *devopsv1alpha1.RepoConn {
	t.Helper()
	var conn devopsv1alpha1.RepoConn
	require.NoError(t, f.Get(t.Context(), f.conn, &conn))
	return &conn
}

func pacRepository() *unstructured.Unstructured {
	repo := &unstructured.Unstructured{}
	repo.SetGroupVersionKind(schema.GroupVersionKind{Group: "pipelinesascode.tekton.dev", Version: "v1alpha1", Kind: "Repository"})
	return repo
}

func (f *pacFixture) application(t *testing.T, name string, spec devopsv1alpha1.ApplicationSpec) *devopsv1alpha1.Application {
	t.Helper()
	app := &devopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Namespace: f.conn.Namespace, Name: name}, Spec: spec}
	require.NoError(t, f.Create(t.Context(), app))
	return app
}

func TestRepoConnPaCInactivePathsDoNotInitializeCI(t *testing.T) {
	for _, scenario := range []string{"ordinary", "delivery", "generic"} {
		t.Run(scenario, func(t *testing.T) {
			f := newPaCFixture(t)
			ctx := t.Context()
			switch scenario {
			case "delivery":
				f.application(t, "deploy", devopsv1alpha1.ApplicationSpec{Delivery: &devopsv1alpha1.DeliverySpec{
					Targets: []devopsv1alpha1.DeliveryTarget{{Env: "test", ConnRef: f.conn.Name}},
				}})
			case "generic":
				conn := f.connection(t)
				conn.Spec.Provider = "generic"
				require.NoError(t, f.Update(ctx, conn))
				origin := f.secret(t, f.origin)
				origin.Annotations[devopsv1alpha1.AnnotationProvider] = "generic"
				origin.Data[devopsv1alpha1.SecretKeyWebhookSecret] = []byte("hook")
				require.NoError(t, f.Update(ctx, origin))
				f.application(t, "build", devopsv1alpha1.ApplicationSpec{Source: &devopsv1alpha1.SourceSpec{ConnRef: f.conn.Name}})
			}
			f.reconcile(t)
			conn := f.connection(t)
			require.True(t, meta.IsStatusConditionTrue(conn.Status.Conditions, "Ready"))
			require.Equal(t, "NotRequired", meta.FindStatusCondition(conn.Status.Conditions, "PaCRepoReady").Reason)
			_, err := ns.DevOpsCI.Get(ctx, f.control, pacProjectID, "")
			require.True(t, apierrors.IsNotFound(err))
			require.Zero(t, f.provisioner.calls.Load())
			if scenario == "delivery" {
				sec := f.secret(t, f.argo)
				require.Equal(t, []byte("pat-1"), sec.Data["password"])
			}
		})
	}
}

func TestRepoConnPaCStandaloneHookRotationAndLastReference(t *testing.T) {
	f := newPaCFixture(t)
	ctx := t.Context()
	origin := f.secret(t, f.origin)
	origin.Data[devopsv1alpha1.SecretKeyWebhookSecret] = []byte("hook-1")
	require.NoError(t, f.Update(ctx, origin))
	f.reconcile(t)

	repo := pacRepository()
	require.NoError(t, f.Get(ctx, f.repo, repo))
	conn := f.connection(t)
	require.Equal(t, f.conn.Name, conn.Status.PaCRepoName)
	projected := f.secret(t, f.copy)
	require.Equal(t, map[string][]byte{"token": []byte("pat-1"), "webhookSecret": []byte("hook-1")}, projected.Data)

	source := devopsv1alpha1.ApplicationSpec{Source: &devopsv1alpha1.SourceSpec{ConnRef: f.conn.Name}}
	app := f.application(t, "backend", source)
	origin.Data[devopsv1alpha1.SecretKeyToken] = []byte("pat-2")
	delete(origin.Data, devopsv1alpha1.SecretKeyWebhookSecret)
	require.NoError(t, f.Update(ctx, origin))
	f.reconcile(t)
	require.Equal(t, map[string][]byte{"token": []byte("pat-2")}, f.secret(t, f.copy).Data)

	registry := f.control.CoreV1().Secrets(f.repo.Namespace)
	require.NoError(t, registry.Delete(ctx, devopscontroller.RegistrySecretName, metav1.DeleteOptions{}))
	f.reconcile(t)
	_, err := registry.Get(ctx, devopscontroller.RegistrySecretName, metav1.GetOptions{})
	require.NoError(t, err)
	require.EqualValues(t, 1, f.provisioner.calls.Load())

	require.NoError(t, f.Delete(ctx, app))
	f.reconcile(t)
	require.True(t, apierrors.IsNotFound(f.Get(ctx, f.repo, repo)))
	require.True(t, apierrors.IsNotFound(f.Get(ctx, f.copy, &corev1.Secret{})))
	require.Empty(t, f.connection(t).Status.PaCRepoName)
	_, err = ns.DevOpsCI.Get(ctx, f.control, pacProjectID, "")
	require.NoError(t, err)
}

func TestRepoConnPaCURLConflictForeignOwnershipAndSanitization(t *testing.T) {
	f := newPaCFixture(t)
	ctx := t.Context()
	f.application(t, "build", devopsv1alpha1.ApplicationSpec{Source: &devopsv1alpha1.SourceSpec{ConnRef: f.conn.Name}})
	_, err := ns.DevOpsCI.Ensure(ctx, f.control, pacProjectID, "")
	require.NoError(t, err)

	other := pacRepository()
	other.SetName("other")
	other.SetNamespace(f.repo.Namespace)
	require.NoError(t, unstructured.SetNestedField(other.Object, "https://git.example.org/shop/main/", "spec", "url"))
	require.NoError(t, f.Create(ctx, other))
	_, err = f.reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: f.conn})
	require.Error(t, err)
	require.Equal(t, "URLConflict", meta.FindStatusCondition(f.connection(t).Status.Conditions, "PaCRepoReady").Reason)
	require.NoError(t, f.Delete(ctx, other))

	// Error sanitization: upstream admission error bodies must not leak secrets into conditions.
	f.reconciler.Client = interceptor.NewClient(f.WithWatch, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetObjectKind().GroupVersionKind().Kind == "Repository" {
				return errors.New("admission response including pat-1")
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	_, err = f.reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: f.conn})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "pat-1")
	require.NotContains(t, meta.FindStatusCondition(f.connection(t).Status.Conditions, "PaCRepoReady").Message, "pat-1")

	f.reconciler.Client = f.WithWatch
	f.reconcile(t)
	copySec := f.secret(t, f.copy)
	copySec.Annotations[k8s.AnnotationOwnerUID] = "foreign-uid"
	require.NoError(t, f.Update(ctx, copySec))
	_, err = f.reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: f.conn})
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)
}
