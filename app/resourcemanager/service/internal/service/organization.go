package service

import (
	"context"
	"errors"
	"fmt"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// OrganizationService adapts plateau.resourcemanager.v1.OrganizationServiceServer to biz.OrganizationUsecase.
type OrganizationService struct {
	resourcemanagerv1.UnimplementedOrganizationServiceServer
	uc   *biz.OrganizationUsecase
	plan *corecrud.ResourcePlan[*resourcemanagerv1.Organization]
}

// NewOrganizationService constructs OrganizationService.
func NewOrganizationService(uc *biz.OrganizationUsecase) (*OrganizationService, error) {
	if uc == nil {
		return nil, fmt.Errorf("resourcemanager organization service: usecase is nil")
	}
	return &OrganizationService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*resourcemanagerv1.Organization](resourcemanagerv1.OrganizationCRUDDescriptor()),
	}, nil
}

func (s *OrganizationService) EnsurePersonalOrganization(ctx context.Context, req *resourcemanagerv1.EnsurePersonalOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	org, err := s.uc.EnsurePersonalOrganization(ctx, actor, req.GetDisplayName())
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(org)
}

func (s *OrganizationService) CreateOrganization(ctx context.Context, req *resourcemanagerv1.CreateOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetOrganization() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "organization is required")
	}
	orgID, err := resolveResourceID(req.GetOrganizationId())
	if err != nil {
		return nil, err
	}
	name := resourcemanagerv1.NewOrganizationName(orgID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetOrganization())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateOrganization(ctx, actor, name, prepared)
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *OrganizationService) GetOrganization(ctx context.Context, req *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetName())
	if err != nil {
		return nil, err
	}
	org, err := s.uc.GetOrganization(ctx, actor, name)
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(org)
}

func (s *OrganizationService) ListOrganizations(ctx context.Context, req *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   "organizations",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListOrganizations(ctx, actor, query, req.GetShowDeleted())
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ListOrganizationsResponse{
		Organizations: items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *OrganizationService) UpdateOrganization(ctx context.Context, req *resourcemanagerv1.UpdateOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetOrganization() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "organization is required")
	}
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetOrganization().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetOrganization(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateOrganization(ctx, actor, name, prepared)
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *OrganizationService) DeleteOrganization(ctx context.Context, req *resourcemanagerv1.DeleteOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetName())
	if err != nil {
		return nil, err
	}
	deleted, err := s.uc.DeleteOrganization(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(deleted)
}

func (s *OrganizationService) UndeleteOrganization(ctx context.Context, req *resourcemanagerv1.UndeleteOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetName())
	if err != nil {
		return nil, err
	}
	restored, err := s.uc.UndeleteOrganization(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(restored)
}

func (s *OrganizationService) FreezeOrganization(ctx context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetName())
	if err != nil {
		return nil, err
	}
	frozen, err := s.uc.FreezeOrganization(ctx, actor, name, req.GetReason(), req.GetEtag())
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(frozen)
}

func (s *OrganizationService) UnfreezeOrganization(ctx context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetName())
	if err != nil {
		return nil, err
	}
	active, err := s.uc.UnfreezeOrganization(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, organizationError(ctx, err)
	}
	return s.plan.ToResponse(active)
}

func organizationError(ctx context.Context, err error) error {
	return mapDomainError(ctx, err, func(err error) *kerrors.Error {
		switch {
		case errors.Is(err, biz.ErrNotFound), errors.Is(err, biz.ErrOrganizationNotFound):
			return resourcemanagerv1.ErrorOrganizationErrorReasonNotFound("organization not found")
		case errors.Is(err, biz.ErrAlreadyExists):
			return resourcemanagerv1.ErrorOrganizationErrorReasonAlreadyExists("organization already exists")
		case errors.Is(err, biz.ErrSlugAlreadyExists):
			return resourcemanagerv1.ErrorOrganizationErrorReasonSlugAlreadyExists("organization slug already exists")
		case errors.Is(err, biz.ErrEtagMismatch):
			return resourcemanagerv1.ErrorOrganizationErrorReasonEtagMismatch("organization etag mismatch")
		case errors.Is(err, biz.ErrInvalidState):
			return resourcemanagerv1.ErrorOrganizationErrorReasonInvalidState("invalid organization state transition")
		case errors.Is(err, biz.ErrOrganizationFrozen):
			return resourcemanagerv1.ErrorOrganizationErrorReasonFrozen("organization is frozen")
		case errors.Is(err, biz.ErrPersonalImmutable):
			return resourcemanagerv1.ErrorOrganizationErrorReasonPersonalImmutable("personal organization cannot be deleted or modified this way")
		case errors.Is(err, biz.ErrHasActiveProjects):
			return resourcemanagerv1.ErrorOrganizationErrorReasonHasActiveProjects("organization still has active projects")
		case errors.Is(err, biz.ErrDownstreamUnavailable):
			return resourcemanagerv1.ErrorOrganizationErrorReasonDownstreamUnavailable("authorization service temporarily unavailable")
		default:
			return nil
		}
	})
}
