package biz

import (
	"context"
	"errors"
	"strings"
	"testing"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
)

type fakeTenantRepo struct {
	listOrgsFn     func(context.Context, *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error)
	getOrgFn       func(context.Context, *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error)
	freezeOrgFn    func(context.Context, *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error)
	unfreezeOrgFn  func(context.Context, *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error)
	listProjectsFn func(context.Context, *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error)
	getProjectFn   func(context.Context, *resourcemanagerv1.GetProjectRequest) (*resourcemanagerv1.Project, error)
	listOrgMemFn   func(context.Context, *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error)
	listProjMemFn  func(context.Context, *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error)
}

func (f *fakeTenantRepo) ListOrganizations(ctx context.Context, req *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
	if f.listOrgsFn != nil {
		return f.listOrgsFn(ctx, req)
	}
	return &resourcemanagerv1.ListOrganizationsResponse{}, nil
}

func (f *fakeTenantRepo) GetOrganization(ctx context.Context, req *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	if f.getOrgFn != nil {
		return f.getOrgFn(ctx, req)
	}
	return &resourcemanagerv1.Organization{Name: req.GetName()}, nil
}

func (f *fakeTenantRepo) FreezeOrganization(ctx context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	if f.freezeOrgFn != nil {
		return f.freezeOrgFn(ctx, req)
	}
	return &resourcemanagerv1.Organization{
		Name:         req.GetName(),
		State:        resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN,
		FreezeReason: req.GetReason(),
	}, nil
}

func (f *fakeTenantRepo) UnfreezeOrganization(ctx context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	if f.unfreezeOrgFn != nil {
		return f.unfreezeOrgFn(ctx, req)
	}
	return &resourcemanagerv1.Organization{
		Name:  req.GetName(),
		State: resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
	}, nil
}

func (f *fakeTenantRepo) ListProjects(ctx context.Context, req *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error) {
	if f.listProjectsFn != nil {
		return f.listProjectsFn(ctx, req)
	}
	return &resourcemanagerv1.ListProjectsResponse{}, nil
}

func (f *fakeTenantRepo) GetProject(ctx context.Context, req *resourcemanagerv1.GetProjectRequest) (*resourcemanagerv1.Project, error) {
	if f.getProjectFn != nil {
		return f.getProjectFn(ctx, req)
	}
	return &resourcemanagerv1.Project{Name: req.GetName()}, nil
}

func (f *fakeTenantRepo) ListOrganizationMembers(ctx context.Context, req *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error) {
	if f.listOrgMemFn != nil {
		return f.listOrgMemFn(ctx, req)
	}
	return &resourcemanagerv1.ListOrganizationMembersResponse{}, nil
}

func (f *fakeTenantRepo) ListProjectMembers(ctx context.Context, req *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error) {
	if f.listProjMemFn != nil {
		return f.listProjMemFn(ctx, req)
	}
	return &resourcemanagerv1.ListProjectMembersResponse{}, nil
}

func TestTenantUsecaseValidationAndDelegation(t *testing.T) {
	if _, err := NewTenantUsecase(nil); err == nil {
		t.Fatal("NewTenantUsecase(nil) expected error")
	}

	var capturedFreeze *resourcemanagerv1.FreezeOrganizationRequest
	var capturedUnfreeze *resourcemanagerv1.UnfreezeOrganizationRequest
	repo := &fakeTenantRepo{
		freezeOrgFn: func(_ context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
			capturedFreeze = req
			return &resourcemanagerv1.Organization{
				Name:         req.GetName(),
				State:        resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN,
				FreezeReason: req.GetReason(),
			}, nil
		},
		unfreezeOrgFn: func(_ context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
			capturedUnfreeze = req
			return &resourcemanagerv1.Organization{
				Name:  req.GetName(),
				State: resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
			}, nil
		},
	}

	uc, err := NewTenantUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}

	orgName := resourcemanagerv1.NewOrganizationName("org-1")

	// Empty/whitespace reason is permitted (omits user-facing freeze reason).
	frozenEmpty, err := uc.FreezeOrganization(t.Context(), orgName, "   ", " etag-1 ")
	if err != nil {
		t.Fatalf("FreezeOrganization(empty reason) err = %v", err)
	}
	if capturedFreeze.GetName() != "organizations/org-1" || capturedFreeze.GetReason() != "" || capturedFreeze.GetEtag() != "etag-1" {
		t.Fatalf("capturedFreeze = %+v", capturedFreeze)
	}
	if frozenEmpty.GetFreezeReason() != "" {
		t.Fatalf("frozenEmpty.FreezeReason = %q, want empty", frozenEmpty.GetFreezeReason())
	}

	// Exact 500 Unicode runes is allowed.
	exact500 := strings.Repeat("冻", 500)
	if _, err := uc.FreezeOrganization(t.Context(), orgName, " "+exact500+" ", "etag-2"); err != nil {
		t.Fatalf("FreezeOrganization(500 runes) err = %v", err)
	}
	if capturedFreeze.GetReason() != exact500 {
		t.Fatalf("capturedFreeze.Reason len = %d, want 500 runes", len([]rune(capturedFreeze.GetReason())))
	}

	// 501 Unicode runes is rejected before reaching downstream.
	if _, err := uc.FreezeOrganization(t.Context(), orgName, strings.Repeat("冻", 501), "etag-2"); !errors.Is(err, ErrInvalidFreezeReason) {
		t.Fatalf("FreezeOrganization(501 runes) err = %v, want ErrInvalidFreezeReason", err)
	}

	if _, err := uc.UnfreezeOrganization(t.Context(), orgName, " etag-3 "); err != nil {
		t.Fatalf("UnfreezeOrganization err = %v", err)
	}
	if capturedUnfreeze.GetName() != "organizations/org-1" || capturedUnfreeze.GetEtag() != "etag-3" {
		t.Fatalf("capturedUnfreeze = %+v", capturedUnfreeze)
	}
}
