package biz_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/proto"
)

func TestNormalizeSlug(t *testing.T) {
	t.Run("explicit valid slug trimmed and lowercased", func(t *testing.T) {
		got, err := biz.NormalizeSlug("  Acme-Core-01  ", "Ignored", "org")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if got != "acme-core-01" {
			t.Fatalf("NormalizeSlug() = %q, want acme-core-01", got)
		}
	})

	t.Run("explicit invalid slugs rejected", func(t *testing.T) {
		invalid := []string{
			"a",
			strings.Repeat("a", 64),
			"-leading",
			"trailing-",
			"has_underscore",
			"has/slash",
			"has space",
			"中文组织",
		}
		for _, raw := range invalid {
			if got, err := biz.NormalizeSlug(raw, "Fallback", "org"); !errors.Is(err, biz.ErrInvalidArgument) {
				t.Fatalf("NormalizeSlug(%q) = (%q, %v), want ErrInvalidArgument", raw, got, err)
			}
		}
	})

	suffixPattern := regexp.MustCompile(`^[a-z0-9-]+-[0-9a-f]{8}$`)

	t.Run("derived from ASCII display name", func(t *testing.T) {
		got, err := biz.NormalizeSlug("", "  Acme Corp_Platform.01  ", "org")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if !strings.HasPrefix(got, "acme-corp-platform-01-") || !suffixPattern.MatchString(got) {
			t.Fatalf("NormalizeSlug() = %q, want prefix acme-corp-platform-01- with 8-hex suffix", got)
		}
	})

	t.Run("derived from non-ASCII display name uses prefix", func(t *testing.T) {
		got, err := biz.NormalizeSlug("", "中文研发团队", "org")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if !strings.HasPrefix(got, "org-") || !suffixPattern.MatchString(got) {
			t.Fatalf("NormalizeSlug() = %q, want org-<8hex>", got)
		}
	})

	t.Run("derived from overly long display name truncated cleanly", func(t *testing.T) {
		longName := strings.Repeat("alpha-", 15)
		got, err := biz.NormalizeSlug("", longName, "proj")
		if err != nil {
			t.Fatalf("NormalizeSlug() error = %v", err)
		}
		if len(got) > 63 || strings.Contains(got, "--") || !suffixPattern.MatchString(got) {
			t.Fatalf("NormalizeSlug(long) = %q (len=%d), invalid truncated slug", got, len(got))
		}
	})
}

