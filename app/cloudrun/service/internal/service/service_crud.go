package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	cloudrunv1 "github.com/HoronLee/plateau/api/gen/go/plateau/cloudrun/v1"
	locationv1 "github.com/HoronLee/plateau/api/gen/go/plateau/location/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"go.einride.tech/aip/resourcename"
	"google.golang.org/protobuf/types/known/emptypb"
)

// ServiceService adapts plateau.cloudrun.v1.ServiceServiceServer to biz.ServiceUsecase.
type ServiceService struct {
	cloudrunv1.UnimplementedServiceServiceServer
	uc   *biz.ServiceUsecase
	plan *corecrud.ResourcePlan[*cloudrunv1.Service]
}

// NewServiceService constructs ServiceService with a precompiled CRUD ResourcePlan.
func NewServiceService(uc *biz.ServiceUsecase) (*ServiceService, error) {
	if uc == nil {
		return nil, fmt.Errorf("cloudrun service handler: usecase is nil")
	}
	return &ServiceService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*cloudrunv1.Service](cloudrunv1.ServiceCRUDDescriptor()),
	}, nil
}

func (s *ServiceService) CreateService(ctx context.Context, req *cloudrunv1.CreateServiceRequest) (*cloudrunv1.Service, error) {
	if req.GetService() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "service is required")
	}
	locName, err := locationv1.ParseLocationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if locName.ContainsWildcard() {
		return nil, corecrud.InvalidResourceName("parent", "parent location must not contain wildcard '-'")
	}
	if err := biz.ValidateServiceID(req.GetServiceId()); err != nil {
		return nil, serviceError(ctx, err)
	}
	svcName := cloudrunv1.NewServiceName(locName.Project, locName.Location, req.GetServiceId())
	if err := svcName.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetService())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateService(ctx, svcName, prepared)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *ServiceService) GetService(ctx context.Context, req *cloudrunv1.GetServiceRequest) (*cloudrunv1.Service, error) {
	svcName, err := parseConcreteServiceName("name", req.GetName())
	if err != nil {
		return nil, err
	}
	svc, err := s.uc.GetService(ctx, svcName)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	return s.plan.ToResponse(svc)
}

func (s *ServiceService) ListServices(ctx context.Context, req *cloudrunv1.ListServicesRequest) (*cloudrunv1.ListServicesResponse, error) {
	locName, err := locationv1.ParseLocationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	if locName.Project == resourcename.Wildcard {
		return nil, corecrud.InvalidResourceName("parent", "project segment must not be wildcard '-'")
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   locName.MustFormat() + "/services",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Skip:         req.GetSkip(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListServices(ctx, locName, query)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &cloudrunv1.ListServicesResponse{
		Services:      items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *ServiceService) UpdateService(ctx context.Context, req *cloudrunv1.UpdateServiceRequest) (*cloudrunv1.Service, error) {
	if req.GetService() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "service is required")
	}
	svcName, err := parseConcreteServiceName("service.name", req.GetService().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetService(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateService(ctx, svcName, prepared)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *ServiceService) DeleteService(ctx context.Context, req *cloudrunv1.DeleteServiceRequest) (*emptypb.Empty, error) {
	svcName, err := parseConcreteServiceName("name", req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteService(ctx, svcName, req.GetEtag(), req.GetAllowMissing()); err != nil {
		return nil, serviceError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *ServiceService) ListServiceEvents(ctx context.Context, req *cloudrunv1.ListServiceEventsRequest) (*cloudrunv1.ListServiceEventsResponse, error) {
	svcName, err := parseConcreteServiceName("parent", req.GetParent())
	if err != nil {
		return nil, err
	}
	events, err := s.uc.ListServiceEvents(ctx, svcName)
	if err != nil {
		return nil, serviceError(ctx, err)
	}
	return &cloudrunv1.ListServiceEventsResponse{Events: events}, nil
}

func parseConcreteServiceName(field, raw string) (cloudrunv1.ServiceName, error) {
	name, err := cloudrunv1.ParseServiceName(raw)
	if err != nil {
		return cloudrunv1.ServiceName{}, err
	}
	if name.ContainsWildcard() {
		return cloudrunv1.ServiceName{}, corecrud.InvalidResourceName(field, "service resource name must not contain wildcard '-'")
	}
	return name, nil
}

func serviceError(ctx context.Context, err error) error {
	unavailable := cloudrunv1.ErrorServiceErrorReasonClusterUnavailable("regional kubernetes cluster is temporarily unavailable")
	return terrors.Map(ctx, err, unavailable, func(err error, se *kerrors.Error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound):
			return cloudrunv1.ErrorServiceErrorReasonNotFound("cloudrun service not found")
		case errors.Is(err, biz.ErrLocationNotFound):
			return cloudrunv1.ErrorServiceErrorReasonLocationNotFound("cloudrun location not found")
		case errors.Is(err, biz.ErrRevisionNotFound):
			return cloudrunv1.ErrorServiceErrorReasonRevisionNotFound("cloudrun revision not found")
		case errors.Is(err, biz.ErrAlreadyExists):
			return cloudrunv1.ErrorServiceErrorReasonAlreadyExists("cloudrun service already exists")
		case errors.Is(err, biz.ErrEtagMismatch):
			return cloudrunv1.ErrorServiceErrorReasonEtagMismatch("cloudrun service etag mismatch")
		case errors.Is(err, biz.ErrConflict):
			return cloudrunv1.ErrorServiceErrorReasonConflict("cloudrun resource conflict")
		case errors.Is(err, biz.ErrInvalidSpec):
			return cloudrunv1.ErrorServiceErrorReasonInvalidSpec("%s", err.Error())
		case errors.Is(err, biz.ErrQuotaExceeded):
			return cloudrunv1.ErrorServiceErrorReasonQuotaExceeded("regional cluster resource quota exceeded")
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
