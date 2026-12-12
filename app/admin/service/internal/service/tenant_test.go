package service

import (
	"context"
	"errors"
	"github.com/Servora-Kit/servora/transport/rules"
	"strings"
	"testing"

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	crudpb "github.com/Servora-Kit/servora/api/go/servora/crud/v1"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/transport"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

type fakeServerTransport struct {
	operation string
}

func (t fakeServerTransport) Kind() transport.Kind            { return transport.KindHTTP }
func (t fakeServerTransport) Endpoint() string                { return "" }
func (t fakeServerTransport) Operation() string               { return t.operation }
func (t fakeServerTransport) RequestHeader() transport.Header { return nil }
func (t fakeServerTransport) ReplyHeader() transport.Header   { return nil }

type captureAuditor struct {
	events []cloudevents.Event
}

func (c *captureAuditor) Emit(_ context.Context, ev cloudevents.Event) error {
	c.events = append(c.events, ev.Clone())
	return nil
}

func TestTenantServiceErrorMappingAndAuditResource(t *testing.T) {
	if _, err := NewTenantService(nil); err == nil {
		t.Fatal("NewTenantService(nil) expected error")
	}

	repo := &fakeTenantRepo{}
	uc, err := biz.NewTenantUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewTenantService(uc)
	if err != nil {
		t.Fatal(err)
	}

	adminCtx := security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeHuman, ID: "admin-1"})

	// 1. Malformed resource names return 400.
	for _, bad := range []string{"", "projects/p1", "organizations/", "organizations/a/b"} {
		if _, err := svc.GetOrganization(adminCtx, &adminv1.GetOrganizationRequest{Name: bad}); kerrors.Code(err) != 400 {
			t.Fatalf("GetOrganization(%q) code = %d, want 400 (err=%v)", bad, kerrors.Code(err), err)
		}
		if _, err := svc.ListProjects(adminCtx, &adminv1.ListProjectsRequest{Parent: bad}); kerrors.Code(err) != 400 {
			t.Fatalf("ListProjects(%q) code = %d, want 400 (err=%v)", bad, kerrors.Code(err), err)
		}
		if _, err := svc.ListOrganizationMembers(adminCtx, &adminv1.ListOrganizationMembersRequest{Parent: bad}); kerrors.Code(err) != 400 {
			t.Fatalf("ListOrganizationMembers(%q) code = %d, want 400 (err=%v)", bad, kerrors.Code(err), err)
		}
	}
	for _, bad := range []string{"", "organizations/o1", "projects/", "projects/a/b"} {
		if _, err := svc.GetProject(adminCtx, &adminv1.GetProjectRequest{Name: bad}); kerrors.Code(err) != 400 {
			t.Fatalf("GetProject(%q) code = %d, want 400 (err=%v)", bad, kerrors.Code(err), err)
		}
		if _, err := svc.ListProjectMembers(adminCtx, &adminv1.ListProjectMembersRequest{Parent: bad}); kerrors.Code(err) != 400 {
			t.Fatalf("ListProjectMembers(%q) code = %d, want 400 (err=%v)", bad, kerrors.Code(err), err)
		}
	}

	// 2. Reason exceeding 500 chars returns 400 INVALID_ARGUMENT.
	if _, err := svc.FreezeOrganization(adminCtx, &adminv1.FreezeOrganizationRequest{
		Name:   "organizations/org-1",
		Reason: strings.Repeat("a", 501),
	}); kerrors.Code(err) != 400 {
		t.Fatalf("FreezeOrganization(501 chars) code = %d, want 400 (err=%v)", kerrors.Code(err), err)
	}

	// 3. Domain error mapping from resourcemanagerv1 to adminv1.
	repo.getOrgFn = func(context.Context, *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error) {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonNotFound("missing")
	}
	if _, err := svc.GetOrganization(adminCtx, &adminv1.GetOrganizationRequest{Name: "organizations/org-404"}); !adminv1.IsAdminTenantErrorReasonOrganizationNotFound(err) {
		t.Fatalf("GetOrganization(404) err = %v, want ORGANIZATION_NOT_FOUND", err)
	}

	repo.listProjectsFn = func(context.Context, *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error) {
		return nil, resourcemanagerv1.ErrorProjectErrorReasonOrganizationNotFound("missing org")
	}
	if _, err := svc.ListProjects(adminCtx, &adminv1.ListProjectsRequest{Parent: "organizations/org-404"}); !adminv1.IsAdminTenantErrorReasonOrganizationNotFound(err) {
		t.Fatalf("ListProjects(org 404) err = %v, want ORGANIZATION_NOT_FOUND", err)
	}

	repo.listProjMemFn = func(context.Context, *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error) {
		return nil, resourcemanagerv1.ErrorMembershipErrorReasonProjectNotFound("missing project")
	}
	if _, err := svc.ListProjectMembers(adminCtx, &adminv1.ListProjectMembersRequest{Parent: "projects/proj-404"}); !adminv1.IsAdminTenantErrorReasonProjectNotFound(err) {
		t.Fatalf("ListProjectMembers(proj 404) err = %v, want PROJECT_NOT_FOUND", err)
	}

	repo.freezeOrgFn = func(context.Context, *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonInvalidState("already frozen")
	}
	if _, err := svc.FreezeOrganization(adminCtx, &adminv1.FreezeOrganizationRequest{Name: "organizations/org-1"}); !adminv1.IsAdminTenantErrorReasonInvalidState(err) {
		t.Fatalf("FreezeOrganization(invalid state) err = %v, want INVALID_STATE", err)
	}

	repo.unfreezeOrgFn = func(context.Context, *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonEtagMismatch("stale")
	}
	if _, err := svc.UnfreezeOrganization(adminCtx, &adminv1.UnfreezeOrganizationRequest{Name: "organizations/org-1", Etag: "stale"}); !adminv1.IsAdminTenantErrorReasonEtagMismatch(err) {
		t.Fatalf("UnfreezeOrganization(etag mismatch) err = %v, want ETAG_MISMATCH", err)
	}

	// 4. Downstream 400 diagnostic (e.g. invalid filter) passes through with message preserved.
	repo.listOrgsFn = func(context.Context, *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
		return nil, crudpb.ErrorCrudErrorReasonInvalidFilter("undeclared identifier 'bad_field'")
	}
	if _, err := svc.ListOrganizations(adminCtx, &adminv1.ListOrganizationsRequest{Filter: `bad_field = "x"`}); kerrors.Code(err) != 400 || !strings.Contains(err.Error(), "bad_field") {
		t.Fatalf("ListOrganizations(invalid filter) err = %v, want 400 with diagnostic", err)
	}

	// 5. Downstream 401/403/503/network/token failures MUST map to 503 DOWNSTREAM_UNAVAILABLE.
	downstreamFailures := []struct {
		name string
		err  error
	}{
		{"rm_downstream_unavailable", resourcemanagerv1.ErrorOrganizationErrorReasonDownstreamUnavailable("openfga down")},
		{"service_unauthenticated", securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("bad service jwt")},
		{"service_permission_denied", securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("missing service_read_resourcemanager")},
		{"grpc_unauthenticated", status.Error(codes.Unauthenticated, "expired")},
		{"grpc_permission_denied", status.Error(codes.PermissionDenied, "denied")},
		{"grpc_unavailable", status.Error(codes.Unavailable, "dial refused")},
		{"downstream_timeout_with_live_ctx", context.DeadlineExceeded},
		{"oidc_token_error", errors.New("oauth2: token fetch failed")},
	}
	for _, tc := range downstreamFailures {
		t.Run(tc.name, func(t *testing.T) {
			repo.listOrgsFn = func(context.Context, *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
				return nil, tc.err
			}
			_, got := svc.ListOrganizations(adminCtx, &adminv1.ListOrganizationsRequest{})
			if !adminv1.IsAdminTenantErrorReasonDownstreamUnavailable(got) {
				t.Fatalf("ListOrganizations(%s) err = %v, want 503 DOWNSTREAM_UNAVAILABLE", tc.name, got)
			}
			if kerrors.Code(got) != 503 {
				t.Fatalf("code = %d, want 503", kerrors.Code(got))
			}
		})
	}

	// 6. Caller cancellation/timeout preserves 499/504 instead of 503.
	cancelledCtx, cancel := context.WithCancel(adminCtx)
	cancel()
	repo.listOrgsFn = func(ctx context.Context, _ *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
		return nil, ctx.Err()
	}
	if _, err := svc.ListOrganizations(cancelledCtx, &adminv1.ListOrganizationsRequest{}); kerrors.Code(err) != 499 {
		t.Fatalf("cancelled ctx code = %d, want 499 (err=%v)", kerrors.Code(err), err)
	}

	// 7. Freeze/Unfreeze bind canonical Organization resource metadata into audit middleware.
	repo.freezeOrgFn = nil
	repo.unfreezeOrgFn = nil
	auditor := &captureAuditor{}
	auditMW := audit.Server(auditor, rules.WithFuncs(adminv1.AuditRules))

	freezeCtx := transport.NewServerContext(adminCtx, fakeServerTransport{operation: "/plateau.admin.v1.TenantService/FreezeOrganization"})
	if _, err := auditMW(func(ctx context.Context, req any) (any, error) {
		return svc.FreezeOrganization(ctx, req.(*adminv1.FreezeOrganizationRequest))
	})(freezeCtx, &adminv1.FreezeOrganizationRequest{Name: "organizations/org-audit-1", Reason: "abuse"}); err != nil {
		t.Fatalf("audited FreezeOrganization err = %v", err)
	}

	unfreezeCtx := transport.NewServerContext(adminCtx, fakeServerTransport{operation: "/plateau.admin.v1.TenantService/UnfreezeOrganization"})
	if _, err := auditMW(func(ctx context.Context, req any) (any, error) {
		return svc.UnfreezeOrganization(ctx, req.(*adminv1.UnfreezeOrganizationRequest))
	})(unfreezeCtx, &adminv1.UnfreezeOrganizationRequest{Name: "organizations/org-audit-1"}); err != nil {
		t.Fatalf("audited UnfreezeOrganization err = %v", err)
	}

	if len(auditor.events) != 2 {
		t.Fatalf("captured audit events = %d, want 2", len(auditor.events))
	}
	for i, ev := range auditor.events {
		ext := ev.Extensions()
		if ext[audit.ExtCategory] != "resource" {
			t.Fatalf("event[%d] category = %v, want resource", i, ext[audit.ExtCategory])
		}
		if ext[audit.ExtResourceType] != resourcemanagerv1.OrganizationResourceType {
			t.Fatalf("event[%d] resourcetype = %v, want %s", i, ext[audit.ExtResourceType], resourcemanagerv1.OrganizationResourceType)
		}
		if ext[audit.ExtResourceName] != "organizations/org-audit-1" {
			t.Fatalf("event[%d] resourcename = %v, want organizations/org-audit-1", i, ext[audit.ExtResourceName])
		}
	}
}
