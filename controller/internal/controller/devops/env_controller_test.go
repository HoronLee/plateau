package devops_test

import (
	"testing"

	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	devopscontroller "github.com/HoronLee/plateau/controller/internal/controller/devops"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const envProjectID = "env-lifecycle"

func newEnvFixture(t *testing.T) (*devopscontroller.EnvReconciler, ctrl.Request, *k8sfake.Clientset, *fakeRegistryProvisioner) {
	t.Helper()
	project, err := ns.DevOps.Name(envProjectID)
	require.NoError(t, err)
	env := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{
			Name: "prod", Namespace: project, UID: "env-prod", Generation: 2,
			Finalizers: []string{devopsv1alpha1.EnvFinalizer},
		},
		Spec: devopsv1alpha1.EnvSpec{Location: "local"},
	}
	scheme := newTestScheme(t)
	c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(withGeneratedUIDs()).
		WithStatusSubresource(&devopsv1alpha1.Env{}, &devopsv1alpha1.Application{}).
		WithObjects(newProjectNamespace(project, envProjectID), env).Build()
	pool, target := newTestPool(t)
	prov := &fakeRegistryProvisioner{}
	r := &devopscontroller.EnvReconciler{
		Client:   c,
		Scheme:   scheme,
		Pool:     pool,
		Registry: devopscontroller.NewProjectRegistry("", prov),
	}
	return r, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(env)}, target, prov
}

func TestEnvRegistryRotationAndLostCopy(t *testing.T) {
	ctx := t.Context()
	r, req, target, prov := newEnvFixture(t)
	_, err := r.Reconcile(ctx, req)
	require.NoError(t, err)

	var env devopsv1alpha1.Env
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	require.True(t, meta.IsStatusConditionTrue(env.Status.Conditions, "Ready"))

	var source corev1.Secret
	key := client.ObjectKey{Namespace: req.Namespace, Name: devopscontroller.RegistrySecretName}
	require.NoError(t, r.Get(ctx, key, &source))
	rotated, err := devopscontroller.BuildDockerConfigJSON("registry.plateau.localhost", "bot", "rotated")
	require.NoError(t, err)
	source.Data[corev1.DockerConfigJsonKey] = rotated
	require.NoError(t, r.Update(ctx, &source))

	secrets := target.CoreV1().Secrets(env.Status.TargetNamespace)
	require.NoError(t, secrets.Delete(ctx, key.Name, metav1.DeleteOptions{}))
	_, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	copied, err := secrets.Get(ctx, key.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, rotated, copied.Data[corev1.DockerConfigJsonKey])
	require.Equal(t, string(env.UID), copied.Annotations[k8s.AnnotationOwnerUID])
	require.EqualValues(t, 1, prov.calls.Load())
}

func TestEnvRefusesClusterReplacementAndForeignNamespace(t *testing.T) {
	ctx := t.Context()
	r, req, target, _ := newEnvFixture(t)
	_, err := r.Reconcile(ctx, req)
	require.NoError(t, err)

	var env devopsv1alpha1.Env
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	boundCluster := env.Status.TargetClusterUID
	boundNS := env.Status.TargetNamespace

	originalPool := r.Pool
	otherPool, foreign := newTestPool(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system", UID: "different-cluster"}})
	r.Pool = otherPool
	_, err = r.Reconcile(ctx, req)
	require.Error(t, err)
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	require.True(t, meta.IsStatusConditionFalse(env.Status.Conditions, "ClusterReady"))
	require.Equal(t, boundCluster, env.Status.TargetClusterUID)
	_, err = foreign.CoreV1().Namespaces().Get(ctx, boundNS, metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err))

	r.Pool = originalPool
	spaces := target.CoreV1().Namespaces()
	require.NoError(t, spaces.Delete(ctx, boundNS, metav1.DeleteOptions{}))
	foreignSpace, err := ns.DevOpsCD.Ensure(ctx, target, envProjectID, env.Name, env.Spec.Location, "other-env-uid")
	require.NoError(t, err)
	require.NoError(t, r.Delete(ctx, &env))
	_, err = r.Reconcile(ctx, req)
	require.Error(t, err)
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	require.Contains(t, env.Finalizers, devopsv1alpha1.EnvFinalizer)
	actual, err := spaces.Get(ctx, boundNS, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, foreignSpace.Annotations[k8s.AnnotationOwnerUID], actual.Annotations[k8s.AnnotationOwnerUID])
}

func TestEnvDeleteWaitsForArgoAndNamespaceDisappearance(t *testing.T) {
	ctx := t.Context()
	r, req, target, _ := newEnvFixture(t)
	_, err := r.Reconcile(ctx, req)
	require.NoError(t, err)

	var env devopsv1alpha1.Env
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	argo := &unstructured.Unstructured{}
	argo.SetGroupVersionKind(schema.GroupVersionKind{Group: "argoproj.io", Version: "v1alpha1", Kind: "Application"})
	argo.SetNamespace(devopscontroller.DefaultArgoCDNamespace)
	argo.SetName(devopscontroller.ArgoApplicationName(envProjectID, "api", env.Name))
	argo.SetFinalizers([]string{devopscontroller.ArgoCDResourceFinalizer})
	require.NoError(t, r.Create(ctx, argo))

	app := &devopsv1alpha1.Application{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: req.Namespace}}
	require.NoError(t, r.Create(ctx, app))
	app.Status.Targets = []devopsv1alpha1.DeliveryTargetStatus{{Env: env.Name, ArgoApplication: argo.GetName()}}
	require.NoError(t, r.Status().Update(ctx, app))
	require.NoError(t, r.Delete(ctx, argo))
	require.NoError(t, r.Delete(ctx, &env))

	result, err := r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.Positive(t, result.RequeueAfter)
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	require.Contains(t, env.Finalizers, devopsv1alpha1.EnvFinalizer)

	require.NoError(t, r.Get(ctx, client.ObjectKeyFromObject(argo), argo))
	argo.SetFinalizers(nil)
	require.NoError(t, r.Update(ctx, argo))

	spaces := target.CoreV1().Namespaces()
	space, err := spaces.Get(ctx, env.Status.TargetNamespace, metav1.GetOptions{})
	require.NoError(t, err)
	now := metav1.Now()
	space.DeletionTimestamp = &now
	_, err = spaces.Update(ctx, space, metav1.UpdateOptions{})
	require.NoError(t, err)

	result, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.Positive(t, result.RequeueAfter)
	require.NoError(t, r.Get(ctx, req.NamespacedName, &env))
	require.Contains(t, env.Finalizers, devopsv1alpha1.EnvFinalizer)

	require.NoError(t, spaces.Delete(ctx, space.Name, metav1.DeleteOptions{}))
	_, err = r.Reconcile(ctx, req)
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(r.Get(ctx, req.NamespacedName, &env)))
}
