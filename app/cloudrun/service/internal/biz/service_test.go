package biz_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeServiceRepo struct {
	mu                     sync.Mutex
	locations              map[string]bool
	catalog                map[string]*cloudrunv1.Service
	runtime                map[string]*cloudrunv1.Service
	deployErr              error
	deleteRuntimeErr       error
	getRuntimeErr          error
	updateCatalogFailTimes int
	lastUpdatePlan         biz.ServiceUpdatePlan
	cleanedUp              []string
}

func newFakeServiceRepo(locs ...string) *fakeServiceRepo {
	m := make(map[string]bool, len(locs))
	for _, l := range locs {
		m[l] = true
	}
	return &fakeServiceRepo{
		locations: m,
		catalog:   make(map[string]*cloudrunv1.Service),
		runtime:   make(map[string]*cloudrunv1.Service),
	}
}

func (f *fakeServiceRepo) HasLocation(locationID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.locations[locationID]
}

func (f *fakeServiceRepo) CreateCatalog(_ context.Context, name cloudrunv1.ServiceName, spec *cloudrunv1.Service) (*cloudrunv1.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := name.MustFormat()
	if _, exists := f.catalog[key]; exists {
		return nil, biz.ErrAlreadyExists
	}
	now := timestamppb.New(time.Now().UTC())
	row := &cloudrunv1.Service{
		Name:        key,
		Uid:         spec.GetUid(),
		DisplayName: spec.DisplayName,
		Description: spec.Description,
		Etag:        spec.GetEtag(),
		CreateTime:  now,
		UpdateTime:  now,
	}
	f.catalog[key] = row
	return proto.CloneOf(row), nil
}

func (f *fakeServiceRepo) GetCatalog(_ context.Context, name cloudrunv1.ServiceName) (*cloudrunv1.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.catalog[name.MustFormat()]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.CloneOf(row), nil
}

func (f *fakeServiceRepo) UpdateCatalog(_ context.Context, uid, displayName string, description *string, newEtag string) (*cloudrunv1.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updateCatalogFailTimes > 0 {
		f.updateCatalogFailTimes--
		return nil, errors.New("transient database write error")
	}
	for _, row := range f.catalog {
		if row.GetUid() == uid {
			row.DisplayName = &displayName
			row.Description = description
			row.Etag = newEtag
			row.UpdateTime = timestamppb.New(time.Now().UTC())
			return proto.CloneOf(row), nil
		}
	}
	return nil, biz.ErrNotFound
}

func (f *fakeServiceRepo) DeleteCatalog(_ context.Context, uid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, row := range f.catalog {
		if row.GetUid() == uid {
			delete(f.catalog, key)
			return nil
		}
	}
	return biz.ErrNotFound
}

func (f *fakeServiceRepo) ListServices(_ context.Context, _ locationv1.LocationName, query corecrud.ListQuery) (corecrud.ListResult[*cloudrunv1.Service], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	items := make([]*cloudrunv1.Service, 0, len(f.runtime))
	for _, svc := range f.runtime {
		items = append(items, proto.CloneOf(svc))
	}
	return corecrud.NewListResult(query, items, "", nil)
}

func (f *fakeServiceRepo) DeployRuntime(_ context.Context, name cloudrunv1.ServiceName, catalog, spec *cloudrunv1.Service) (*cloudrunv1.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deployErr != nil {
		return nil, f.deployErr
	}
	merged := proto.CloneOf(spec)
	merged.Name = name.MustFormat()
	merged.Uid = catalog.GetUid()
	merged.Etag = catalog.GetEtag()
	merged.CreateTime = catalog.GetCreateTime()
	merged.UpdateTime = catalog.GetUpdateTime()
	merged.HasRegistryAuth = spec.GetRegistryAuth() != nil
	merged.RegistryAuth = nil
	f.runtime[name.MustFormat()] = merged
	return proto.CloneOf(merged), nil
}