func TestEnumStorageConversions(t *testing.T) {
	t.Run("OrgKind", func(t *testing.T) {
		cases := []struct {
			enum resourcemanagerv1.OrganizationKind
			raw  string
		}{
			{resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL, biz.OrgKindPersonal},
			{resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM, biz.OrgKindTeam},
		}
		for _, tc := range cases {
			raw, err := biz.OrgKindToStorage(tc.enum)
			if err != nil || raw != tc.raw {
				t.Fatalf("OrgKindToStorage(%v) = (%q, %v), want %q", tc.enum, raw, err, tc.raw)
			}
			got, err := biz.OrgKindFromStorage(raw)
			if err != nil || got != tc.enum {
				t.Fatalf("OrgKindFromStorage(%q) = (%v, %v), want %v", raw, got, err, tc.enum)
			}
		}
		if _, err := biz.OrgKindToStorage(resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_UNSPECIFIED); !errors.Is(err, biz.ErrInvalidArgument) {
			t.Fatalf("OrgKindToStorage(UNSPECIFIED) err = %v, want ErrInvalidArgument", err)
		}
		if _, err := biz.OrgKindFromStorage("invalid"); err == nil {
			t.Fatal("OrgKindFromStorage(invalid) succeeded, want error")
		}
	})

	t.Run("OrgState", func(t *testing.T) {
		cases := []struct {
			enum resourcemanagerv1.OrganizationState
			raw  string
		}{
			{resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE, biz.OrgStateActive},
			{resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN, biz.OrgStateFrozen},
		}
		for _, tc := range cases {
			raw, err := biz.OrgStateToStorage(tc.enum)
			if err != nil || raw != tc.raw {
				t.Fatalf("OrgStateToStorage(%v) = (%q, %v), want %q", tc.enum, raw, err, tc.raw)
			}
			got, err := biz.OrgStateFromStorage(raw)
			if err != nil || got != tc.enum {
				t.Fatalf("OrgStateFromStorage(%q) = (%v, %v), want %v", raw, got, err, tc.enum)
			}
		}
		for _, bad := range []resourcemanagerv1.OrganizationState{
			resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_UNSPECIFIED,
			resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_DELETED,
		} {
			if _, err := biz.OrgStateToStorage(bad); !errors.Is(err, biz.ErrInvalidArgument) {
				t.Fatalf("OrgStateToStorage(%v) err = %v, want ErrInvalidArgument", bad, err)
			}
		}
		if _, err := biz.OrgStateFromStorage("deleted"); err == nil {
			t.Fatal("OrgStateFromStorage(deleted) succeeded, want error")
		}
	})

	t.Run("OrgRole", func(t *testing.T) {
		cases := []struct {
			enum resourcemanagerv1.OrganizationRole
			raw  string
		}{
			{resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER, biz.OrgRoleOwner},
			{resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN, biz.OrgRoleAdmin},
			{resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER, biz.OrgRoleMember},
		}
		for _, tc := range cases {
			raw, err := biz.OrgRoleToStorage(tc.enum)
			if err != nil || raw != tc.raw {
				t.Fatalf("OrgRoleToStorage(%v) = (%q, %v), want %q", tc.enum, raw, err, tc.raw)
			}
			got, err := biz.OrgRoleFromStorage(raw)
			if err != nil || got != tc.enum {
				t.Fatalf("OrgRoleFromStorage(%q) = (%v, %v), want %v", raw, got, err, tc.enum)
			}
		}
		if _, err := biz.OrgRoleToStorage(resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED); !errors.Is(err, biz.ErrInvalidArgument) {
			t.Fatalf("OrgRoleToStorage(UNSPECIFIED) err = %v, want ErrInvalidArgument", err)
		}
		if _, err := biz.OrgRoleFromStorage("superadmin"); err == nil {
			t.Fatal("OrgRoleFromStorage(superadmin) succeeded, want error")
		}
	})

	t.Run("ProjectRole", func(t *testing.T) {
		cases := []struct {
			enum resourcemanagerv1.ProjectRole
			raw  string
		}{
			{resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN, biz.ProjectRoleAdmin},
			{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR, biz.ProjectRoleEditor},
			{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER, biz.ProjectRoleViewer},
		}
		for _, tc := range cases {
			raw, err := biz.ProjectRoleToStorage(tc.enum)
			if err != nil || raw != tc.raw {
				t.Fatalf("ProjectRoleToStorage(%v) = (%q, %v), want %q", tc.enum, raw, err, tc.raw)
			}
			got, err := biz.ProjectRoleFromStorage(raw)
			if err != nil || got != tc.enum {
				t.Fatalf("ProjectRoleFromStorage(%q) = (%v, %v), want %v", raw, got, err, tc.enum)
			}
		}
		if _, err := biz.ProjectRoleToStorage(resourcemanagerv1.ProjectRole_PROJECT_ROLE_UNSPECIFIED); !errors.Is(err, biz.ErrInvalidArgument) {
			t.Fatalf("ProjectRoleToStorage(UNSPECIFIED) err = %v, want ErrInvalidArgument", err)
		}
		if _, err := biz.ProjectRoleFromStorage("owner"); err == nil {
			t.Fatal("ProjectRoleFromStorage(owner) succeeded, want error")
		}
	})
}

