package biz

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
)

const maxFreezeReasonRunes = 500

// TenantRepo abstracts downstream resourcemanager.service gRPC operations.
type TenantRepo interface {
	ListOrganizations(ctx context.Context, req *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error)
	GetOrganization(ctx context.Context, req *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error)
	FreezeOrganization(ctx context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error)
	UnfreezeOrganization(ctx context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error)
	ListProjects(ctx context.Context, req *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error)
	GetProject(ctx context.Context, req *resourcemanagerv1.GetProjectRequest) (*resourcemanagerv1.Project, error)
	ListOrganizationMembers(ctx context.Context, req *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error)
	ListProjectMembers(ctx context.Context, req *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error)
}

// TenantUsecase orchestrates platform-operator tenant inspection and organization freeze controls.
type TenantUsecase struct {
	repo TenantRepo
}

// NewTenantUsecase constructs TenantUsecase backed by TenantRepo.
func NewTenantUsecase(repo TenantRepo) (*TenantUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("admin tenant usecase: repo is nil")
	}
	return &TenantUsecase{repo: repo}, nil
}

// ListOrganizations retrieves a paginated list of platform organizations.
func (uc *TenantUsecase) ListOrganizations(ctx context.Context, req *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
	return uc.repo.ListOrganizations(ctx, req)
}

// GetOrganization retrieves one organization by canonical resource name.
func (uc *TenantUsecase) GetOrganization(ctx context.Context, name resourcemanagerv1.OrganizationName) (*resourcemanagerv1.Organization, error) {
	return uc.repo.GetOrganization(ctx, &resourcemanagerv1.GetOrganizationRequest{Name: name.MustFormat()})
}

// FreezeOrganization freezes an active organization with an optional user-facing reason and etag.
func (uc *TenantUsecase) FreezeOrganization(ctx context.Context, name resourcemanagerv1.OrganizationName, reason, etag string) (*resourcemanagerv1.Organization, error) {
	trimmedReason := strings.TrimSpace(reason)
	if utf8.RuneCountInString(trimmedReason) > maxFreezeReasonRunes {
		return nil, ErrInvalidFreezeReason
	}
	return uc.repo.FreezeOrganization(ctx, &resourcemanagerv1.FreezeOrganizationRequest{
		Name:   name.MustFormat(),
		Reason: trimmedReason,
		Etag:   strings.TrimSpace(etag),
	})
}

// UnfreezeOrganization restores a frozen organization to active state.
func (uc *TenantUsecase) UnfreezeOrganization(ctx context.Context, name resourcemanagerv1.OrganizationName, etag string) (*resourcemanagerv1.Organization, error) {
	return uc.repo.UnfreezeOrganization(ctx, &resourcemanagerv1.UnfreezeOrganizationRequest{
		Name: name.MustFormat(),
		Etag: strings.TrimSpace(etag),
	})
}

// ListProjects retrieves projects belonging to one parent organization.
func (uc *TenantUsecase) ListProjects(ctx context.Context, req *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error) {
	return uc.repo.ListProjects(ctx, req)
}

// GetProject retrieves one project by canonical resource name.
func (uc *TenantUsecase) GetProject(ctx context.Context, name resourcemanagerv1.ProjectName) (*resourcemanagerv1.Project, error) {
	return uc.repo.GetProject(ctx, &resourcemanagerv1.GetProjectRequest{Name: name.MustFormat()})
}

// ListOrganizationMembers retrieves direct members of one organization.
func (uc *TenantUsecase) ListOrganizationMembers(ctx context.Context, req *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error) {
	return uc.repo.ListOrganizationMembers(ctx, req)
}

// ListProjectMembers retrieves direct members of one project.
func (uc *TenantUsecase) ListProjectMembers(ctx context.Context, req *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error) {
	return uc.repo.ListProjectMembers(ctx, req)
}
