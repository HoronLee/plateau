package biz_test

import (
	"context"
	"testing"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubArtifactPipeRepo struct {
	apps []*devopsv1.Application
}

func (s *stubArtifactPipeRepo) GetRepoConnContext(_ context.Context, _ devopsv1.RepoConnName) (*biz.RepoConnContext, error) {
	return nil, biz.ErrNotFound
}

func (s *stubArtifactPipeRepo) ListProjectRepoConnContexts(_ context.Context, _ string) ([]biz.RepoConnContext, error) {
	return nil, nil
}

func (s *stubArtifactPipeRepo) GetApplication(_ context.Context, name devopsv1.ApplicationName) (*devopsv1.Application, error) {
	want := name.MustFormat()
	for _, a := range s.apps {
		if a.GetName() == want {
			return a, nil
		}
	}
	return nil, biz.ErrNotFound
}

func (s *stubArtifactPipeRepo) ListProjectApplications(_ context.Context, _ string) ([]*devopsv1.Application, error) {
	return s.apps, nil
}

type stubArtifactRunRepo struct {
	runs []*devopsv1.PipelineRun
}

func (s *stubArtifactRunRepo) ListPipelineRuns(_ context.Context, _ string) (*biz.PipelineRunListOutput, error) {
	return &biz.PipelineRunListOutput{Items: s.runs}, nil
}

func (s *stubArtifactRunRepo) GetPipelineRun(_ context.Context, _ devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error) {
	return nil, biz.ErrNotFound
}

func (s *stubArtifactRunRepo) WatchPipelineRunLogs(_ context.Context, _ devopsv1.PipelineRunName, _ biz.PipelineRunLogQuery, _ func() error, _ func(*devopsv1.WatchPipelineRunLogsResponse) error) error {
	return nil
}

type stubOCIRegistry struct {
	host        string
	projectRepo []biz.RegistryRepoSummary
	repoImages  map[string][]biz.RegistryImage
	degraded    bool
}

func (s *stubOCIRegistry) IsBuiltInRepo(repo string) (string, bool) {
	return biz.ExtractBuiltInRepoPath(repo, s.host)
}

func (s *stubOCIRegistry) BuiltInRepoWebURL(repoPath string) string {
	return "https://" + s.host + "/image?name=" + repoPath
}

func (s *stubOCIRegistry) ListProjectRepos(_ context.Context, _ string) ([]biz.RegistryRepoSummary, bool) {
	if s.degraded {
		return nil, true
	}
	return s.projectRepo, false
}

func (s *stubOCIRegistry) ListRepoImages(_ context.Context, _ string, repoPath string) ([]biz.RegistryImage, bool) {
	if s.degraded {
		return nil, true
	}
	return s.repoImages[repoPath], false
}

func TestArtifactUsecase_DigestMergeRerunTagDriftAndIsolation(t *testing.T) {
	const (
		projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
		host      = "registry.plateau.localhost"
		digestNew = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		digestOld = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		digestExt = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
		digestMan = "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	)

	t1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)

	appAPI := &devopsv1.Application{
		Name:        devopsv1.NewApplicationName(projectID, "api").MustFormat(),
		DisplayName: proto.String("API 服务"),
		Source:      &devopsv1.SourceConfig{ConnRef: proto.String("main-repo")},
		Artifact:    &devopsv1.ArtifactConfig{Repo: proto.String(host + "/" + projectID + "/api")},
	}
	appExternal := &devopsv1.Application{
		Name:        devopsv1.NewApplicationName(projectID, "ext-app").MustFormat(),
		DisplayName: proto.String("外部镜像应用"),
		Source:      &devopsv1.SourceConfig{ConnRef: proto.String("ext-repo")},
		Artifact:    &devopsv1.ArtifactConfig{Repo: proto.String("ghcr.io/acme/ext-app")},
	}

	runs := []*devopsv1.PipelineRun{
		// Old build originally tagged :latest (now drifted to digestNew in Zot); must remain anchored to digestOld.
		{
			Uid:           "run-old",
			PipelineName:  "api-push",
			ApplicationId: "api",
			State:         devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			CommitSha:     "1111111",
			CommitTitle:   "feat: initial",
			ImageUrl:      host + "/" + projectID + "/api:latest",
			ImageDigest:   digestOld,
			CompleteTime:  timestamppb.New(t1),
		},
		// Two successful reruns producing identical digestNew.
		{
			Uid:           "run-new-1",
			PipelineName:  "api-push",
			ApplicationId: "api",
			State:         devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			CommitSha:     "2222222",
			CommitTitle:   "feat: v2",
			ImageUrl:      host + "/" + projectID + "/api:latest",
			ImageDigest:   digestNew,
			CompleteTime:  timestamppb.New(t2),
		},
		{
			Uid:           "run-new-2",
			PipelineName:  "api-push",
			ApplicationId: "api",
			State:         devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			CommitSha:     "2222222",
			CommitTitle:   "feat: v2",
			ImageUrl:      host + "/" + projectID + "/api:v2.0.0",
			ImageDigest:   digestNew,
			CompleteTime:  timestamppb.New(t3),
		},
		// Failed run must never attach an artifact even if stale fields existed.
		{
			Uid:           "run-failed",
			PipelineName:  "api-push",
			ApplicationId: "api",
			State:         devopsv1.PipelineRunState_PIPELINE_RUN_STATE_FAILED,
			ImageUrl:      host + "/" + projectID + "/api:broken",
			ImageDigest:   digestNew,
			CompleteTime:  timestamppb.New(t3.Add(time.Minute)),
		},
		// Buildcache reference must be ignored.
		{
			Uid:           "run-cache",
			PipelineName:  "api-push",
			ApplicationId: "api",
			State:         devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			ImageUrl:      host + "/" + projectID + "/buildcache/api:main",
			ImageDigest:   digestMan,
			CompleteTime:  timestamppb.New(t3),
		},
		// External registry run.
		{
			Uid:           "run-ext",
			PipelineName:  "ext-push",
			ApplicationId: "ext-app",
			State:         devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			CommitSha:     "3333333",
			ImageUrl:      "ghcr.io/acme/ext-app:v0.1.0",
			ImageDigest:   digestExt,
			CompleteTime:  timestamppb.New(t2),
		},
	}

	reg := &stubOCIRegistry{
		host: host,
		repoImages: map[string][]biz.RegistryImage{
			projectID + "/api": {
				{Digest: digestNew, Tags: []string{"latest", "v2.0.0"}, Platform: "linux/amd64", SizeBytes: 4096, PushTime: t3},
				{Digest: digestOld, Tags: []string{"v1.0.0"}, Platform: "linux/amd64", SizeBytes: 2048, PushTime: t1},
				// Manually pushed image with no CI runs.
				{Digest: digestMan, Tags: []string{"manual"}, Platform: "linux/arm64", SizeBytes: 1024, PushTime: t2},
			},
		},
		projectRepo: []biz.RegistryRepoSummary{
			{
				RepoPath:      projectID + "/api",
				FullRepo:      host + "/" + projectID + "/api",
				ShortPath:     "api",
				ArtifactCount: 3,
				LatestImage:   &biz.RegistryImage{Digest: digestNew, Tags: []string{"latest", "v2.0.0"}, Platform: "linux/amd64", SizeBytes: 4096, PushTime: t3},
			},
			// Unassociated built-in repo in Zot.
			{
				RepoPath:      projectID + "/tools/cli",
				FullRepo:      host + "/" + projectID + "/tools/cli",
				ShortPath:     "tools/cli",
				ArtifactCount: 1,
				LatestImage:   &biz.RegistryImage{Digest: digestMan, Tags: []string{"v1"}, PushTime: t1},
			},
		},
	}

	cfg, err := biz.NormalizeConfig(&conf.Devops{})
	require.NoError(t, err)
	uc, err := biz.NewArtifactUsecase(&stubArtifactPipeRepo{apps: []*devopsv1.Application{appAPI, appExternal}}, &stubArtifactRunRepo{runs: runs}, reg, cfg)
	require.NoError(t, err)

	plan := corecrud.MustBuildResourcePlan[*devopsv1.Artifact](devopsv1.ArtifactCRUDDescriptor())
	defaultQuery, err := plan.PrepareList(corecrud.ListInput{})
	require.NoError(t, err)

	// 1. Application-level built-in Zot aggregation.
	out, err := uc.ListArtifacts(t.Context(), devopsv1.NewApplicationName(projectID, "api"), "", defaultQuery)
	require.NoError(t, err)
	require.False(t, out.RegistryExternal)
	require.False(t, out.RegistryDegraded)
	require.Len(t, out.Page.Items(), 3)

	byDigest := map[string]*devopsv1.Artifact{}
	for _, a := range out.Page.Items() {
		byDigest[a.GetDigest()] = a
	}
	// Two reruns merged on digestNew, newest first; failed run excluded.
	require.Len(t, byDigest[digestNew].GetRuns(), 2)
	require.Equal(t, "run-new-2", byDigest[digestNew].GetRuns()[0].GetPipelineRunUid())
	require.Equal(t, "run-new-1", byDigest[digestNew].GetRuns()[1].GetPipelineRunUid())
	require.True(t, byDigest[digestNew].GetInRegistry())

	// Old build stays anchored to digestOld (retaining its historical build_tag "latest") even though Zot moved :latest.
	require.Len(t, byDigest[digestOld].GetRuns(), 1)
	require.Equal(t, "run-old", byDigest[digestOld].GetRuns()[0].GetPipelineRunUid())
	require.Equal(t, "latest", byDigest[digestOld].GetRuns()[0].GetBuildTag())
	require.Equal(t, []string{"v1.0.0"}, byDigest[digestOld].GetTags())

	// Manual push has zero runs and in_registry=true.
	require.Empty(t, byDigest[digestMan].GetRuns())
	require.True(t, byDigest[digestMan].GetInRegistry())

	// 2. External registry app degrades cleanly to CI build records.
	extOut, err := uc.ListArtifacts(t.Context(), devopsv1.NewApplicationName(projectID, "ext-app"), "", defaultQuery)
	require.NoError(t, err)
	require.True(t, extOut.RegistryExternal)
	require.Len(t, extOut.Page.Items(), 1)
	require.Equal(t, digestExt, extOut.Page.Items()[0].GetDigest())
	require.False(t, extOut.Page.Items()[0].GetInRegistry())
	require.Equal(t, []string{"v0.1.0"}, extOut.Page.Items()[0].GetTags())

	// 3. Project-level ListArtifactRepos includes app-bound built-in, external, and unassociated Zot repos.
	reposOut, err := uc.ListArtifactRepos(t.Context(), projectID, "")
	require.NoError(t, err)
	require.False(t, reposOut.RegistryDegraded)
	require.Len(t, reposOut.Items, 3)
	require.Equal(t, "api", reposOut.Items[0].GetApplicationId())
	require.Equal(t, int32(3), reposOut.Items[0].GetArtifactCount())
	require.Len(t, reposOut.Items[0].GetLatestArtifact().GetRuns(), 2)

	// 4. Degraded Zot still retains CI build records.
	reg.degraded = true
	degOut, err := uc.ListArtifacts(t.Context(), devopsv1.NewApplicationName(projectID, "api"), "", defaultQuery)
	require.NoError(t, err)
	require.True(t, degOut.RegistryDegraded)
	require.Len(t, degOut.Page.Items(), 2)
}