func (f *fakeServiceRepo) GetRuntime(_ context.Context, name cloudrunv1.ServiceName, catalog *cloudrunv1.Service) (*cloudrunv1.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getRuntimeErr != nil {
		return nil, f.getRuntimeErr
	}
	rt, ok := f.runtime[name.MustFormat()]
	if !ok {
		return nil, biz.ErrNotFound
	}
	out := proto.CloneOf(rt)
	out.Etag = catalog.GetEtag()
	out.DisplayName = catalog.DisplayName
	out.Description = catalog.Description
	return out, nil
}

func (f *fakeServiceRepo) UpdateRuntime(_ context.Context, name cloudrunv1.ServiceName, current *cloudrunv1.Service, plan biz.ServiceUpdatePlan) (*cloudrunv1.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUpdatePlan = plan
	rt, ok := f.runtime[name.MustFormat()]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if plan.IngressUpdated {
		rt.Ingress = &plan.Ingress
	}
	if plan.RegistryUpdated {
		rt.HasRegistryAuth = plan.RegistryAuth != nil
	}
	if plan.TemplateUpdated {
		rt.Template = proto.CloneOf(plan.Template)
	}
	if plan.TrafficUpdated {
		rt.Traffic = plan.Traffic
	}
	rt.Etag = current.GetEtag()
	return proto.CloneOf(rt), nil
}

func (f *fakeServiceRepo) DeleteRuntime(_ context.Context, name cloudrunv1.ServiceName, uid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteRuntimeErr != nil {
		return f.deleteRuntimeErr
	}
	if runtime := f.runtime[name.MustFormat()]; runtime != nil && runtime.GetUid() != uid {
		return biz.ErrConflict
	}
	f.cleanedUp = append(f.cleanedUp, name.MustFormat())
	delete(f.runtime, name.MustFormat())
	return nil
}

func (f *fakeServiceRepo) ListServiceEvents(context.Context, cloudrunv1.ServiceName, string, biz.EventListQuery) (biz.EventPage, error) {
	return biz.EventPage{Events: []*cloudrunv1.ServiceEvent{{Reason: "Created"}}}, nil
}

type fakeRevisionRepo struct {
	lastOpts biz.LogWatchQuery
}

func (f *fakeRevisionRepo) GetRevision(_ context.Context, name cloudrunv1.RevisionName, _ string) (*cloudrunv1.Revision, error) {
	return &cloudrunv1.Revision{Name: name.MustFormat()}, nil
}

func (f *fakeRevisionRepo) ListRevisions(_ context.Context, parent cloudrunv1.ServiceName, _ string, _ int, _ string) ([]*cloudrunv1.Revision, string, error) {
	return []*cloudrunv1.Revision{{Name: cloudrunv1.NewRevisionName(parent.Project, parent.Location, parent.Service, parent.Service+"-00001").MustFormat()}}, "", nil
}

func (f *fakeRevisionRepo) ListRevisionLogs(context.Context, cloudrunv1.RevisionName, string, biz.LogListQuery) (biz.LogPage, error) {
	return biz.LogPage{Entries: []*cloudrunv1.LogEntry{{Message: "ready"}}}, nil
}

func (f *fakeRevisionRepo) WatchRevisionLogs(_ context.Context, _ cloudrunv1.RevisionName, _ string, opts biz.LogWatchQuery, _ func() error, send func(*cloudrunv1.LogEntry) error) error {
	f.lastOpts = opts
	return send(&cloudrunv1.LogEntry{PodUid: "pod-1", PodName: "pod-1", Message: "ready"})
}

