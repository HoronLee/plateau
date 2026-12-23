package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	devopsv1 "github.com/HoronLee/plateau/api/gen/go/plateau/devops/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// ApplicationService adapts plateau.devops.v1.ApplicationServiceServer to biz.ApplicationUsecase.
type ApplicationService struct {
	devopsv1.UnimplementedApplicationServiceServer
	uc   *biz.ApplicationUsecase
	plan *corecrud.ResourcePlan[*devopsv1.Application]
}

// NewApplicationService constructs ApplicationService with a precompiled CRUD ResourcePlan.
func NewApplicationService(uc *biz.ApplicationUsecase) (*ApplicationService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops application service: usecase is nil")
	}
	return &ApplicationService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*devopsv1.Application](devopsv1.ApplicationCRUDDescriptor()),
	}, nil
}

func (s *ApplicationService) CreateApplication(ctx context.Context, req *devopsv1.CreateApplicationRequest) (*devopsv1.Application, error) {
	if req.GetApplication() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "application is required")
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if err := biz.ValidateResourceID(req.GetApplicationId(), "application"); err != nil {
		return nil, applicationError(ctx, err)
	}
	appName := devopsv1.NewApplicationName(projName.Project, req.GetApplicationId())
	if err := appName.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetApplication())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateApplication(ctx, appName, prepared)
	if err != nil {
		return nil, applicationError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *ApplicationService) GetApplication(ctx context.Context, req *devopsv1.GetApplicationRequest) (*devopsv1.Application, error) {
	appName, err := devopsv1.ParseApplicationName(req.GetName())
	if err != nil {
		return nil, err
	}
	app, err := s.uc.GetApplication(ctx, appName)
	if err != nil {
		return nil, applicationError(ctx, err)
	}
	return s.plan.ToResponse(app)
}

func (s *ApplicationService) ListApplications(ctx context.Context, req *devopsv1.ListApplicationsRequest) (*devopsv1.ListApplicationsResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/applications",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
	})
	if err != nil {
		return nil, err
	}
	page, err := s.uc.ListApplications(ctx, projName.Project, query)
	if err != nil {
		return nil, applicationError(ctx, err)
	}
	items, err := s.plan.ToResponses(page.Items())
	if err != nil {
		return nil, err
	}
	return &devopsv1.ListApplicationsResponse{
		Applications:  items,
		NextPageToken: page.NextPageToken(),
	}, nil
}

func (s *ApplicationService) UpdateApplication(ctx context.Context, req *devopsv1.UpdateApplicationRequest) (*devopsv1.Application, error) {
	if req.GetApplication() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "application is required")
	}
	appName, err := devopsv1.ParseApplicationName(req.GetApplication().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetApplication(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateApplication(ctx, appName, prepared)
	if err != nil {
		return nil, applicationError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *ApplicationService) DeleteApplication(ctx context.Context, req *devopsv1.DeleteApplicationRequest) (*emptypb.Empty, error) {
	appName, err := devopsv1.ParseApplicationName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteApplication(ctx, appName, req.GetEtag(), req.GetAllowMissing(), req.GetCascadeDeleteWorkloads()); err != nil {
		return nil, applicationError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func applicationError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorApplicationErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorApplicationErrorReasonNotFound("application not found")
		case errors.Is(err, biz.ErrLocationNotFound):
			return devopsv1.ErrorApplicationErrorReasonLocationNotFound("%s", err.Error())
		case errors.Is(err, biz.ErrConnectionNotFound):
			return devopsv1.ErrorApplicationErrorReasonConnectionNotFound("%s", err.Error())
		case errors.Is(err, biz.ErrAlreadyExists):
			return devopsv1.ErrorApplicationErrorReasonAlreadyExists("application already exists")
		case errors.Is(err, biz.ErrEtagMismatch):
			return devopsv1.ErrorApplicationErrorReasonEtagMismatch("application etag mismatch")
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorApplicationErrorReasonConflict("application resource conflict")
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorApplicationErrorReasonInvalidSpec("%s", err.Error())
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
