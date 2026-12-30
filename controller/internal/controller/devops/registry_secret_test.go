package devops

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type registryIssuer struct{ calls atomic.Int32 }

func (p *registryIssuer) EnsureRegistryDockerConfig(_ context.Context, projectID, host string) ([]byte, error) {
	p.calls.Add(1)
	return BuildDockerConfigJSON(host, projectID, "fresh")
}

func TestRegistryCopiesDoNotRotateProjectKey(t *testing.T) {
	ctx := t.Context()
	projectNS, err := ns.DevOps.Name("demo")
	require.NoError(t, err)
	space := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:        projectNS,
		UID:         "one",
		Labels:      map[string]string{k8s.LabelManagedBy: k8s.ManagedByPlateau, k8s.MetadataKeyProduct: ns.DevOps.Product},
		Annotations: map[string]string{k8s.MetadataKeyProjectID: "demo"},
	}}
	c := fake.NewClientBuilder().WithObjects(space).Build()
	issuer := new(registryIssuer)
	coord := NewProjectRegistry("", issuer)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range cap(errs) {
		wg.Go(func() {
			_, err := coord.ensure(ctx, c, projectNS)
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	origin, err := coord.ensure(ctx, c, projectNS)
	require.NoError(t, err)
	require.Equal(t, int32(1), issuer.calls.Load())
	require.Contains(t, string(origin.Data[corev1.DockerConfigJsonKey]), defaultRegistryHost)

	cluster := k8sfake.NewClientset()
	dest, err := ns.DevOpsCD.Name("demo", "prod")
	require.NoError(t, err)
	require.NoError(t, syncRegistryCopy(ctx, cluster, dest, origin, "env"))
	origin.Data[corev1.DockerConfigJsonKey], err = BuildDockerConfigJSON("registry.example.org", "demo", "rotated")
	require.NoError(t, err)
	require.NoError(t, syncRegistryCopy(ctx, cluster, dest, origin, "env"))
	require.ErrorIs(t, syncRegistryCopy(ctx, cluster, dest, origin, "other"), k8s.ErrNamespaceConflict)
	copied, err := cluster.CoreV1().Secrets(dest).Get(ctx, RegistrySecretName, metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, origin.Data, copied.Data)
	require.Equal(t, "env", copied.Annotations[k8s.AnnotationOwnerUID])
}