func TestServiceUsecaseDefaultsValidationRollbackAndHardDelete(t *testing.T) {
	t.Parallel()

	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	repo := newFakeServiceRepo("local")
	uc, err := biz.NewServiceUsecase(repo, nil)
	require.NoError(t, err)
	ctx := context.Background()

	svcName := cloudrunv1.NewServiceName("proj-1", "local", "hello-api")

	// 1. Minimal CreateService with only image fills all platform defaults.
	img := "ghcr.io/acme/hello:v1"
	prepared, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{
				Image: &img,
			},
		},
	})
	require.NoError(t, err)

	created, err := uc.CreateService(ctx, svcName, prepared)
	require.NoError(t, err)
	require.Equal(t, cloudrunv1.IngressTraffic_INGRESS_TRAFFIC_ALL, created.GetIngress())
	require.Equal(t, int32(0), created.GetTemplate().GetMinInstanceCount())
	require.Equal(t, int32(10), created.GetTemplate().GetMaxInstanceCount())
	require.Equal(t, int32(80), created.GetTemplate().GetMaxInstanceRequestConcurrency())
	require.Equal(t, int32(300), created.GetTemplate().GetTimeoutSeconds())
	require.Equal(t, "0.5", created.GetTemplate().GetContainer().GetCpu())
	require.Equal(t, "512Mi", created.GetTemplate().GetContainer().GetMemory())
	require.Equal(t, int32(8080), created.GetTemplate().GetContainer().GetContainerPort())
	require.Equal(t, cloudrunv1.ContainerPortProtocol_CONTAINER_PORT_PROTOCOL_HTTP1, created.GetTemplate().GetContainer().GetProtocol())
	require.Len(t, created.GetTraffic(), 1)
	require.True(t, created.GetTraffic()[0].GetLatestRevision())
	require.Equal(t, int32(100), created.GetTraffic()[0].GetPercent())

	// 2. Partial UpdateService on traffic only must not mark template updated.
	revRef := "hello-api-00001"
	pct100 := int32(100)
	pct0 := int32(0)
	tagCanary := "canary"
	updTraffic, err := plan.PrepareUpdate(&cloudrunv1.Service{
		Name: svcName.MustFormat(),
		Etag: created.GetEtag(),
		Traffic: []*cloudrunv1.TrafficTarget{
			{Target: &cloudrunv1.TrafficTarget_Revision{Revision: revRef}, Percent: &pct100},
			{Target: &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true}, Percent: &pct0, Tag: &tagCanary},
		},
	}, &fieldmaskpb.FieldMask{Paths: []string{"traffic"}})
	require.NoError(t, err)

	updated, err := uc.UpdateService(ctx, svcName, updTraffic)
	require.NoError(t, err)
	require.False(t, repo.lastUpdatePlan.TemplateUpdated)
	require.True(t, repo.lastUpdatePlan.TrafficUpdated)
	require.NotEqual(t, created.GetEtag(), updated.GetEtag())

	// 3. Stale ETag on DeleteService is rejected with ErrEtagMismatch.
	err = uc.DeleteService(ctx, svcName, "W/\"stale\"", false)
	require.ErrorIs(t, err, biz.ErrEtagMismatch)

	// 4. Cluster unavailable during DeleteService returns 503 ErrClusterUnavailable and retains PG catalog row for retry.
	repo.deleteRuntimeErr = biz.ErrClusterUnavailable
	err = uc.DeleteService(ctx, svcName, updated.GetEtag(), false)
	require.ErrorIs(t, err, biz.ErrClusterUnavailable)
	_, err = repo.GetCatalog(ctx, svcName)
	require.NoError(t, err)

	// 5. Healthy DeleteService hard-deletes and immediately releases service_id; allow_missing=true is idempotent.
	repo.deleteRuntimeErr = nil
	require.NoError(t, uc.DeleteService(ctx, svcName, updated.GetEtag(), false))
	require.NoError(t, uc.DeleteService(ctx, svcName, "", true))
	require.ErrorIs(t, uc.DeleteService(ctx, svcName, "", false), biz.ErrNotFound)

	// 6. Remote deploy failure on CreateService synchronously rolls back the PG catalog row so same service_id can retry.
	repo.deployErr = biz.ErrClusterUnavailable
	_, err = uc.CreateService(ctx, svcName, prepared)
	require.ErrorIs(t, err, biz.ErrClusterUnavailable)
	_, err = repo.GetCatalog(ctx, svcName)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.Contains(t, repo.cleanedUp, svcName.MustFormat())

	repo.deployErr = nil
	recreated, err := uc.CreateService(ctx, svcName, prepared)
	require.NoError(t, err)
	require.NotEmpty(t, recreated.GetUid())

	// 7. Transient UpdateCatalog failure after UpdateRuntime succeeds is retried once under detached context.
	repo.updateCatalogFailTimes = 1
	updDesc, err := plan.PrepareUpdate(&cloudrunv1.Service{
		Name:        svcName.MustFormat(),
		Etag:        recreated.GetEtag(),
		Description: proto.String("recovered after transient catalog glitch"),
		Traffic: []*cloudrunv1.TrafficTarget{
			{Target: &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true}, Percent: proto.Int32(100)},
		},
	}, &fieldmaskpb.FieldMask{Paths: []string{"description", "traffic"}})
	require.NoError(t, err)
	recoveredUpd, err := uc.UpdateService(ctx, svcName, updDesc)
	require.NoError(t, err)
	require.Equal(t, "recovered after transient catalog glitch", recoveredUpd.GetDescription())

	orphanGuardName := cloudrunv1.NewServiceName("proj-1", "local", "orphan-guard")
	repo.deployErr = biz.ErrQuotaExceeded
	repo.deleteRuntimeErr = biz.ErrClusterUnavailable
	_, err = uc.CreateService(ctx, orphanGuardName, prepared)
	require.ErrorIs(t, err, biz.ErrQuotaExceeded)
	_, err = repo.GetCatalog(ctx, orphanGuardName)
	require.NoError(t, err)

	foreignConflictName := cloudrunv1.NewServiceName("proj-1", "local", "foreign-conflict")
	repo.deployErr = biz.ErrConflict
	repo.deleteRuntimeErr = biz.ErrConflict
	_, err = uc.CreateService(ctx, foreignConflictName, prepared)
	require.ErrorIs(t, err, biz.ErrConflict)
	_, err = repo.GetCatalog(ctx, foreignConflictName)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

