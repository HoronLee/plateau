package service

import (
	"context"
	"errors"
	"net/http"
	"time"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	svrhttp "github.com/Servora-Kit/servora/transport/server/http"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// DeploymentService adapts plateau.devops.v1.DeploymentServiceServer to biz.DeploymentUsecase.
type DeploymentService struct {
	devopsv1.UnimplementedDeploymentServiceServer
	uc   *biz.DeploymentUsecase
	plan *corecrud.ResourcePlan[*devopsv1.Deployment]
}

// NewDeploymentService constructs DeploymentService with a precompiled AIP CRUD ResourcePlan.
func NewDeploymentService(uc *biz.DeploymentUsecase) *DeploymentService {
	return &DeploymentService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*devopsv1.Deployment](devopsv1.DeploymentCRUDDescriptor()),
	}
}

func (s *DeploymentService) ListDeployments(
	ctx context.Context,
	req *devopsv1.ListDeploymentsRequest,
) (*devopsv1.ListDeploymentsResponse, error) {
	parentName, err := devopsv1.ParseApplicationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if parentName.Project == "-" {
		return nil, devopsv1.ErrorDeploymentErrorReasonInvalidArgument("project segment must not be wildcard")
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/deployments",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
		OrderBy:    req.GetOrderBy(),
	})
	if err != nil {
		return nil, err
	}

	page, err := s.uc.ListDeployments(ctx, parentName, req.GetEnv(), query)
	if err != nil {
		return nil, deploymentError(ctx, err)
	}
	cleaned, err := s.plan.ToResponses(page.Items())
	if err != nil {
		return nil, deploymentError(ctx, err)
	}
	return &devopsv1.ListDeploymentsResponse{
		Deployments:   cleaned,
		NextPageToken: page.NextPageToken(),
	}, nil
}

func (s *DeploymentService) WatchDeploymentLogs(
	req *devopsv1.WatchDeploymentLogsRequest,
	stream devopsv1.DeploymentService_WatchDeploymentLogsServer,
) error {
	ctx, cancel := svrhttp.StreamContext(stream.Context())
	defer cancel()

	depName, err := devopsv1.ParseDeploymentName(req.GetName())
	if err != nil {
		return err
	}
	if depName.ContainsWildcard() {
		return devopsv1.ErrorDeploymentErrorReasonInvalidArgument("deployment name must not contain wildcards")
	}

	keepAlive := svrhttp.NewSSEKeepAlive(ctx, stream, time.Minute)
	err = s.uc.WatchDeploymentLogs(
		ctx,
		depName,
		req.GetPodName(),
		req.GetContainerName(),
		req.GetPrevious(),
		req.Follow,
		req.TailLines,
		keepAlive.Ping,
		stream.Send,
	)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil
		}
		return deploymentError(ctx, err)
	}
	return nil
}

func (s *DeploymentService) InspectDeploymentResource(
	ctx context.Context,
	req *devopsv1.InspectDeploymentResourceRequest,
) (*devopsv1.InspectDeploymentResourceResponse, error) {
	depName, err := devopsv1.ParseDeploymentName(req.GetName())
	if err != nil {
		return nil, err
	}
	if depName.ContainsWildcard() {
		return nil, devopsv1.ErrorDeploymentErrorReasonInvalidArgument("deployment name must not contain wildcards")
	}
	res, err := s.uc.InspectDeploymentResource(ctx, depName, biz.DeploymentResourceKey{
		Group:        req.GetGroup(),
		Kind:         req.GetKind(),
		ResourceName: req.GetResourceName(),
	})
	if err != nil {
		return nil, deploymentError(ctx, err)
	}
	return res, nil
}

func (s *DeploymentService) GetDeployment(
	ctx context.Context,
	req *devopsv1.GetDeploymentRequest,
) (*devopsv1.Deployment, error) {
	depName, err := devopsv1.ParseDeploymentName(req.GetName())
	if err != nil {
		return nil, err
	}
	if depName.ContainsWildcard() {
		return nil, devopsv1.ErrorDeploymentErrorReasonInvalidArgument("deployment name must not contain wildcards")
	}
	res, err := s.uc.GetDeployment(ctx, depName)
	if err != nil {
		return nil, deploymentError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func deploymentError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorDeploymentErrorReasonClusterUnavailable("target kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound), errors.Is(err, biz.ErrApplicationNotFound), errors.Is(err, biz.ErrEnvNotFound):
			return devopsv1.ErrorDeploymentErrorReasonNotFound("deployment or owned resource not found")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorDeploymentErrorReasonInvalidArgument("%s", err.Error())
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorDeploymentErrorReasonConflict("devops resource ownership conflict")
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
