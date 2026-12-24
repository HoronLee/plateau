package service_test

import (
	"context"
	"testing"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubPipelineRunRepo struct {
	items []*devopsv1.PipelineRun
}

func (s *stubPipelineRunRepo) ListPipelineRuns(context.Context, string) (*biz.PipelineRunListOutput, error) {
	return &biz.PipelineRunListOutput{Items: s.items}, nil
}

func (s *stubPipelineRunRepo) GetPipelineRun(context.Context, devopsv1.PipelineRunName) (*devopsv1.PipelineRun, error) {
	return s.items[0], nil
}

func TestPipelineRunServiceListFiltersAndOrders(t *testing.T) {
	const projectID = "01a2643d-51fe-7d22-b818-23bddb9903a8"
	base := time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)
	repo := &stubPipelineRunRepo{items: []*devopsv1.PipelineRun{
		{Uid: "a", ApplicationId: "api", TargetBranch: "main", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, CreateTime: timestamppb.New(base)},
		{Uid: "b", ApplicationId: "api", TargetBranch: "Main", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_FAILED, CreateTime: timestamppb.New(base.Add(time.Minute))},
		{Uid: "c", ApplicationId: "worker", State: devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED, CreateTime: timestamppb.New(base.Add(2 * time.Minute))},
	}}
	uc, err := biz.NewPipelineRunUsecase(repo)
	require.NoError(t, err)
	svc, err := service.NewPipelineRunService(uc)
	require.NoError(t, err)

	parent := "projects/" + projectID

	// Default order is create_time desc.
	all, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{Parent: parent})
	require.NoError(t, err)
	require.Len(t, all.GetPipelineRuns(), 3)
	require.Equal(t, "c", all.GetPipelineRuns()[0].GetUid())

	// First-class enum filter.
	succeeded, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent: parent,
		State:  devopsv1.PipelineRunState_PIPELINE_RUN_STATE_SUCCEEDED,
	})
	require.NoError(t, err)
	require.Len(t, succeeded.GetPipelineRuns(), 2)

	// Git refs differing only by case identify distinct branches.
	branch, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:       parent,
		TargetBranch: "Main",
	})
	require.NoError(t, err)
	require.Len(t, branch.GetPipelineRuns(), 1)
	require.Equal(t, "b", branch.GetPipelineRuns()[0].GetUid())
	fullRef, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:       parent,
		TargetBranch: "refs/heads/main",
	})
	require.NoError(t, err)
	require.Len(t, fullRef.GetPipelineRuns(), 1)
	require.Equal(t, "a", fullRef.GetPipelineRuns()[0].GetUid())

	// AIP-160 filter on enum combined with application filter.
	filtered, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:        parent,
		ApplicationId: "api",
		Filter:        `state = PIPELINE_RUN_STATE_FAILED`,
	})
	require.NoError(t, err)
	require.Len(t, filtered.GetPipelineRuns(), 1)
	require.Equal(t, "b", filtered.GetPipelineRuns()[0].GetUid())

	// Pagination keeps deterministic cursor.
	page1, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{Parent: parent, PageSize: 2})
	require.NoError(t, err)
	require.Len(t, page1.GetPipelineRuns(), 2)
	require.NotEmpty(t, page1.GetNextPageToken())
	page2, err := svc.ListPipelineRuns(t.Context(), &devopsv1.ListPipelineRunsRequest{
		Parent:    parent,
		PageSize:  2,
		PageToken: page1.GetNextPageToken(),
	})
	require.NoError(t, err)
	require.Len(t, page2.GetPipelineRuns(), 1)
	require.Equal(t, "a", page2.GetPipelineRuns()[0].GetUid())
}
