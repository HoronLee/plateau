package devops_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	devopscontroller "github.com/HoronLee/plateau/controller/internal/controller/devops"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
)

const argoTestProject = "demo-shop"

func TestArgoDeliveryNames(t *testing.T) {
	name := devopscontroller.ArgoApplicationName(argoTestProject, "api-v2", "prod")
	require.Regexp(t, `^pdo-api-v2-prod-[a-z2-7]{16}$`, name)
	require.NotEqual(t, name, devopscontroller.ArgoApplicationName(argoTestProject, "api", "v2-prod"))
	require.NotEqual(t, name, devopscontroller.ArgoApplicationName("demo-shop-2", "api-v2", "prod"))
	long := devopscontroller.ArgoApplicationName(argoTestProject, strings.Repeat("a", 40), strings.Repeat("e", 40))
	require.Len(t, long, 63)
	require.Empty(t, validation.IsDNS1123Label(long))
	trimmed := devopscontroller.ArgoApplicationName(argoTestProject, strings.Repeat("a", 39), "e-ast")
	require.Len(t, trimmed, 62)
	require.NotContains(t, trimmed, "--")
}

func argoDeliveryFixture(t *testing.T) (*devopscontroller.AppReconciler, client.WithWatch, ctrl.Request) {
	t.Helper()
	pool, mgmt := newTestPool(t)
	space, err := ns.DevOps.Name(argoTestProject)
	require.NoError(t, err)
	ready := []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, ObservedGeneration: 1}}
	objects := []client.Object{newProjectNamespace(space, argoTestProject), &devopsv1alpha1.RepoConn{
		ObjectMeta: metav1.ObjectMeta{Name: "deploy", Namespace: space, Generation: 1, UID: "repo-1"},
		Spec:       devopsv1alpha1.RepoConnSpec{RepoURL: "https://git.example.org/acme/deploy"},
		Status:     devopsv1alpha1.RepoConnStatus{Conditions: ready, ObservedGeneration: 1},
	}}
	for _, pair := range [][2]string{{"api-v2", "prod"}, {"api", "v2-prod"}} {
		app, env := pair[0], pair[1]
		uid := types.UID("env-" + env)
		target, err := ns.DevOpsCD.Ensure(t.Context(), mgmt, argoTestProject, env, "local", uid)
		require.NoError(t, err)
		objects = append(objects, &devopsv1alpha1.Env{
			ObjectMeta: metav1.ObjectMeta{Name: env, Namespace: space, Generation: 1, UID: uid},
			Spec:       devopsv1alpha1.EnvSpec{Location: "local"},
			Status: devopsv1alpha1.EnvStatus{
				ObservedGeneration: 1, Conditions: ready, TargetNamespace: target.Name, TargetClusterUID: "cluster-1",
			},
		}, &devopsv1alpha1.Application{
			ObjectMeta: metav1.ObjectMeta{
				Name: app, Namespace: space, Generation: 1, UID: types.UID("app-" + app),
				Finalizers: []string{devopsv1alpha1.ApplicationFinalizer},
			},
			Spec: devopsv1alpha1.ApplicationSpec{Delivery: &devopsv1alpha1.DeliverySpec{Targets: []devopsv1alpha1.DeliveryTarget{
				{Env: env, ConnRef: "deploy", Path: "apps/" + app},
			}}},
		})
	}
	cl := fake.NewClientBuilder().WithScheme(newTestScheme(t)).WithObjects(objects...).
		WithStatusSubresource(&devopsv1alpha1.Application{}, &devopsv1alpha1.RepoConn{}, &devopsv1alpha1.Env{}).
		WithInterceptorFuncs(withGeneratedUIDs()).Build()
	r := &devopscontroller.AppReconciler{
		Client:   cl,
		Pool:     pool,
		Registry: devopscontroller.NewProjectRegistry("registry.example.org", &fakeRegistryProvisioner{}),
	}
	return r, cl, ctrl.Request{NamespacedName: client.ObjectKey{Namespace: space, Name: "api-v2"}}
}

func readArgo(t *testing.T, c client.Client, kind, name string) *unstructured.Unstructured {
	t.Helper()
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: kind})
	require.NoError(t, c.Get(t.Context(), client.ObjectKey{Namespace: devopscontroller.DefaultArgoCDNamespace, Name: name}, obj))
	return obj
}

func readDeliveryApp(t *testing.T, c client.Client, req ctrl.Request) *devopsv1alpha1.Application {
	t.Helper()
	var app devopsv1alpha1.Application
	require.NoError(t, c.Get(t.Context(), req.NamespacedName, &app))
	return &app
}