func newAllowAllAuthorizer(t *testing.T) *openfga.Authorizer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/check"):
			_, _ = w.Write([]byte(`{"allowed":true}`))
		case strings.HasSuffix(r.URL.Path, "/batch-check"):
			var body struct {
				Checks []struct {
					CorrelationID string `json:"correlation_id"`
				} `json:"checks"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			res := make(map[string]map[string]bool, len(body.Checks))
			for _, item := range body.Checks {
				res[item.CorrelationID] = map[string]bool{"allowed": true}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": res})
		case strings.HasSuffix(r.URL.Path, "/list-objects"):
			_, _ = w.Write([]byte(`{"objects":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               srv.URL,
		StoreId:              "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		AuthorizationModelId: "01ARZ3NDEKTSV4RRFFQ69G5FAW",
		RetryParams:          &fgasdk.RetryParams{MaxRetry: 1, MinWaitInMs: 1},
	})
	if err != nil {
		t.Fatalf("NewSdkClient: %v", err)
	}
	authz, err := openfga.NewDefault(cli)
	if err != nil {
		t.Fatalf("openfga.NewDefault: %v", err)
	}
	return authz
}

type failingAuthzRepo struct {
	err                    error
	lastBindOrgID          string
	lastBindOwnerID        string
	lastRemovedProjectIDs  []string
	bindOrgCalls           int
	bindProjectCalls       int
	setOrgRoleCalls        int
	removeOrgRolesCalls    int
	setProjectRoleCalls    int
	removeProjectRoleCalls int
}

func (f *failingAuthzRepo) BindOrganization(_ context.Context, orgID, ownerUserID string) error {
	f.bindOrgCalls++
	f.lastBindOrgID = orgID
	f.lastBindOwnerID = ownerUserID
	return f.err
}

func (f *failingAuthzRepo) UnbindOrganization(context.Context, string, string) error {
	return f.err
}

func (f *failingAuthzRepo) BindProject(context.Context, string, string) error {
	f.bindProjectCalls++
	return f.err
}

func (f *failingAuthzRepo) UnbindProject(context.Context, string, string) error {
	return f.err
}

func (f *failingAuthzRepo) SetOrganizationRole(context.Context, string, string, resourcemanagerv1.OrganizationRole) error {
	f.setOrgRoleCalls++
	return f.err
}

func (f *failingAuthzRepo) RemoveOrganizationRoles(_ context.Context, _, _ string, projectIDs []string) error {
	f.removeOrgRolesCalls++
	f.lastRemovedProjectIDs = slices.Clone(projectIDs)
	return f.err
}

func (f *failingAuthzRepo) SetProjectRole(context.Context, string, string, resourcemanagerv1.ProjectRole) error {
	f.setProjectRoleCalls++
	return f.err
}

func (f *failingAuthzRepo) RemoveProjectRoles(context.Context, string, string) error {
	f.removeProjectRoleCalls++
	return f.err
}

type fakeOrgRepo struct {
	orgs                     map[string]*resourcemanagerv1.Organization
	personalByOwner          map[string]*resourcemanagerv1.Organization
	createRaceExisting       *resourcemanagerv1.Organization
	hardDeletedOrgIDs        []string
	getPersonalLookupCounter int
}

func newFakeOrgRepo() *fakeOrgRepo {
	return &fakeOrgRepo{
		orgs:            make(map[string]*resourcemanagerv1.Organization),
		personalByOwner: make(map[string]*resourcemanagerv1.Organization),
	}
}

func (r *fakeOrgRepo) CreateWithOwner(_ context.Context, org *resourcemanagerv1.Organization, ownerUserID string) (*resourcemanagerv1.Organization, error) {
	if r.createRaceExisting != nil {
		r.personalByOwner[ownerUserID] = proto.Clone(r.createRaceExisting).(*resourcemanagerv1.Organization)
		r.orgs[r.createRaceExisting.GetOrganizationId()] = proto.Clone(r.createRaceExisting).(*resourcemanagerv1.Organization)
		return nil, biz.ErrAlreadyExists
	}
	copied := proto.Clone(org).(*resourcemanagerv1.Organization)
	r.orgs[copied.GetOrganizationId()] = copied
	if copied.GetKind() == resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL {
		r.personalByOwner[ownerUserID] = copied
	}
	return proto.Clone(copied).(*resourcemanagerv1.Organization), nil
}

