package data_test

import (
	"os"
	"strings"
	"testing"

	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	"knative.dev/networking/pkg/apis/networking"
	netcfg "knative.dev/networking/pkg/config"
	"knative.dev/serving/pkg/apis/serving"
	routecfg "knative.dev/serving/pkg/reconciler/route/config"
	"knative.dev/serving/pkg/reconciler/route/domains"
	"knative.dev/serving/pkg/reconciler/service/resources"
)

func TestKnativePublicAndInternalRouteTemplates(t *testing.T) {
	t.Parallel()
	manifest, err := os.Open("../../../../../deploy/k8s/operators/base/knative-serving.yaml")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, manifest.Close()) })
	var operator struct {
		Kind string
		Spec struct {
			Config struct {
				Network map[string]string
				Domain  map[string]string
			}
		}
	}
	decoder := yaml.NewDecoder(manifest)
	for operator.Kind != "KnativeServing" {
		require.NoError(t, decoder.Decode(&operator))
	}
	network, err := netcfg.NewConfigFromMap(operator.Spec.Config.Network)
	require.NoError(t, err)
	domain, err := routecfg.NewDomainFromConfigMap(&corev1.ConfigMap{Data: operator.Spec.Config.Domain})
	require.NoError(t, err)
	ctx := routecfg.ToContext(t.Context(), &routecfg.Config{Network: network, Domain: domain})
	uc, _, local, remote := setupDataTestEnv(t)
	plan := corecrud.MustBuildResourcePlan[*v1.Service](v1.ServiceCRUDDescriptor())
	create := func(project, location, id, tag string) (string, string) {
		t.Helper()
		name := v1.NewServiceName(project, location, id)
		prepared, err := plan.PrepareCreate(&v1.Service{
			Template: &v1.RevisionTemplate{Container: &v1.Container{Image: proto.String("nginx:alpine")}},
			Traffic:  []*v1.TrafficTarget{{Target: &v1.TrafficTarget_LatestRevision{LatestRevision: true}, Percent: proto.Int32(100), Tag: &tag}},
		})
		require.NoError(t, err)
		created, err := uc.CreateService(ctx, name, prepared)
		require.NoError(t, err)
		cluster := local
		if location != "local" {
			cluster = remote
		}
		space, err := ns.CloudRun.Name(project)
		require.NoError(t, err)
		cluster.mu.Lock()
		svc := cluster.services[space][id].DeepCopy()
		cluster.mu.Unlock()
		require.NotContains(t, svc.Spec.Template.Annotations, "plateau.dev/route-code")
		route := resources.MakeRoute(svc)
		code := data.RouteCode(project, location)
		require.Equal(t, created.GetUid(), route.Annotations["plateau.dev/service-uid"])
		require.Equal(t, code, route.Annotations["plateau.dev/route-code"])
		primary, err := domains.DomainNameFromTemplate(ctx, route.ObjectMeta, id)
		require.NoError(t, err)
		require.Equal(t, id+"-"+code+".run.plateau.localhost", primary)
		previewName, err := domains.HostnameFromTemplate(ctx, id, tag)
		require.NoError(t, err)
		preview, err := domains.DomainNameFromTemplate(ctx, route.ObjectMeta, previewName)
		require.NoError(t, err)
		require.Equal(t, tag+"--"+primary, preview)
		require.Equal(t, "https://"+primary, created.GetUri())
		require.Equal(t, "https://"+preview, created.GetTrafficStatuses()[0].GetUri())

		route.Namespace = "renamed"
		stable, err := domains.DomainNameFromTemplate(ctx, route.ObjectMeta, id)
		require.NoError(t, err)
		require.Equal(t, primary, stable)
		route.Labels[networking.VisibilityLabelKey] = serving.VisibilityClusterLocal
		internal, err := domains.DomainNameFromTemplate(ctx, route.ObjectMeta, id)
		require.NoError(t, err)
		require.Equal(t, id+".renamed."+routecfg.DefaultDomain, internal)
		delete(route.Labels, networking.VisibilityLabelKey)
		delete(route.Annotations, "plateau.dev/route-code")
		_, err = domains.DomainNameFromTemplate(ctx, route.ObjectMeta, previewName)
		require.ErrorIs(t, err, domains.ErrDomainName)
		delete(route.Annotations, "plateau.dev/service-uid")
		route.Annotations["plateau.dev/route-code"] = code
		unmanaged, err := domains.DomainNameFromTemplate(ctx, route.ObjectMeta, id)
		require.NoError(t, err)
		require.Equal(t, id+"-renamed.run.plateau.localhost", unmanaged)
		return primary, preview
	}
	create("shop", "local", "a", "b")
	longest, preview := create("shop", "local", strings.Repeat("a", 30), strings.Repeat("b", 15))
	require.Len(t, strings.SplitN(longest, ".", 2)[0], 41)
	require.Len(t, strings.SplitN(preview, ".", 2)[0], 58)
	main, blue := create("shop", "local", "api", "blue")
	other, _ := create("shop", "local", "blue-api", "release-1")
	require.NotEqual(t, other, blue)
	regional, _ := create("shop", "asia-east1", "api", "blue")
	foreign, _ := create("another", "local", "api", "blue")
	require.NotEqual(t, main, regional)
	require.NotEqual(t, main, foreign)
}
