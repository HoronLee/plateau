package service

import (
	"context"
	"errors"
	"net/http"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// PipelineRunService adapts plateau.devops.v1.PipelineRunServiceServer to biz.PipelineRunUsecase.
type PipelineRunService struct {
	devopsv1.UnimplementedPipelineRunServiceServer
	uc   *biz.PipelineRunUsecase
	plan *corecrud.ResourcePlan[*devopsv1.PipelineRun]
}

// NewPipelineRunService constructs PipelineRunService with a precompiled AIP CRUD ResourcePlan.
func NewPipelineRunService(uc *biz.PipelineRunUsecase) *PipelineRunService {
	return &PipelineRunService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*devopsv1.PipelineRun](devopsv1.PipelineRunCRUDDescriptor()),
	}
}

func (s *PipelineRunService) ListPipelineRuns(ctx context.Context, req *devopsv1.ListPipelineRunsRequest) (*devopsv1.ListPipelineRunsResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/pipelineRuns",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
		OrderBy:    req.GetOrderBy(),
	})
	if err != nil {
		return nil, err
	}

	out, err := s.uc.ListPipelineRuns(ctx, projName.Project, biz.PipelineRunFilter{
		ApplicationID: req.GetApplicationId(),
		RepoConnID:    req.GetRepoConnId(),
		PipelineName:  req.GetPipelineName(),
		State:         req.GetState(),
		EventType:     req.GetEventType(),
		TargetBranch:  req.GetTargetBranch(),
		CommitSHA:     req.GetCommitSha(),
	}, query)
	if err != nil {
		return nil, pipelineRunError(ctx, err)
	}
	return &devopsv1.ListPipelineRunsResponse{
		PipelineRuns:    out.Page.Items(),
		NextPageToken:   out.Page.NextPageToken(),
		ResultsDegraded: out.ResultsDegraded,
	}, nil
}

func (s *PipelineRunService) WatchPipelineRunLogs(
	req *devopsv1.WatchPipelineRunLogsRequest,
	stream devopsv1.PipelineRunService_WatchPipelineRunLogsServer,
) error {
	ctx, cancel := svrhttp.StreamContext(stream.Context())
	defer cancel()

	prName, err := devopsv1.ParsePipelineRunName(req.GetName())
	if err != nil {
		return err
	}
	if prName.ContainsWildcard() {
		return devopsv1.ErrorPipelineRunErrorReasonInvalidArgument("pipelineRun name must not contain wildcards")
	}

	var tailLines int32
	if req.TailLines != nil {
		tailLines = *req.TailLines
	}

	keepAlive := svrhttp.NewSSEKeepAlive(ctx, stream, time.Minute)
	err = s.uc.WatchPipelineRunLogs(ctx, prName, biz.PipelineRunLogQuery{
		TaskName:  req.GetTaskName(),
		StepName:  req.GetStepName(),
		Follow:    req.Follow,
		TailLines: tailLines,
	}, keepAlive.Ping, stream.Send)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil
		}
		return pipelineRunError(ctx, err)
	}
	return nil
}

func (s *PipelineRunService) GetPipelineRun(ctx context.Context, req *devopsv1.GetPipelineRunRequest) (*devopsv1.PipelineRun, error) {
	prName, err := devopsv1.ParsePipelineRunName(req.GetName())
	if err != nil {
		return nil, err
	}
	if prName.ContainsWildcard() {
		return nil, devopsv1.ErrorPipelineRunErrorReasonInvalidArgument("pipelineRun name must not contain wildcards")
	}
	res, err := s.uc.GetPipelineRun(ctx, prName)
	if err != nil {
		return nil, pipelineRunError(ctx, err)
	}
	return res, nil
}

func pipelineRunError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorPipelineRunErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorPipelineRunErrorReasonNotFound("pipeline run not found")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorPipelineRunErrorReasonInvalidArgument("%s", err.Error())
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorPipelineRunErrorReasonConflict("devops resource ownership conflict")
		case errors.Is(err, biz.ErrResultsUnavailable):
			return devopsv1.ErrorPipelineRunErrorReasonResultsUnavailable("pipeline results are temporarily unavailable")
		case errors.Is(err, biz.ErrClusterUnavailable):
			return unavailable
		}
		if se != nil && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden) {
			return se
		}
		if se != nil && se.Code == http.StatusBadRequest {
			return nil
		}
		return kerrors.InternalServer("INTERNAL", "internal server error")
	})
}
