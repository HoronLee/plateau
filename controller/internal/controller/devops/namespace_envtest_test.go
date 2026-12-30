package devops_test

import (
	"os"
	"testing"

	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestScopedNamespaceEnvtestConditionalDeleteAndTerminatingWait(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("just controller::test supplies the local envtest binaries")
	}
	env := &envtest.Environment{}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	c, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	ctx := t.Context()

	space, err := ns.DevOpsCD.Ensure(ctx, c, "demo-shop", "prod", "local", "env-1")
	require.NoError(t, err)

	// Foreign owner UID must be rejected without initiating deletion.
	_, err = ns.DevOpsCD.Delete(ctx, c, "demo-shop", "prod", "local", "env-2")
	require.ErrorIs(t, err, k8s.ErrNamespaceConflict)
	current, err := c.CoreV1().Namespaces().Get(ctx, space.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.Nil(t, current.DeletionTimestamp)
	require.Equal(t, corev1.NamespaceActive, current.Status.Phase)

	// Matching owner initiates conditional UID deletion; without a namespace controller,
	// kube-apiserver keeps the Namespace in Terminating until Finalize clears spec.finalizers.
	gone, err := ns.DevOpsCD.Delete(ctx, c, "demo-shop", "prod", "local", "env-1")
	require.NoError(t, err)
	require.False(t, gone)

	terminating, err := c.CoreV1().Namespaces().Get(ctx, space.Name, metav1.GetOptions{})
	require.NoError(t, err)
	require.NotNil(t, terminating.DeletionTimestamp)
	require.Equal(t, corev1.NamespaceTerminating, terminating.Status.Phase)

	// Repeated Delete while Terminating keeps returning gone=false.
	gone, err = ns.DevOpsCD.Delete(ctx, c, "demo-shop", "prod", "local", "env-1")
	require.NoError(t, err)
	require.False(t, gone)

	// Simulate namespace controller finalization and verify gone=true.
	terminating.Spec.Finalizers = nil
	_, err = c.CoreV1().Namespaces().Finalize(ctx, terminating, metav1.UpdateOptions{})
	require.NoError(t, err)

	gone, err = ns.DevOpsCD.Delete(ctx, c, "demo-shop", "prod", "local", "env-1")
	require.NoError(t, err)
	require.True(t, gone)
}
