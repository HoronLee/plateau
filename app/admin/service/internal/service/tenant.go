package service

import (
	"context"
	"errors"
	"fmt"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/Servora-Kit/plateau/security/audit"
	terrors "github.com/Servora-Kit/plateau/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

var (
	_ adminv1.TenantServiceServer     = (*TenantService)(nil)
	_ adminv1.TenantServiceHTTPServer = (*TenantService)(nil)
)

// TenantService implements plateau.admin.v1.TenantServiceServer and HTTP handlers.
type TenantService struct {
	adminv1.UnimplementedTenantServiceServer
	uc *biz.TenantUsecase
}

// NewTenantService constructs TenantService backed by TenantUsecase.
func NewTenantService(uc *biz.TenantUsecase) (*TenantService, error) {
	if uc == nil {
		return nil, fmt.Errorf("admin tenant service: usecase is nil")
	}
	return &TenantService{uc: uc}, nil
}

func (s *TenantService) ListOrganizations(ctx context.Context, req *adminv1.ListOrganizationsRequest) (*adminv1.ListOrganizationsResponse, error) {
	resp, err := s.uc.ListOrganizations(ctx, &resourcemanagerv1.ListOrganizationsRequest{
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		ShowDeleted:  req.GetShowDeleted(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return &adminv1.ListOrganizationsResponse{
		Organizations: resp.GetOrganizations(),
		NextPageToken: resp.GetNextPageToken(),
		TotalSize:     resp.TotalSize,
	}, nil
}

func (s *TenantService) GetOrganization(ctx context.Context, req *adminv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	name, err := resourcemanagerv1.ParseOrganizationName(req.GetName())
	if err != nil {
		return nil, err
	}
	org, err := s.uc.GetOrganization(ctx, name)
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return org, nil
}

func (s *TenantService) FreezeOrganization(ctx context.Context, req *adminv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	name, err := parseAndAuditOrganizationName(ctx, req.GetName())
	if err != nil {
		return nil, err
	}
	org, err := s.uc.FreezeOrganization(ctx, name, req.GetReason(), req.GetEtag())
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return org, nil
}

func (s *TenantService) UnfreezeOrganization(ctx context.Context, req *adminv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	name, err := parseAndAuditOrganizationName(ctx, req.GetName())
	if err != nil {
		return nil, err
	}
	org, err := s.uc.UnfreezeOrganization(ctx, name, req.GetEtag())
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return org, nil
}

func (s *TenantService) ListProjects(ctx context.Context, req *adminv1.ListProjectsRequest) (*adminv1.ListProjectsResponse, error) {
	parent, err := resourcemanagerv1.ParseOrganizationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	resp, err := s.uc.ListProjects(ctx, &resourcemanagerv1.ListProjectsRequest{
		Parent:       parent.MustFormat(),
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		ShowDeleted:  req.GetShowDeleted(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return &adminv1.ListProjectsResponse{
		Projects:      resp.GetProjects(),
		NextPageToken: resp.GetNextPageToken(),
		TotalSize:     resp.TotalSize,
	}, nil
}

func (s *TenantService) GetProject(ctx context.Context, req *adminv1.GetProjectRequest) (*resourcemanagerv1.Project, error) {
	name, err := resourcemanagerv1.ParseProjectName(req.GetName())
	if err != nil {
		return nil, err
	}
	proj, err := s.uc.GetProject(ctx, name)
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return proj, nil
}

func (s *TenantService) ListOrganizationMembers(ctx context.Context, req *adminv1.ListOrganizationMembersRequest) (*adminv1.ListOrganizationMembersResponse, error) {
	parent, err := resourcemanagerv1.ParseOrganizationName(req.GetParent())
	if err != nil {
		return nil, err
	}
	resp, err := s.uc.ListOrganizationMembers(ctx, &resourcemanagerv1.ListOrganizationMembersRequest{
		Parent:       parent.MustFormat(),
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return &adminv1.ListOrganizationMembersResponse{
		OrganizationMembers: resp.GetOrganizationMembers(),
		NextPageToken:       resp.GetNextPageToken(),
		TotalSize:           resp.TotalSize,
	}, nil
}

func (s *TenantService) ListProjectMembers(ctx context.Context, req *adminv1.ListProjectMembersRequest) (*adminv1.ListProjectMembersResponse, error) {
	parent, err := resourcemanagerv1.ParseProjectName(req.GetParent())
	if err != nil {
		return nil, err
	}
	resp, err := s.uc.ListProjectMembers(ctx, &resourcemanagerv1.ListProjectMembersRequest{
		Parent:       parent.MustFormat(),
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, tenantError(ctx, err)
	}
	return &adminv1.ListProjectMembersResponse{
		ProjectMembers: resp.GetProjectMembers(),
		NextPageToken:  resp.GetNextPageToken(),
		TotalSize:      resp.TotalSize,
	}, nil
}

func parseAndAuditOrganizationName(ctx context.Context, raw string) (resourcemanagerv1.OrganizationName, error) {
	name, err := resourcemanagerv1.ParseOrganizationName(raw)
	if err != nil {
		return resourcemanagerv1.OrganizationName{}, err
	}
	audit.SetResource(ctx, resourcemanagerv1.OrganizationResourceType, name.MustFormat())
	return name, nil
}

func tenantError(ctx context.Context, err error) error {
	return terrors.Map(
		ctx,
		err,
		adminv1.ErrorAdminTenantErrorReasonDownstreamUnavailable("downstream resource manager service is temporarily unavailable"),
		func(err error, _ *kerrors.Error) *kerrors.Error {
			switch {
			case errors.Is(err, biz.ErrInvalidFreezeReason):
				return kerrors.BadRequest("INVALID_ARGUMENT", err.Error())
			case resourcemanagerv1.IsOrganizationErrorReasonNotFound(err),
				resourcemanagerv1.IsProjectErrorReasonOrganizationNotFound(err),
				resourcemanagerv1.IsMembershipErrorReasonOrganizationNotFound(err):
				return adminv1.ErrorAdminTenantErrorReasonOrganizationNotFound("organization not found")
			case resourcemanagerv1.IsProjectErrorReasonNotFound(err),
				resourcemanagerv1.IsMembershipErrorReasonProjectNotFound(err):
				return adminv1.ErrorAdminTenantErrorReasonProjectNotFound("project not found")
			case resourcemanagerv1.IsOrganizationErrorReasonInvalidState(err):
				return adminv1.ErrorAdminTenantErrorReasonInvalidState("organization lifecycle state does not allow this operation")
			case resourcemanagerv1.IsOrganizationErrorReasonEtagMismatch(err):
				return adminv1.ErrorAdminTenantErrorReasonEtagMismatch("organization etag does not match")
			default:
				return nil
			}
		},
	)
}