func TestServiceUsecaseSpecGuardrails(t *testing.T) {
	t.Parallel()

	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	repo := newFakeServiceRepo("local")
	uc, err := biz.NewServiceUsecase(repo, nil)
	require.NoError(t, err)
	ctx := context.Background()

	img := "ghcr.io/acme/app:v1"
	validPrepared, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{Image: &img},
		},
	})
	require.NoError(t, err)

	// Disabled / unknown location returns ErrLocationNotFound.
	_, err = uc.CreateService(ctx, cloudrunv1.NewServiceName("proj-1", "eu-unknown1", "svc"), validPrepared)
	require.ErrorIs(t, err, biz.ErrLocationNotFound)

	// DNS length and character rules on service_id.
	for _, badID := range []string{
		"1starts-with-digit",
		"-starts-with-dash",
		"UpperCase",
		"blue--api",
		"blue---api",
		"abcdefghijklmnopqrstuvwxyz12345", // 31 chars > 30
	} {
		_, err = uc.CreateService(ctx, cloudrunv1.NewServiceName("proj-1", "local", badID), validPrepared)
		require.ErrorIs(t, err, biz.ErrInvalidSpec, "service_id=%q", badID)
	}
	for _, tag := range []string{"blue--v2", "blue---v2", "abcdefghijklmnop"} {
		input, err := plan.PrepareCreate(&cloudrunv1.Service{
			Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: &img}},
			Traffic:  []*cloudrunv1.TrafficTarget{{Target: &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true}, Percent: proto.Int32(100), Tag: &tag}},
		})
		require.NoError(t, err)
		_, err = uc.CreateService(ctx, cloudrunv1.NewServiceName("proj-1", "local", "api"), input)
		require.ErrorIs(t, err, biz.ErrInvalidSpec, "tag=%q", tag)
	}

	// Millicore equivalence ("500m" valid) vs out-of-range CPU, memory, scaling, reserved env, and traffic sum.
	cpu500m := "500m"
	okPrepared, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{Image: &img, Cpu: &cpu500m},
		},
	})
	require.NoError(t, err)
	_, err = uc.CreateService(ctx, cloudrunv1.NewServiceName("proj-1", "local", "milli-ok"), okPrepared)
	require.NoError(t, err)

	badCPU := "50m"
	badMem := "16Gi"
	min5 := int32(5)
	max2 := int32(2)
	max0 := int32(0)
	pct90 := int32(90)
	longTag := " sixteencharstag1"

	cases := []struct {
		name string
		svc  *cloudrunv1.Service
	}{
		{
			name: "cpu below 0.1 core",
			svc:  &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: &img, Cpu: &badCPU}}},
		},
		{
			name: "memory above 8Gi",
			svc:  &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: &img, Memory: &badMem}}},
		},
		{
			name: "max_instance_count less than min_instance_count",
			svc:  &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{MinInstanceCount: &min5, MaxInstanceCount: &max2, Container: &cloudrunv1.Container{Image: &img}}},
		},
		{
			name: "max_instance_count zero unbounded forbidden",
			svc:  &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{MaxInstanceCount: &max0, Container: &cloudrunv1.Container{Image: &img}}},
		},
		{
			name: "reserved PORT env var",
			svc: &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{
				Image: &img,
				Env:   []*cloudrunv1.EnvVar{{Name: "PORT", ValueSource: &cloudrunv1.EnvVar_Value{Value: "9090"}}},
			}}},
		},
		{
			name: "retain_secret rejected on CreateService",
			svc: &cloudrunv1.Service{Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{
				Image: &img,
				Env:   []*cloudrunv1.EnvVar{{Name: "API_KEY", ValueSource: &cloudrunv1.EnvVar_RetainSecret{RetainSecret: true}}},
			}}},
		},
		{
			name: "traffic sum not equal to 100",
			svc: &cloudrunv1.Service{
				Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: &img}},
				Traffic:  []*cloudrunv1.TrafficTarget{{Target: &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true}, Percent: &pct90}},
			},
		},
		{
			name: "traffic tag invalid or over 15 chars",
			svc: &cloudrunv1.Service{
				Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: &img}},
				Traffic: []*cloudrunv1.TrafficTarget{{
					Target:  &cloudrunv1.TrafficTarget_LatestRevision{LatestRevision: true},
					Percent: proto.Int32(100),
					Tag:     &longTag,
				}},
			},
		},
		{
			name: "traffic revision belonging to different service",
			svc: &cloudrunv1.Service{
				Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: &img}},
				Traffic: []*cloudrunv1.TrafficTarget{{
					Target:  &cloudrunv1.TrafficTarget_Revision{Revision: "other-svc-00001"},
					Percent: proto.Int32(100),
				}},
			},
		},
	}

	for _, tc := range cases {
		prep, prepErr := plan.PrepareCreate(tc.svc)
		require.NoError(t, prepErr, tc.name)
		_, createErr := uc.CreateService(ctx, cloudrunv1.NewServiceName("proj-1", "local", "guard-test"), prep)
		require.True(t, errors.Is(createErr, biz.ErrInvalidSpec), "%s: got %v", tc.name, createErr)
	}
}

