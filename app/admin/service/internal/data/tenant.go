package data

import (
	"context"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

const resourceManagerServiceName = "resourcemanager.service"

type tenantRepo struct {
	orgs     resourcemanagerv1.OrganizationServiceClient
	projects resourcemanagerv1.ProjectServiceClient
	members  resourcemanagerv1.MembershipServiceClient
}

// NewTenantRepo dials resourcemanager.service via Servora's shared gRPC Dialer.
func NewTenantRepo(data *Data) (biz.TenantRepo, error) {
	conn, err := data.grpcDialer.Dial(context.Background(), resourceManagerServiceName)
	if err != nil {
		return nil, err
	}
	return &tenantRepo{
		orgs:     resourcemanagerv1.NewOrganizationServiceClient(conn),
		projects: resourcemanagerv1.NewProjectServiceClient(conn),
		members:  resourcemanagerv1.NewMembershipServiceClient(conn),
	}, nil
}

func (r *tenantRepo) ListOrganizations(ctx context.Context, req *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
	return r.orgs.ListOrganizations(ctx, req)
}

func (r *tenantRepo) GetOrganization(ctx context.Context, req *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	return r.orgs.GetOrganization(ctx, req)
}

func (r *tenantRepo) FreezeOrganization(ctx context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	return r.orgs.FreezeOrganization(ctx, req)
}

func (r *tenantRepo) UnfreezeOrganization(ctx context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	return r.orgs.UnfreezeOrganization(ctx, req)
}

func (r *tenantRepo) ListProjects(ctx context.Context, req *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error) {
	return r.projects.ListProjects(ctx, req)
}

func (r *tenantRepo) GetProject(ctx context.Context, req *resourcemanagerv1.GetProjectRequest) (*resourcemanagerv1.Project, error) {
	return r.projects.GetProject(ctx, req)
}

func (r *tenantRepo) ListOrganizationMembers(ctx context.Context, req *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error) {
	return r.members.ListOrganizationMembers(ctx, req)
}

func (r *tenantRepo) ListProjectMembers(ctx context.Context, req *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error) {
	return r.members.ListProjectMembers(ctx, req)
}
