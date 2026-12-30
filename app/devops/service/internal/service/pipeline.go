package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// PipelineService adapts plateau.devops.v1.PipelineServiceServer to biz.PipelineUsecase.
type PipelineService struct {
	devopsv1.UnimplementedPipelineServiceServer
	uc         *biz.PipelineUsecase
	plan       *corecrud.ResourcePlan[*devopsv1.Pipeline]
	listFields *slicecrud.ListFields[*devopsv1.Pipeline]
}

// NewPipelineService constructs PipelineService with precompiled AIP CRUD list rules.
func NewPipelineService(uc *biz.PipelineUsecase) (*PipelineService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops pipeline service: usecase is nil")
	}
	listFields, err := slicecrud.NewListFields[*devopsv1.Pipeline](
		slicecrud.Bind(devopsv1.PipelineFields.PipelineId, func(p *devopsv1.Pipeline) string {
			return p.GetPipelineId()
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.PipelineFields.PipelineName, func(p *devopsv1.Pipeline) string {
			return p.GetPipelineName()
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.PipelineFields.RepoConnId, func(p *devopsv1.Pipeline) string {
			return p.GetRepoConnId()
		}).Filter().Order(),
		slicecrud.Bind(devopsv1.PipelineFields.FilePath, func(p *devopsv1.Pipeline) string {
			return p.GetFilePath()
		}).Filter(),
		slicecrud.Bind(devopsv1.PipelineFields.SharedAcrossRepo, func(p *devopsv1.Pipeline) bool {
			return p.GetSharedAcrossRepo()
		}).Filter(),
		slicecrud.DefaultOrder[*devopsv1.Pipeline](devopsv1.PipelineFields.PipelineName, corecrud.OrderAscending),
		slicecrud.CursorKey("name", corecrud.OrderAscending, func(p *devopsv1.Pipeline) string {
			return p.GetName()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("devops pipeline service: build list fields: %w", err)
	}
	return &PipelineService{
		uc:         uc,
		plan:       corecrud.MustBuildResourcePlan[*devopsv1.Pipeline](devopsv1.PipelineCRUDDescriptor()),
		listFields: listFields,
	}, nil
}

func (s *PipelineService) ListPipelines(ctx context.Context, req *devopsv1.ListPipelinesRequest) (*devopsv1.ListPipelinesResponse, error) {
	parentName, err := devopsv1.ParseRepoConnName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/pipelines",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
	})
	if err != nil {
		return nil, err
	}

	out, err := s.uc.ListPipelines(ctx, parentName, req.GetApplicationId(), req.GetRef(), req.GetIncludeRawYaml())
	if err != nil {
		return nil, pipelineError(ctx, err)
	}

	fingerprint := strings.Join([]string{
		"devops.pipelines.v1",
		parentName.Project,
		parentName.RepoConn,
		strings.TrimSpace(req.GetApplicationId()),
		strings.TrimSpace(req.GetRef()),
	}, "|")
	page, err := slicecrud.List(out.Pipelines, query, s.listFields, []byte(fingerprint))
	if err != nil {
		return nil, pipelineError(ctx, err)
	}
	return &devopsv1.ListPipelinesResponse{
		Pipelines:     page.Items(),
		NextPageToken: page.NextPageToken(),
		RepoRefs:      out.RepoRefs,
	}, nil
}

func (s *PipelineService) GetPipeline(ctx context.Context, req *devopsv1.GetPipelineRequest) (*devopsv1.Pipeline, error) {
	pipelineName, err := devopsv1.ParsePipelineName(req.GetName())
	if err != nil {
		return nil, err
	}
	if pipelineName.ContainsWildcard() {
		return nil, devopsv1.ErrorPipelineErrorReasonInvalidArgument("pipeline name must not contain wildcards")
	}
	res, err := s.uc.GetPipeline(ctx, pipelineName, req.GetRef())
	if err != nil {
		return nil, pipelineError(ctx, err)
	}
	return res, nil
}

func (s *PipelineService) GetStarterPipeline(ctx context.Context, req *devopsv1.GetStarterPipelineRequest) (*devopsv1.StarterPipeline, error) {
	appName, err := devopsv1.ParseApplicationName(req.GetApplication())
	if err != nil {
		return nil, err
	}
	if appName.ContainsWildcard() {
		return nil, devopsv1.ErrorPipelineErrorReasonInvalidArgument("application name must not contain wildcards")
	}
	res, err := s.uc.GetStarterPipeline(ctx, appName, req.GetPreset())
	if err != nil {
		return nil, pipelineError(ctx, err)
	}
	return res, nil
}

func pipelineError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorPipelineErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrApplicationNotFound):
			return devopsv1.ErrorPipelineErrorReasonApplicationNotFound("%s", err.Error())
		case errors.Is(err, biz.ErrConnNotFound):
			return devopsv1.ErrorPipelineErrorReasonRepoConnNotFound("%s", err.Error())
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorPipelineErrorReasonNotFound("pipeline definition not found")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorPipelineErrorReasonInvalidArgument("%s", err.Error())
		case errors.Is(err, biz.ErrGitProviderUnsupported):
			return devopsv1.ErrorPipelineErrorReasonGitProviderUnsupported("%s", err.Error())
		case errors.Is(err, biz.ErrGitAuthFailed):
			return devopsv1.ErrorPipelineErrorReasonGitAuthFailed("%s", biz.GitUpstreamDetail(err))
		case errors.Is(err, biz.ErrGitUpstreamUnavailable):
			return devopsv1.ErrorPipelineErrorReasonGitUpstreamUnavailable("%s", biz.GitUpstreamDetail(err))
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorPipelineErrorReasonConflict("devops resource ownership conflict")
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