func TestRevisionUsecaseLogOptionsAndOwnership(t *testing.T) {
	t.Parallel()

	sRepo := newFakeServiceRepo("local")
	rRepo := &fakeRevisionRepo{}
	svcUC, err := biz.NewServiceUsecase(sRepo, nil)
	require.NoError(t, err)
	revUC, err := biz.NewRevisionUsecase(sRepo, rRepo)
	require.NoError(t, err)

	ctx := context.Background()
	revName := cloudrunv1.NewRevisionName("proj-1", "local", "hello", "hello-00001")

	// Missing parent service in PG catalog rejects GetRevision and WatchRevisionLogs with ErrNotFound.
	_, err = revUC.GetRevision(ctx, revName)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = revUC.ListRevisionLogs(ctx, revName, biz.LogListQuery{})
	require.ErrorIs(t, err, biz.ErrNotFound)

	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	prep, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{Container: &cloudrunv1.Container{Image: proto.String("nginx:alpine")}},
	})
	require.NoError(t, err)
	_, err = svcUC.CreateService(ctx, revName.ServiceName(), prep)
	require.NoError(t, err)

	// Default log watch options: tail_lines=100, follow=true, previous=false.
	var received []*cloudrunv1.LogEntry
	err = revUC.WatchRevisionLogs(ctx, revName, biz.LogWatchQuery{PodUID: "  pod-1  ", Follow: true}, nil, func(entry *cloudrunv1.LogEntry) error {
		received = append(received, entry)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, received, 1)
	require.Equal(t, "pod-1", rRepo.lastOpts.PodUID)
	require.Equal(t, int32(100), rRepo.lastOpts.TailLines)
	require.True(t, rRepo.lastOpts.Follow)
	require.False(t, rRepo.lastOpts.Previous)

	now := time.Now().UTC()
	for _, req := range []biz.LogWatchQuery{
		{TailLines: 5000},
		{TailLines: -1},
		{Since: 86401 * time.Second},
		{Previous: true, Follow: true},
		{Since: 10 * time.Second, StartTime: now},
		{StartTime: now, EndTime: time.Unix(0, 0)},
	} {
		require.ErrorIs(t, revUC.WatchRevisionLogs(ctx, revName, req, nil, nil), biz.ErrInvalidSpec)
	}
}

