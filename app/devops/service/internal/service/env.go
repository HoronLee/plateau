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

// EnvService adapts plateau.devops.v1.EnvServiceServer to biz.EnvUsecase.
type EnvService struct {
	devopsv1.UnimplementedEnvServiceServer
	uc   *biz.EnvUsecase
	plan *corecrud.ResourcePlan[*devopsv1.Env]
}

// NewEnvService constructs EnvService with a precompiled CRUD ResourcePlan.
func NewEnvService(uc *biz.EnvUsecase) (*EnvService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops env service: usecase is nil")
	}
	return &EnvService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*devopsv1.Env](devopsv1.EnvCRUDDescriptor()),
	}, nil
}

func (s *EnvService) CreateEnv(ctx context.Context, req *devopsv1.CreateEnvRequest) (*devopsv1.Env, error) {
	if req.GetEnv() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "env is required")
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if err := biz.ValidateResourceID(req.GetEnvId(), "env"); err != nil {
		return nil, envError(ctx, err)
	}
	envName := devopsv1.NewEnvName(projName.Project, req.GetEnvId())
	if err := envName.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetEnv())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateEnv(ctx, envName, prepared)
	if err != nil {
		return nil, envError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *EnvService) GetEnv(ctx context.Context, req *devopsv1.GetEnvRequest) (*devopsv1.Env, error) {
	envName, err := devopsv1.ParseEnvName(req.GetName())
	if err != nil {
		return nil, err
	}
	env, err := s.uc.GetEnv(ctx, envName)
	if err != nil {
		return nil, envError(ctx, err)
	}
	return s.plan.ToResponse(env)
}

func (s *EnvService) ListEnvs(ctx context.Context, req *devopsv1.ListEnvsRequest) (*devopsv1.ListEnvsResponse, error) {
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: req.GetParent() + "/envs",
		PageSize:   req.GetPageSize(),
		PageToken:  req.GetPageToken(),
		Filter:     req.GetFilter(),
		OrderBy:    req.GetOrderBy(),
	})
	if err != nil {
		return nil, err
	}
	page, err := s.uc.ListEnvs(ctx, projName.Project, query)
	if err != nil {
		return nil, envError(ctx, err)
	}
	items, err := s.plan.ToResponses(page.Items())
	if err != nil {
		return nil, err
	}
	return &devopsv1.ListEnvsResponse{
		Envs:          items,
		NextPageToken: page.NextPageToken(),
	}, nil
}

func (s *EnvService) UpdateEnv(ctx context.Context, req *devopsv1.UpdateEnvRequest) (*devopsv1.Env, error) {
	if req.GetEnv() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "env is required")
	}
	envName, err := devopsv1.ParseEnvName(req.GetEnv().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetEnv(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateEnv(ctx, envName, prepared)
	if err != nil {
		return nil, envError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *EnvService) DeleteEnv(ctx context.Context, req *devopsv1.DeleteEnvRequest) (*emptypb.Empty, error) {
	envName, err := devopsv1.ParseEnvName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteEnv(ctx, envName, req.GetEtag(), req.GetAllowMissing()); err != nil {
		return nil, envError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func envError(ctx context.Context, err error) error {
	unavailable := devopsv1.ErrorEnvErrorReasonClusterUnavailable("devops kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound):
			return devopsv1.ErrorEnvErrorReasonNotFound("env not found")
		case errors.Is(err, biz.ErrLocationNotFound):
			return devopsv1.ErrorEnvErrorReasonLocationNotFound("%s", err.Error())
		case errors.Is(err, biz.ErrAlreadyExists):
			return devopsv1.ErrorEnvErrorReasonAlreadyExists("env already exists")
		case errors.Is(err, biz.ErrEtagMismatch):
			return devopsv1.ErrorEnvErrorReasonEtagMismatch("env etag mismatch")
		case errors.Is(err, biz.ErrConflict):
			return devopsv1.ErrorEnvErrorReasonConflict("env resource conflict")
		case errors.Is(err, biz.ErrInUse):
			return devopsv1.ErrorEnvErrorReasonInUse("%s", err.Error())
		case errors.Is(err, biz.ErrInvalidSpec):
			return devopsv1.ErrorEnvErrorReasonInvalidSpec("%s", err.Error())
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
