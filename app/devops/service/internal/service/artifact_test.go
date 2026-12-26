package service_test

import (
	"context"
	"testing"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type svcStubPipeRepo struct {
	apps []*devopsv1.Application
}

func (s *svcStubPipeRepo) GetRepoConnContext(_ context.Context, _ devopsv1.RepoConnName) (*biz.RepoConnContext, error) {
	return nil, biz.ErrNotFound
}
func (s *svcStubPipeRepo) ListProjectRepoConnContexts(_ context.Context, _ string) ([]biz.RepoConnContext, error) {
	return nil, nil
}
func (s *svcStubPipeRepo) GetApplication(_ context.Context, name devopsv1.ApplicationName) (*devopsv1.Application, error) {
	for _, a := range s.apps {
		if a.GetName() == name.MustFormat() {
			return a, nil
		}
	}
	return nil, biz.ErrNotFound
}
func (s *svcStubPipeRepo) ListProjectApplications(_ context.Context, _ string) ([]*devopsv1.Application, error) {
	return s.apps, nil
}

type svcStubRunRepo struct {
	runs []*devopsv1.PipelineRun
}

func (s *svcStubRunRepo) ListPipelineRuns(_ context.Context, _ string) (*biz.PipelineRunListOutput, error) {
	return &biz.PipelineRunListOutput{Items: s.runs}, nil
}
func (s *svcStubRunRepo) GetPipelineRun(_ context.Context, _ devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error) {
	return nil, biz.ErrNotFound
}
func (s *svcStubRunRepo) WatchPipelineRunLogs(_ context.Context, _ devopsv1.PipelineRunName, _ biz.PipelineRunLogQuery, _ func() error, _ func(*devopsv1.WatchPipelineRunLogsResponse) error) error {
	return nil
}

type svcStubRegistry struct{}

func (s *svcStubRegistry) IsBuiltInRepo(repo string) (string, bool) {
	return biz.ExtractBuiltInRepoPath(repo, "registry.plateau.localhost")
}
func (s *svcStubRegistry) BuiltInRepoWebURL(repoPath string) string {
	return "https://registry.plateau.localhost/image?name=" + repoPath
}
func (s *svcStubRegistry) ListProjectRepos(_ context.Context, _ string) ([]biz.RegistryRepoSummary, bool) {
	return nil, false
}
func (s *svcStubRegistry) ListRepoImages(_ context.Context, _ string, _ string) ([]biz.RegistryImage, bool) {
	return nil, false
}

func TestArtifactService_PaginationAndErrors(t *testing.T) {
	const (
		projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
		d1        = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		d2        = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	)
	t1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	apps := []*devopsv1.Application{
		{
			Name:     devopsv1.NewApplicationName(projectID, "api").MustFormat(),
			Source:   &devopsv1.SourceConfig{ConnRef: proto.String("repo")},
			Artifact: &devopsv1.ArtifactConfig{Repo: proto.String("ghcr.io/acme/api")},
		},
		{
			Name:     devopsv1.NewApplicationName(projectID, "web").MustFormat(),
			Source:   &devopsv1.SourceConfig{ConnRef: proto.String("repo")},
			Artifact: &devopsv1.ArtifactConfig{Repo: proto.String("ghcr.io/acme/web")},
		},
	}
	runs := []*devopsv1.PipelineRun{
		{
			Uid: "r1", ApplicationId: "api", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			ImageUrl: "ghcr.io/acme/api:v1", ImageDigest: d1, CompleteTime: timestamppb.New(t1),
		},
		{
			Uid: "r2", ApplicationId: "api", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
			ImageUrl: "ghcr.io/acme/api:v2", ImageDigest: d2, CompleteTime: timestamppb.New(t2),
		},
	}

	cfg, err := biz.NormalizeConfig(&conf.Devops{})
	require.NoError(t, err)
	uc, err := biz.NewArtifactUsecase(&svcStubPipeRepo{apps: apps}, &svcStubRunRepo{runs: runs}, &svcStubRegistry{}, cfg)
	require.NoError(t, err)
	svc, err := service.NewArtifactService(uc)
	require.NoError(t, err)

	// Paginate ListArtifacts (default push_time desc -> d2 then d1).
	p1, err := svc.ListArtifacts(t.Context(), &devopsv1.ListArtifactsRequest{
		Parent:   "projects/" + projectID + "/applications/api",
		PageSize: 1,
	})
	require.NoError(t, err)
	require.Len(t, p1.GetArtifacts(), 1)
	require.Equal(t, d2, p1.GetArtifacts()[0].GetDigest())
	require.NotEmpty(t, p1.GetNextPageToken())

	p2, err := svc.ListArtifacts(t.Context(), &devopsv1.ListArtifactsRequest{
		Parent:    "projects/" + projectID + "/applications/api",
		PageSize:  1,
		PageToken: p1.GetNextPageToken(),
	})
	require.NoError(t, err)
	require.Len(t, p2.GetArtifacts(), 1)
	require.Equal(t, d1, p2.GetArtifacts()[0].GetDigest())
	require.Empty(t, p2.GetNextPageToken())

	// Paginate ListArtifactRepos.
	rp1, err := svc.ListArtifactRepos(t.Context(), &devopsv1.ListArtifactReposRequest{
		Parent:   "projects/" + projectID,
		PageSize: 1,
	})
	require.NoError(t, err)
	require.Len(t, rp1.GetRepos(), 1)
	require.Equal(t, "api", rp1.GetRepos()[0].GetApplicationId())
	require.NotEmpty(t, rp1.GetNextPageToken())

	rp2, err := svc.ListArtifactRepos(t.Context(), &devopsv1.ListArtifactReposRequest{
		Parent:    "projects/" + projectID,
		PageSize:  1,
		PageToken: rp1.GetNextPageToken(),
	})
	require.NoError(t, err)
	require.Len(t, rp2.GetRepos(), 1)
	require.Equal(t, "web", rp2.GetRepos()[0].GetApplicationId())
	require.Empty(t, rp2.GetNextPageToken())

	// Missing application returns APPLICATION_NOT_FOUND.
	_, err = svc.ListArtifacts(t.Context(), &devopsv1.ListArtifactsRequest{
		Parent: "projects/" + projectID + "/applications/missing",
	})
	require.True(t, devopsv1.IsArtifactErrorReasonApplicationNotFound(err))
}