func TestServiceUsecaseCustomConfigOverridesAndValidation(t *testing.T) {
	t.Parallel()

	repo := newFakeServiceRepo("local")

	// Inconsistent bounds (default_max_instance_count > max_instance_count_limit) fail fast at startup.
	_, err := biz.NewServiceUsecase(repo, &conf.Cloudrun{
		DefaultMaxInstanceCount: proto.Int32(50),
		MaxInstanceCountLimit:   proto.Int32(20),
	})
	require.Error(t, err)

	// Custom upper limits allow 8 vCPU / 16Gi / 200 instances without code changes.
	uc, err := biz.NewServiceUsecase(repo, &conf.Cloudrun{
		DefaultCpuMilli:         proto.Int32(1000),
		MaxCpuMilli:             proto.Int32(8000),
		DefaultMemory:           proto.String("1Gi"),
		MaxMemory:               proto.String("16Gi"),
		DefaultMaxInstanceCount: proto.Int32(25),
		MaxInstanceCountLimit:   proto.Int32(200),
	})
	require.NoError(t, err)

	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	prep, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{
			MaxInstanceCount: proto.Int32(150),
			Container: &cloudrunv1.Container{
				Image:  proto.String("ghcr.io/acme/high-scale:v1"),
				Cpu:    proto.String("6"),
				Memory: proto.String("12Gi"),
			},
		},
	})
	require.NoError(t, err)

	created, err := uc.CreateService(context.Background(), cloudrunv1.NewServiceName("proj-1", "local", "high-scale"), prep)
	require.NoError(t, err)
	require.Equal(t, "6", created.GetTemplate().GetContainer().GetCpu())
	require.Equal(t, "12Gi", created.GetTemplate().GetContainer().GetMemory())
	require.Equal(t, int32(150), created.GetTemplate().GetMaxInstanceCount())
}