func TestArgoDeliveryIsolationPruneAndTermination(t *testing.T) {
	ctx := t.Context()
	r, c, first := argoDeliveryFixture(t)
	second := first
	second.Name = "api"
	for _, req := range []ctrl.Request{first, second} {
		_, err := r.Reconcile(ctx, req)
		require.NoError(t, err)
	}
	for _, req := range []ctrl.Request{second, first} {
		app := readDeliveryApp(t, c, req)
		require.Len(t, app.Status.Targets, 1)
		binding := app.Status.Targets[0]
		argo := readArgo(t, c, "Application", binding.ArgoApplication)
		require.Equal(t, string(app.UID), argo.GetAnnotations()[k8s.AnnotationOwnerUID])
		argo.SetFinalizers([]string{"example.org/pending", devopscontroller.ArgoCDResourceFinalizer + "/background"})
		require.NoError(t, c.Update(ctx, argo))
		app.Spec.Delivery.Targets[0].Path = "v2/" + req.Name
		require.NoError(t, c.Update(ctx, app))
		_, err := r.Reconcile(ctx, req)
		require.NoError(t, err)
		live := readArgo(t, c, "Application", binding.ArgoApplication)
		path, _, err := unstructured.NestedString(live.Object, "spec", "source", "path")
		require.NoError(t, err)
		require.Equal(t, "v2/"+req.Name, path)
	}

	app := readDeliveryApp(t, c, first)
	other := readArgo(t, c, "Application", readDeliveryApp(t, c, second).Status.Targets[0].ArgoApplication)
	require.NoError(t, c.Delete(ctx, app))
	result, err := r.Reconcile(ctx, first)
	require.NoError(t, err)
	require.Positive(t, result.RequeueAfter)
	waiting := readDeliveryApp(t, c, first)
	require.Contains(t, waiting.Finalizers, devopsv1alpha1.ApplicationFinalizer)
	pending := readArgo(t, c, "Application", waiting.Status.Targets[0].ArgoApplication)
	require.Equal(t, []string{"example.org/pending"}, pending.GetFinalizers())

	pending.SetFinalizers(nil)
	require.NoError(t, c.Update(ctx, pending))
	_, err = r.Reconcile(ctx, first)
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(c.Get(ctx, first.NamespacedName, &devopsv1alpha1.Application{})))
	require.Equal(t, other, readArgo(t, c, "Application", other.GetName()))
}

func TestArgoDeliveryRejectsForeignObjectsAndReplacedNamespaceCascade(t *testing.T) {
	ctx := t.Context()
	r, c, req := argoDeliveryFixture(t)
	_, err := r.Reconcile(ctx, req)
	require.NoError(t, err)

	app := readDeliveryApp(t, c, req)
	original := app.Status.Targets
	argo := readArgo(t, c, "Application", original[0].ArgoApplication)

	// Foreign owner-uid on Argo Application blocks overwrite and delete.
	annotations := argo.GetAnnotations()
	annotations[k8s.AnnotationOwnerUID] = "different-source"
	argo.SetAnnotations(annotations)
	require.NoError(t, c.Update(ctx, argo))
	app.Spec.Delivery.Targets[0].Path = "not-authorized"
	require.NoError(t, c.Update(ctx, app))
	_, err = r.Reconcile(ctx, req)
	require.Error(t, err)
	require.True(t, meta.IsStatusConditionFalse(readDeliveryApp(t, c, req).Status.Conditions, "Ready"))

	// Restore owner-uid, then replace target Namespace owner-uid and ensure cascade delete refuses to run.
	annotations[k8s.AnnotationOwnerUID] = string(app.UID)
	argo.SetAnnotations(annotations)
	require.NoError(t, c.Update(ctx, argo))

	cluster, err := r.Pool.ClientFor("local", ns.DevOpsCD.Product)
	require.NoError(t, err)
	spaces := cluster.CoreV1().Namespaces()
	require.NoError(t, spaces.Delete(ctx, original[0].TargetNamespace, metav1.DeleteOptions{}))
	_, err = ns.DevOpsCD.Ensure(ctx, cluster, argoTestProject, "prod", "local", "replaced-env-uid")
	require.NoError(t, err)

	app = readDeliveryApp(t, c, req)
	app.Annotations = map[string]string{devopsv1alpha1.AnnotationDeletePolicy: devopsv1alpha1.DeletePolicyCascade}
	require.NoError(t, c.Update(ctx, app))
	require.NoError(t, c.Delete(ctx, app))
	_, err = r.Reconcile(ctx, req)
	require.Error(t, err)
	require.Contains(t, readDeliveryApp(t, c, req).Finalizers, devopsv1alpha1.ApplicationFinalizer)
	require.True(t, readArgo(t, c, "Application", argo.GetName()).GetDeletionTimestamp().IsZero())
}
