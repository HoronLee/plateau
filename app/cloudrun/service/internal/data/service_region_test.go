package data_test

import (
	"strings"
	"testing"

	v1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/internal/ns"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	servingv1 "knative.dev/serving/pkg/apis/serving/v1"
)

func TestCloudRunNamespaceIsolation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	uc, revisions, local, remote := setupDataTestEnv(t)
	plan := corecrud.MustBuildResourcePlan[*v1.Service](v1.ServiceCRUDDescriptor())
	project := strings.Repeat("p", 70)
	name := v1.NewServiceName(project, "local", "web")
	space, err := ns.CloudRun.Name(project)
	require.NoError(t, err)
	wildcard := locationv1.NewLocationName(project, "-")
	query, err := plan.PrepareList(corecrud.ListInput{Collection: wildcard.MustFormat() + "/services"})
	require.NoError(t, err)
	result, err := uc.ListServices(ctx, wildcard, query)
	require.NoError(t, err)
	require.Empty(t, result.Items())
	_, err = uc.GetService(ctx, name)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.NoError(t, uc.DeleteService(ctx, name, "", true))
	local.mu.Lock()
	require.NotContains(t, local.namespaces, space)
	local.mu.Unlock()

	input, err := plan.PrepareCreate(&v1.Service{Template: &v1.RevisionTemplate{Container: &v1.Container{Image: proto.String("nginx:alpine")}}})
	require.NoError(t, err)
	created, err := uc.CreateService(ctx, name, input)
	require.NoError(t, err)
	_, err = uc.CreateService(ctx, v1.NewServiceName(project, "local", "other"), input)
	require.NoError(t, err)
	foreign, err := uc.CreateService(ctx, v1.NewServiceName(project, "asia-east1", "web"), input)
	require.NoError(t, err)
	revision, err := v1.ParseRevisionName(created.GetLatestCreatedRevision())
	require.NoError(t, err)
	local.mu.Lock()
	owned := local.namespaces[space].DeepCopy()
	require.Equal(t, project, owned.Annotations[k8s.MetadataKeyProjectID])
	require.NotContains(t, owned.Labels, k8s.MetadataKeyProjectID)
	local.namespaceReads, local.workloadReads = 0, 0
	local.namespaces[space].Annotations[k8s.LabelLocation] = "asia-east1"
	local.mu.Unlock()
	remote.mu.Lock()
	remote.namespaceReads = 0
	remote.mu.Unlock()

	result, err = uc.ListServices(ctx, wildcard, query)
	require.NoError(t, err)
	require.Len(t, result.Items(), 3)
	for _, svc := range result.Items() {
		if svc.GetUid() == foreign.GetUid() {
			require.Equal(t, foreign.GetUri(), svc.GetUri())
			continue
		}
		require.Empty(t, svc.GetUri())
		require.Nil(t, svc.GetTemplate())
		require.Equal(t, "OwnershipConflict", svc.GetConditions()[0].GetReason())
	}
	local.mu.Lock()
	require.Equal(t, 1, local.namespaceReads)
	local.mu.Unlock()
	remote.mu.Lock()
	require.Equal(t, 1, remote.namespaceReads)
	remote.mu.Unlock()
	_, err = uc.GetService(ctx, name)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = uc.ListServiceEvents(ctx, name, biz.EventListQuery{})
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = revisions.GetRevision(ctx, revision)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, _, err = revisions.ListRevisions(ctx, name, 10, "")
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = revisions.ListRevisionLogs(ctx, revision, biz.LogListQuery{})
	require.ErrorIs(t, err, biz.ErrConflict)
	require.ErrorIs(t, revisions.WatchRevisionLogs(ctx, revision, biz.LogWatchQuery{}, nil, nil), biz.ErrConflict)
	require.ErrorIs(t, uc.DeleteService(ctx, name, "", false), biz.ErrConflict)
	local.mu.Lock()
	require.Zero(t, local.workloadReads)
	delete(local.namespaces, space)
	local.mu.Unlock()
	_, err = uc.GetService(ctx, name)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = revisions.ListRevisionLogs(ctx, revision, biz.LogListQuery{})
	require.ErrorIs(t, err, biz.ErrNotFound)
	local.mu.Lock()
	require.NotContains(t, local.namespaces, space)
	local.namespaces[space] = owned
	local.mu.Unlock()
	require.NoError(t, uc.DeleteService(ctx, name, "", false))
	_, err = uc.GetService(ctx, v1.NewServiceName(project, "local", "other"))
	require.NoError(t, err)
}

func TestCloudRunRuntimeReplacementsAndRouteRelease(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	uc, _, cluster, _ := setupDataTestEnv(t)
	plan := corecrud.MustBuildResourcePlan[*v1.Service](v1.ServiceCRUDDescriptor())
	name := v1.NewServiceName("shop", "local", "web")
	space, err := ns.CloudRun.Name(name.Project)
	require.NoError(t, err)
	input, err := plan.PrepareCreate(&v1.Service{Template: &v1.RevisionTemplate{Container: &v1.Container{Image: proto.String("nginx:alpine")}}})
	require.NoError(t, err)
	created, err := uc.CreateService(ctx, name, input)
	require.NoError(t, err)
	patch, err := plan.PrepareUpdate(&v1.Service{
		Name: name.MustFormat(), Etag: created.GetEtag(),
		Ingress: v1.IngressTraffic_INGRESS_TRAFFIC_INTERNAL_ONLY.Enum(),
	}, &fieldmaskpb.FieldMask{Paths: []string{v1.ServiceUpdateFields.Ingress.String()}})
	require.NoError(t, err)
	cluster.mu.Lock()
	original := cluster.services[space][name.Service].DeepCopy()
	cluster.mu.Unlock()
	for _, replace := range []func(*servingv1.Service){
		func(s *servingv1.Service) { delete(s.Annotations, "plateau.dev/route-code") },
		func(s *servingv1.Service) { s.Annotations["plateau.dev/route-code"] = "wrongcode2" },
		func(s *servingv1.Service) { s.Annotations["plateau.dev/service-uid"] = "new-owner" },
		func(s *servingv1.Service) { delete(s.Labels, k8s.LabelManagedBy) },
	} {
		other := original.DeepCopy()
		replace(other)
		cluster.mu.Lock()
		cluster.services[space][name.Service] = other.DeepCopy()
		cluster.mu.Unlock()
		_, err = uc.GetService(ctx, name)
		require.ErrorIs(t, err, biz.ErrConflict)
		_, err = uc.UpdateService(ctx, name, patch)
		require.ErrorIs(t, err, biz.ErrConflict)
		require.ErrorIs(t, uc.DeleteService(ctx, name, "", true), biz.ErrConflict)
		cluster.mu.Lock()
		require.Equal(t, other, cluster.services[space][name.Service])
		cluster.mu.Unlock()
	}
	cluster.mu.Lock()
	cluster.services[space][name.Service] = original
	cluster.mu.Unlock()
	require.NoError(t, uc.DeleteService(ctx, name, "", false))
	replacement, err := uc.CreateService(ctx, name, input)
	require.NoError(t, err)
	require.NotEqual(t, created.GetUid(), replacement.GetUid())
	require.Equal(t, created.GetUri(), replacement.GetUri())
}
