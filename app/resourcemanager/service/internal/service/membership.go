package service

import (
	"context"
	"errors"
	"fmt"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// MembershipService adapts plateau.resourcemanager.v1.MembershipServiceServer to biz.MembershipUsecase.
type MembershipService struct {
	resourcemanagerv1.UnimplementedMembershipServiceServer
	uc       *biz.MembershipUsecase
	orgPlan  *corecrud.ResourcePlan[*resourcemanagerv1.OrganizationMember]
	projPlan *corecrud.ResourcePlan[*resourcemanagerv1.ProjectMember]
}

// NewMembershipService constructs MembershipService.
func NewMembershipService(uc *biz.MembershipUsecase) (*MembershipService, error) {
	if uc == nil {
		return nil, fmt.Errorf("resourcemanager membership service: usecase is nil")
	}
	return &MembershipService{
		uc:       uc,
		orgPlan:  corecrud.MustBuildResourcePlan[*resourcemanagerv1.OrganizationMember](resourcemanagerv1.OrganizationMemberCRUDDescriptor()),
		projPlan: corecrud.MustBuildResourcePlan[*resourcemanagerv1.ProjectMember](resourcemanagerv1.ProjectMemberCRUDDescriptor()),
	}, nil
}

func (s *MembershipService) ListOrganizationMembers(ctx context.Context, req *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	orgName, err := resourcemanagerv1.ParseOrganizationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.orgPlan.PrepareList(corecrud.ListInput{
		Collection:   orgName.MustFormat() + "/members",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListOrganizationMembers(ctx, actor, orgName, query)
	if err != nil {
		return nil, membershipError(err)
	}
	items, err := s.orgPlan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ListOrganizationMembersResponse{
		OrganizationMembers: items,
		NextPageToken:       result.NextPageToken(),
		TotalSize:           result.TotalSizePtr(),
	}, nil
}

func (s *MembershipService) AddOrganizationMember(ctx context.Context, req *resourcemanagerv1.AddOrganizationMemberRequest) (*resourcemanagerv1.OrganizationMember, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetOrganizationMember() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "organization_member is required")
	}
	orgName, err := resourcemanagerv1.ParseOrganizationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	prepared, err := s.orgPlan.PrepareCreate(req.GetOrganizationMember())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.AddOrganizationMember(ctx, actor, orgName, prepared.Resource().GetUserId(), prepared.Resource().GetRole())
	if err != nil {
		return nil, membershipError(err)
	}
	return s.orgPlan.ToResponse(created)
}

func (s *MembershipService) UpdateOrganizationMember(ctx context.Context, req *resourcemanagerv1.UpdateOrganizationMemberRequest) (*resourcemanagerv1.OrganizationMember, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetOrganizationMember() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "organization_member is required")
	}
	name, err := resourcemanagerv1.ParseOrganizationMemberName(req.GetOrganizationMember().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.orgPlan.PrepareUpdate(req.GetOrganizationMember(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	if !prepared.Has(resourcemanagerv1.OrganizationMemberUpdateFields.Role) {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "role must be included in update")
	}
	updated, err := s.uc.UpdateOrganizationMember(ctx, actor, name, prepared.Resource().GetRole())
	if err != nil {
		return nil, membershipError(err)
	}
	return s.orgPlan.ToResponse(updated)
}

func (s *MembershipService) RemoveOrganizationMember(ctx context.Context, req *resourcemanagerv1.RemoveOrganizationMemberRequest) (*emptypb.Empty, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseOrganizationMemberName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.RemoveOrganizationMember(ctx, actor, name); err != nil {
		return nil, membershipError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *MembershipService) ListProjectMembers(ctx context.Context, req *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	query, err := s.projPlan.PrepareList(corecrud.ListInput{
		Collection:   projName.MustFormat() + "/members",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListProjectMembers(ctx, actor, projName, query)
	if err != nil {
		return nil, membershipError(err)
	}
	items, err := s.projPlan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &resourcemanagerv1.ListProjectMembersResponse{
		ProjectMembers: items,
		NextPageToken:  result.NextPageToken(),
		TotalSize:      result.TotalSizePtr(),
	}, nil
}

func (s *MembershipService) AddProjectMember(ctx context.Context, req *resourcemanagerv1.AddProjectMemberRequest) (*resourcemanagerv1.ProjectMember, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetProjectMember() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "project_member is required")
	}
	projName, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	prepared, err := s.projPlan.PrepareCreate(req.GetProjectMember())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.AddProjectMember(ctx, actor, projName, prepared.Resource().GetUserId(), prepared.Resource().GetRole())
	if err != nil {
		return nil, membershipError(err)
	}
	return s.projPlan.ToResponse(created)
}

func (s *MembershipService) UpdateProjectMember(ctx context.Context, req *resourcemanagerv1.UpdateProjectMemberRequest) (*resourcemanagerv1.ProjectMember, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetProjectMember() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "project_member is required")
	}
	name, err := resourcemanagerv1.ParseProjectMemberName(req.GetProjectMember().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.projPlan.PrepareUpdate(req.GetProjectMember(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	if !prepared.Has(resourcemanagerv1.ProjectMemberUpdateFields.Role) {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "role must be included in update")
	}
	updated, err := s.uc.UpdateProjectMember(ctx, actor, name, prepared.Resource().GetRole())
	if err != nil {
		return nil, membershipError(err)
	}
	return s.projPlan.ToResponse(updated)
}

func (s *MembershipService) RemoveProjectMember(ctx context.Context, req *resourcemanagerv1.RemoveProjectMemberRequest) (*emptypb.Empty, error) {
	actor, err := requireActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := resourcemanagerv1.ParseProjectMemberName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.RemoveProjectMember(ctx, actor, name); err != nil {
		return nil, membershipError(err)
	}
	return &emptypb.Empty{}, nil
}

func membershipError(err error) error {
	if mapped := passThroughError(err); mapped != nil {
		return mapped
	}
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return resourcemanagerv1.ErrorMembershipErrorReasonNotFound("membership not found")
	case errors.Is(err, biz.ErrOrganizationNotFound):
		return resourcemanagerv1.ErrorMembershipErrorReasonOrganizationNotFound("organization not found")
	case errors.Is(err, biz.ErrProjectNotFound):
		return resourcemanagerv1.ErrorMembershipErrorReasonProjectNotFound("project not found")
	case errors.Is(err, biz.ErrAlreadyExists):
		return resourcemanagerv1.ErrorMembershipErrorReasonAlreadyExists("member already exists")
	case errors.Is(err, biz.ErrOrganizationFrozen):
		return resourcemanagerv1.ErrorMembershipErrorReasonOrganizationFrozen("organization is frozen")
	case errors.Is(err, biz.ErrPersonalImmutable):
		return resourcemanagerv1.ErrorMembershipErrorReasonPersonalOrganizationImmutable("personal organization does not support team memberships")
	case errors.Is(err, biz.ErrLastOwnerProtected):
		return resourcemanagerv1.ErrorMembershipErrorReasonLastOwnerProtected("organization must retain at least one owner")
	case errors.Is(err, biz.ErrNotOrganizationMember):
		return resourcemanagerv1.ErrorMembershipErrorReasonNotOrganizationMember("user must be a member of the parent organization first")
	case errors.Is(err, biz.ErrOwnerRoleRestricted):
		return resourcemanagerv1.ErrorMembershipErrorReasonOwnerRoleRestricted("only organization owners can grant or modify owner roles")
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return resourcemanagerv1.ErrorMembershipErrorReasonDownstreamUnavailable("authorization service temporarily unavailable")
	default:
		return kerrors.InternalServer("INTERNAL", "internal server error").WithCause(err)
	}
}
