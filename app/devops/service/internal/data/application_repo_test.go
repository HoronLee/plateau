package data

import (
	"testing"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/internal/ns"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestApplicationTargetProjectionAndEnvDeletionGuard(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	managementNS, err := ns.DevOps.Name(projectID)
	require.NoError(t, err)
	target, err := ns.DevOpsCD.Name(projectID, "prod")
	require.NoError(t, err)
	cfg, err := biz.NormalizeConfig(&conf.Devops{})
	require.NoError(t, err)

	app := &devopsv1alpha1.Application{
		ObjectMeta: metav1.ObjectMeta{Namespace: managementNS, Name: "api", UID: "api-uid"},
		Spec: devopsv1alpha1.ApplicationSpec{Delivery: &devopsv1alpha1.DeliverySpec{
			Targets: []devopsv1alpha1.DeliveryTarget{{Env: "prod", ConnRef: "manifests", Path: "deploy"}},
		}},
		Status: devopsv1alpha1.ApplicationStatus{Targets: []devopsv1alpha1.DeliveryTargetStatus{{
			Env: "prod", Location: "remote", TargetNamespace: target, ArgoApplication: "controller-assigned-name",
		}}},
	}
	env := &devopsv1alpha1.Env{
		ObjectMeta: metav1.ObjectMeta{Namespace: managementNS, Name: "prod", UID: "env-uid"},
		Spec:       devopsv1alpha1.EnvSpec{DisplayName: "Production", Location: "remote"},
		Status:     devopsv1alpha1.EnvStatus{TargetClusterUID: "cluster-uid", TargetNamespace: target, ReferencedBy: []string{"api"}},
	}
	cl := newTestDevOpsScheme(t).WithObjects(app, env).Build()
	d := &Data{client: cl, control: newExecutionTestClient(t, projectID), cfg: cfg}
	apps, err := NewApplicationRepo(d)
	require.NoError(t, err)
	envs, err := NewEnvRepo(d)
	require.NoError(t, err)

	dto, err := apps.GetApplication(t.Context(), devopsv1.NewApplicationName(projectID, "api"))
	require.NoError(t, err)
	require.Len(t, dto.GetTargetStatuses(), 1)
	status := dto.GetTargetStatuses()[0]
	require.Equal(t, "Production", status.GetEnvDisplayName())
	require.Equal(t, "controller-assigned-name", status.GetArgoApplication())
	require.Equal(t, cfg.GetArgocdPublicUrl()+"/applications/controller-assigned-name", status.GetArgoUrl())
	require.Equal(t, target, status.GetTargetNamespace())

	require.ErrorIs(t, envs.DeleteEnv(t.Context(), devopsv1.NewEnvName(projectID, "prod"), "", true), biz.ErrInUse)
}