func (r *fakeOrgRepo) HardDeleteWithMembers(_ context.Context, orgID string) error {
	r.hardDeletedOrgIDs = append(r.hardDeletedOrgIDs, orgID)
	if existing, ok := r.orgs[orgID]; ok {
		delete(r.orgs, orgID)
		if existing.GetOwnerUserId() != "" {
			delete(r.personalByOwner, existing.GetOwnerUserId())
		}
	}
	return nil
}

func (r *fakeOrgRepo) Get(_ context.Context, orgID string, _ bool) (*resourcemanagerv1.Organization, error) {
	org, ok := r.orgs[orgID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (r *fakeOrgRepo) GetPersonalByOwner(_ context.Context, ownerUserID string) (*resourcemanagerv1.Organization, error) {
	r.getPersonalLookupCounter++
	org, ok := r.personalByOwner[ownerUserID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (r *fakeOrgRepo) List(context.Context, corecrud.ListQuery, []string, []string, bool) (corecrud.ListResult[*resourcemanagerv1.Organization], error) {
	return corecrud.ListResult[*resourcemanagerv1.Organization]{}, nil
}

func (r *fakeOrgRepo) Update(context.Context, string, corecrud.PreparedUpdate[*resourcemanagerv1.Organization], string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

func (r *fakeOrgRepo) SoftDelete(context.Context, string, string, string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

func (r *fakeOrgRepo) Undelete(context.Context, string, string, string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

func (r *fakeOrgRepo) SetFrozen(context.Context, string, bool, string, string, string) (*resourcemanagerv1.Organization, error) {
	return nil, nil
}

type fakeProjectRepo struct {
	projects       map[string]*resourcemanagerv1.Project
	hardDeletedIDs []string
}

func newFakeProjectRepo() *fakeProjectRepo {
	return &fakeProjectRepo{
		projects: make(map[string]*resourcemanagerv1.Project),
	}
}

func (r *fakeProjectRepo) Create(_ context.Context, _ string, proj *resourcemanagerv1.Project) (*resourcemanagerv1.Project, error) {
	copied := proto.Clone(proj).(*resourcemanagerv1.Project)
	r.projects[copied.GetProjectId()] = copied
	return proto.Clone(copied).(*resourcemanagerv1.Project), nil
}

func (r *fakeProjectRepo) HardDelete(_ context.Context, projectID string) error {
	r.hardDeletedIDs = append(r.hardDeletedIDs, projectID)
	delete(r.projects, projectID)
	return nil
}

func (r *fakeProjectRepo) Get(_ context.Context, projectID string, _ bool) (*resourcemanagerv1.Project, error) {
	proj, ok := r.projects[projectID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.Clone(proj).(*resourcemanagerv1.Project), nil
}

func (r *fakeProjectRepo) ListByOrganization(context.Context, string, corecrud.ListQuery, []string, []string, bool) (corecrud.ListResult[*resourcemanagerv1.Project], error) {
	return corecrud.ListResult[*resourcemanagerv1.Project]{}, nil
}

func (r *fakeProjectRepo) Update(context.Context, string, corecrud.PreparedUpdate[*resourcemanagerv1.Project], string) (*resourcemanagerv1.Project, error) {
	return nil, nil
}

func (r *fakeProjectRepo) SoftDelete(context.Context, string, string, string) (*resourcemanagerv1.Project, error) {
	return nil, nil
}

func (r *fakeProjectRepo) Undelete(context.Context, string, string, string) (*resourcemanagerv1.Project, error) {
	return nil, nil
}

type memberKey struct {
	parentID string
	userID   string
}

type fakeMembershipRepo struct {
	orgMembers        map[memberKey]resourcemanagerv1.OrganizationRole
	projMembers       map[memberKey]resourcemanagerv1.ProjectRole
	projectOrg        map[string]string
	restoreCalls      int
	lastRestoredOrg   string
	lastRestoredUser  string
	lastRestoredRole  resourcemanagerv1.OrganizationRole
	lastRestoredProjs []biz.RemovedProjectBinding
}

func newFakeMembershipRepo() *fakeMembershipRepo {
	return &fakeMembershipRepo{
		orgMembers:  make(map[memberKey]resourcemanagerv1.OrganizationRole),
		projMembers: make(map[memberKey]resourcemanagerv1.ProjectRole),
		projectOrg:  make(map[string]string),
	}
}

func (r *fakeMembershipRepo) ListOrganizationMembers(context.Context, string, corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.OrganizationMember], error) {
	return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, nil
}

func (r *fakeMembershipRepo) GetOrganizationMember(_ context.Context, orgID, userID string) (*resourcemanagerv1.OrganizationMember, error) {
	role, ok := r.orgMembers[memberKey{parentID: orgID, userID: userID}]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &resourcemanagerv1.OrganizationMember{
		Name:         resourcemanagerv1.NewOrganizationMemberName(orgID, userID).MustFormat(),
		Organization: resourcemanagerv1.NewOrganizationName(orgID).MustFormat(),
		UserId:       proto.String(userID),
		Role:         role.Enum(),
	}, nil
}

func (r *fakeMembershipRepo) AddOrganizationMember(_ context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) (*resourcemanagerv1.OrganizationMember, error) {
	k := memberKey{parentID: orgID, userID: userID}
	if _, exists := r.orgMembers[k]; exists {
		return nil, biz.ErrAlreadyExists
	}
	r.orgMembers[k] = role
	return r.GetOrganizationMember(context.Background(), orgID, userID)
}

func (r *fakeMembershipRepo) UpdateOrganizationMemberRole(_ context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) (*resourcemanagerv1.OrganizationMember, resourcemanagerv1.OrganizationRole, error) {
	k := memberKey{parentID: orgID, userID: userID}
	prev, ok := r.orgMembers[k]
	if !ok {
		return nil, resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, biz.ErrNotFound
	}
	r.orgMembers[k] = role
	updated, err := r.GetOrganizationMember(context.Background(), orgID, userID)
	return updated, prev, err
}

func (r *fakeMembershipRepo) RemoveOrganizationMember(_ context.Context, orgID, userID string) (resourcemanagerv1.OrganizationRole, []biz.RemovedProjectBinding, error) {
	k := memberKey{parentID: orgID, userID: userID}
	prev, ok := r.orgMembers[k]
	if !ok {
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, nil, biz.ErrNotFound
	}
	delete(r.orgMembers, k)
	var removed []biz.RemovedProjectBinding
	for pk, pRole := range maps.Clone(r.projMembers) {
		if pk.userID == userID && r.projectOrg[pk.parentID] == orgID {
			removed = append(removed, biz.RemovedProjectBinding{
				ProjectID: pk.parentID,
				Role:      pRole,
			})
			delete(r.projMembers, pk)
		}
	}
	slices.SortFunc(removed, func(a, b biz.RemovedProjectBinding) int {
		return strings.Compare(a.ProjectID, b.ProjectID)
	})
	return prev, removed, nil
}

func (r *fakeMembershipRepo) RestoreOrganizationMember(_ context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole, projects []biz.RemovedProjectBinding) error {
	r.restoreCalls++
	r.lastRestoredOrg = orgID
	r.lastRestoredUser = userID
	r.lastRestoredRole = role
	r.lastRestoredProjs = slices.Clone(projects)
	r.orgMembers[memberKey{parentID: orgID, userID: userID}] = role
	for _, p := range projects {
		r.projMembers[memberKey{parentID: p.ProjectID, userID: userID}] = p.Role
		r.projectOrg[p.ProjectID] = orgID
	}
	return nil
}

func (r *fakeMembershipRepo) ListProjectMembers(context.Context, string, corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.ProjectMember], error) {
	return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, nil
}

func (r *fakeMembershipRepo) AddProjectMember(_ context.Context, orgID, projectID, userID string, role resourcemanagerv1.ProjectRole) (*resourcemanagerv1.ProjectMember, error) {
	if _, ok := r.orgMembers[memberKey{parentID: orgID, userID: userID}]; !ok {
		return nil, biz.ErrNotOrganizationMember
	}
	k := memberKey{parentID: projectID, userID: userID}
	if _, exists := r.projMembers[k]; exists {
		return nil, biz.ErrAlreadyExists
	}
	r.projMembers[k] = role
	r.projectOrg[projectID] = orgID
	return &resourcemanagerv1.ProjectMember{
		Name:    resourcemanagerv1.NewProjectMemberName(projectID, userID).MustFormat(),
		Project: resourcemanagerv1.NewProjectName(projectID).MustFormat(),
		UserId:  proto.String(userID),
		Role:    role.Enum(),
	}, nil
}

func (r *fakeMembershipRepo) UpdateProjectMemberRole(_ context.Context, projectID, userID string, role resourcemanagerv1.ProjectRole) (*resourcemanagerv1.ProjectMember, resourcemanagerv1.ProjectRole, error) {
	k := memberKey{parentID: projectID, userID: userID}
	prev, ok := r.projMembers[k]
	if !ok {
		return nil, resourcemanagerv1.ProjectRole_PROJECT_ROLE_UNSPECIFIED, biz.ErrNotFound
	}
	r.projMembers[k] = role
	return &resourcemanagerv1.ProjectMember{
		Name:    resourcemanagerv1.NewProjectMemberName(projectID, userID).MustFormat(),
		Project: resourcemanagerv1.NewProjectName(projectID).MustFormat(),
		UserId:  proto.String(userID),
		Role:    role.Enum(),
	}, prev, nil
}

func (r *fakeMembershipRepo) RemoveProjectMember(_ context.Context, projectID, userID string) (resourcemanagerv1.ProjectRole, error) {
	k := memberKey{parentID: projectID, userID: userID}
	prev, ok := r.projMembers[k]
	if !ok {
		return resourcemanagerv1.ProjectRole_PROJECT_ROLE_UNSPECIFIED, biz.ErrNotFound
	}
	delete(r.projMembers, k)
	return prev, nil
}

func TestAuthzFailureCompensationRollbacks(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}
	fgaErr := errors.New("openfga unavailable")

	orgPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.Organization](resourcemanagerv1.OrganizationCRUDDescriptor())
	projPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.Project](resourcemanagerv1.ProjectCRUDDescriptor())

	t.Run("CreateOrganization rolls back DB row", func(t *testing.T) {
		orgRepo := newFakeOrgRepo()
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewOrganizationUsecase(orgRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := orgPlan.PrepareCreate(&resourcemanagerv1.Organization{
			DisplayName: proto.String("Acme Team"),
			Slug:        proto.String("acme-team"),
		})
		if err != nil {
			t.Fatal(err)
		}
		orgName := resourcemanagerv1.NewOrganizationName("org-1")
		_, err = uc.CreateOrganization(ctx, alice, orgName, prepared)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("CreateOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		if authzRepo.lastBindOrgID != "org-1" || authzRepo.lastBindOwnerID != alice.ID {
			t.Fatalf("BindOrganization args = (%q, %q), want (org-1, %q)", authzRepo.lastBindOrgID, authzRepo.lastBindOwnerID, alice.ID)
		}
		if !slices.Equal(orgRepo.hardDeletedOrgIDs, []string{"org-1"}) {
			t.Fatalf("hardDeletedOrgIDs = %v, want [org-1]", orgRepo.hardDeletedOrgIDs)
		}
		if len(orgRepo.orgs) != 0 {
			t.Fatalf("orgs map still contains rolled-back org: %v", orgRepo.orgs)
		}
	})

	t.Run("EnsurePersonalOrganization rolls back only newly created personal org", func(t *testing.T) {
		orgRepo := newFakeOrgRepo()
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewOrganizationUsecase(orgRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		_, err = uc.EnsurePersonalOrganization(ctx, alice, "Alice Personal")
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("EnsurePersonalOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		if len(orgRepo.hardDeletedOrgIDs) != 1 || len(orgRepo.orgs) != 0 || len(orgRepo.personalByOwner) != 0 {
			t.Fatalf("newly created personal org was not rolled back: deleted=%v orgs=%d", orgRepo.hardDeletedOrgIDs, len(orgRepo.orgs))
		}
	})

	t.Run("EnsurePersonalOrganization does not hard-delete concurrent or pre-existing personal org", func(t *testing.T) {
		existing := &resourcemanagerv1.Organization{
			Name:           resourcemanagerv1.NewOrganizationName("org-personal-1").MustFormat(),
			OrganizationId: "org-personal-1",
			Slug:           proto.String("personal-12345678"),
			DisplayName:    proto.String("Personal"),
			Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL,
			State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
			OwnerUserId:    alice.ID,
		}

		// Case 1: concurrent creation hit ErrAlreadyExists, then fallback GetPersonalByOwner found existing.
		orgRepo := newFakeOrgRepo()
		orgRepo.createRaceExisting = existing
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewOrganizationUsecase(orgRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := uc.EnsurePersonalOrganization(ctx, alice, "Alice"); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("concurrent EnsurePersonalOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		if len(orgRepo.hardDeletedOrgIDs) != 0 {
			t.Fatalf("unexpected hard-delete on concurrent personal org: %v", orgRepo.hardDeletedOrgIDs)
		}

		// Case 2: already present on initial GetPersonalByOwner lookup.
		if _, err := uc.EnsurePersonalOrganization(ctx, alice, "Alice"); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("existing EnsurePersonalOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		if len(orgRepo.hardDeletedOrgIDs) != 0 || orgRepo.personalByOwner[alice.ID] == nil {
			t.Fatalf("existing personal org should remain untouched: deleted=%v", orgRepo.hardDeletedOrgIDs)
		}
	})

	t.Run("CreateProject rolls back DB row", func(t *testing.T) {
		orgRepo := newFakeOrgRepo()
		orgRepo.orgs["org-1"] = &resourcemanagerv1.Organization{
			Name:           resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
			OrganizationId: "org-1",
			Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
			State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
		}
		projRepo := newFakeProjectRepo()
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewProjectUsecase(projRepo, orgRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := projPlan.PrepareCreate(&resourcemanagerv1.Project{
			DisplayName: proto.String("Core API"),
			Slug:        proto.String("core-api"),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = uc.CreateProject(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), resourcemanagerv1.NewProjectName("proj-1"), prepared)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("CreateProject() err = %v, want ErrDownstreamUnavailable", err)
		}
		if !slices.Equal(projRepo.hardDeletedIDs, []string{"proj-1"}) || len(projRepo.projects) != 0 {
			t.Fatalf("project not rolled back: deleted=%v remaining=%d", projRepo.hardDeletedIDs, len(projRepo.projects))
		}
	})

	newMembershipHarness := func(t *testing.T) (*biz.MembershipUsecase, *fakeMembershipRepo, *failingAuthzRepo) {
		t.Helper()
		orgRepo := newFakeOrgRepo()
		orgRepo.orgs["org-1"] = &resourcemanagerv1.Organization{
			Name:           resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
			OrganizationId: "org-1",
			Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
			State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
		}
		projRepo := newFakeProjectRepo()
		for _, pid := range []string{"proj-1", "proj-2"} {
			projRepo.projects[pid] = &resourcemanagerv1.Project{
				Name:      resourcemanagerv1.NewProjectName(pid).MustFormat(),
				ProjectId: pid,
				Parent:    resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
				State:     resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE,
			}
		}
		memberRepo := newFakeMembershipRepo()
		memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "alice"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewMembershipUsecase(memberRepo, orgRepo, projRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		return uc, memberRepo, authzRepo
	}

	t.Run("AddOrganizationMember rolls back DB insert", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		_, err := uc.AddOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), "bob", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("AddOrganizationMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if _, ok := memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}]; ok {
			t.Fatal("bob org membership was not rolled back")
		}
	})

	t.Run("UpdateOrganizationMember restores previous role", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER

		_, err := uc.UpdateOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationMemberName("org-1", "bob"), resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UpdateOrganizationMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if got := memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}]; got != resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER {
			t.Fatalf("bob org role after rollback = %v, want MEMBER", got)
		}
	})

	t.Run("RemoveOrganizationMember restores org and project memberships", func(t *testing.T) {
		uc, memberRepo, authzRepo := newMembershipHarness(t)
		memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER
		memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}] = resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR
		memberRepo.projectOrg["proj-1"] = "org-1"
		memberRepo.projMembers[memberKey{parentID: "proj-2", userID: "bob"}] = resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER
		memberRepo.projectOrg["proj-2"] = "org-1"

		err := uc.RemoveOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationMemberName("org-1", "bob"))
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("RemoveOrganizationMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if !slices.Equal(authzRepo.lastRemovedProjectIDs, []string{"proj-1", "proj-2"}) {
			t.Fatalf("RemoveOrganizationRoles projectIDs = %v, want [proj-1 proj-2]", authzRepo.lastRemovedProjectIDs)
		}
		if memberRepo.restoreCalls != 1 {
			t.Fatalf("RestoreOrganizationMember calls = %d, want 1", memberRepo.restoreCalls)
		}
		if got := memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}]; got != resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER {
			t.Fatalf("restored org role = %v, want MEMBER", got)
		}
		if got := memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}]; got != resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR {
			t.Fatalf("restored proj-1 role = %v, want EDITOR", got)
		}
		if got := memberRepo.projMembers[memberKey{parentID: "proj-2", userID: "bob"}]; got != resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER {
			t.Fatalf("restored proj-2 role = %v, want VIEWER", got)
		}
	})

	t.Run("AddProjectMember rolls back DB insert", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER

		_, err := uc.AddProjectMember(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("AddProjectMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if _, ok := memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}]; ok {
			t.Fatal("bob project membership was not rolled back")
		}
	})

	t.Run("UpdateProjectMember restores previous role", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER
		memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}] = resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER
		memberRepo.projectOrg["proj-1"] = "org-1"

		_, err := uc.UpdateProjectMember(ctx, alice, resourcemanagerv1.NewProjectMemberName("proj-1", "bob"), resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UpdateProjectMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if got := memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}]; got != resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER {
			t.Fatalf("bob project role after rollback = %v, want VIEWER", got)
		}
	})

	t.Run("RemoveProjectMember restores previous project membership", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		memberRepo.orgMembers[memberKey{parentID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER
		memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}] = resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR
		memberRepo.projectOrg["proj-1"] = "org-1"

		err := uc.RemoveProjectMember(ctx, alice, resourcemanagerv1.NewProjectMemberName("proj-1", "bob"))
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("RemoveProjectMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if got := memberRepo.projMembers[memberKey{parentID: "proj-1", userID: "bob"}]; got != resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR {
			t.Fatalf("bob project role after rollback = %v, want EDITOR", got)
		}
	})
}