func TestServiceUsecasePartialTemplateAndProbeUpdates(t *testing.T) {
	t.Parallel()

	plan := corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor())
	repo := newFakeServiceRepo("local")
	uc, err := biz.NewServiceUsecase(repo, nil)
	require.NoError(t, err)
	ctx := context.Background()
	svcName := cloudrunv1.NewServiceName("proj-1", "local", "probe-svc")

	prepCreate, err := plan.PrepareCreate(&cloudrunv1.Service{
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{
				Image:         proto.String("ghcr.io/acme/probe:v1"),
				ContainerPort: proto.Int32(9090),
				Env: []*cloudrunv1.EnvVar{
					{Name: "API_SECRET", ValueSource: &cloudrunv1.EnvVar_SecretValue{SecretValue: "s3cr3t"}},
				},
				StartupProbe: &cloudrunv1.Probe{
					PeriodSeconds: proto.Int32(5),
					ProbeType: &cloudrunv1.Probe_TcpSocket{
						TcpSocket: &cloudrunv1.TCPSocketAction{Port: proto.Int32(9090)},
					},
				},
				LivenessProbe: &cloudrunv1.Probe{
					InitialDelaySeconds: proto.Int32(10),
					ProbeType: &cloudrunv1.Probe_HttpGet{
						HttpGet: &cloudrunv1.HTTPGetAction{Path: proto.String("/healthz")},
					},
				},
			},
		},
	})
	require.NoError(t, err)
	created, err := uc.CreateService(ctx, svcName, prepCreate)
	require.NoError(t, err)

	// Simulate stored runtime masking the secret env item with has_secret=true and empty value_source.
	repo.mu.Lock()
	repo.runtime[svcName.MustFormat()].Template.Container.Env[0] = &cloudrunv1.EnvVar{Name: "API_SECRET", HasSecret: true}
	repo.mu.Unlock()

	// 1. Update only cpu and startup_probe.period_seconds: secret env retains secret, tcp_socket preserved.
	updCPU, err := plan.PrepareUpdate(&cloudrunv1.Service{
		Name: svcName.MustFormat(),
		Etag: created.GetEtag(),
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{
				Cpu: proto.String("1"),
				StartupProbe: &cloudrunv1.Probe{
					PeriodSeconds: proto.Int32(15),
				},
			},
		},
	}, &fieldmaskpb.FieldMask{Paths: []string{
		cloudrunv1.ServiceUpdateFields.TemplateContainerCpu.String(),
		cloudrunv1.ServiceUpdateFields.TemplateContainerStartupProbePeriodSeconds.String(),
	}})
	require.NoError(t, err)
	afterCPU, err := uc.UpdateService(ctx, svcName, updCPU)
	require.NoError(t, err)
	require.Equal(t, "1", afterCPU.GetTemplate().GetContainer().GetCpu())
	require.Equal(t, int32(15), afterCPU.GetTemplate().GetContainer().GetStartupProbe().GetPeriodSeconds())
	require.NotNil(t, afterCPU.GetTemplate().GetContainer().GetStartupProbe().GetTcpSocket())
	require.Equal(t, int32(9090), afterCPU.GetTemplate().GetContainer().GetStartupProbe().GetTcpSocket().GetPort())
	require.True(t, repo.lastUpdatePlan.Template.GetContainer().GetEnv()[0].GetRetainSecret())

	// 2. Switch startup_probe from tcp_socket to empty http_get (relying on default path/port) and clear liveness_probe.
	updProbe, err := plan.PrepareUpdate(&cloudrunv1.Service{
		Name: svcName.MustFormat(),
		Etag: afterCPU.GetEtag(),
		Template: &cloudrunv1.RevisionTemplate{
			Container: &cloudrunv1.Container{
				StartupProbe: &cloudrunv1.Probe{
					ProbeType: &cloudrunv1.Probe_HttpGet{HttpGet: &cloudrunv1.HTTPGetAction{}},
				},
				LivenessProbe: nil,
			},
		},
	}, &fieldmaskpb.FieldMask{Paths: []string{
		cloudrunv1.ServiceUpdateFields.TemplateContainerStartupProbe.String(),
		cloudrunv1.ServiceUpdateFields.TemplateContainerLivenessProbe.String(),
	}})
	require.NoError(t, err)
	afterProbe, err := uc.UpdateService(ctx, svcName, updProbe)
	require.NoError(t, err)
	require.Nil(t, afterProbe.GetTemplate().GetContainer().GetStartupProbe().GetTcpSocket())
	require.NotNil(t, afterProbe.GetTemplate().GetContainer().GetStartupProbe().GetHttpGet())
	require.Equal(t, "/", afterProbe.GetTemplate().GetContainer().GetStartupProbe().GetHttpGet().GetPath())
	require.Equal(t, int32(9090), afterProbe.GetTemplate().GetContainer().GetStartupProbe().GetHttpGet().GetPort())
	require.Nil(t, afterProbe.GetTemplate().GetContainer().GetLivenessProbe())
}
