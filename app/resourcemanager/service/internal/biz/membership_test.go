package biz_test

import (
	"errors"
	"slices"
	"testing"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
)

func TestMembershipConversionsAndMemberIDs(t *testing.T) {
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

	t.Run("ProjectRole and NormalizeProjectRoles", func(t *testing.T) {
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

		stored, err := biz.ProjectRolesToStorage([]resourcemanagerv1.ProjectRole{
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
		})
		if err != nil || !slices.Equal(stored, []string{"admin", "editor", "viewer"}) {
			t.Fatalf("ProjectRolesToStorage() = (%v, %v), want [admin editor viewer]", stored, err)
		}
		roundTrip, err := biz.ProjectRolesFromStorage([]string{"viewer", "admin", "viewer"})
		if err != nil || !slices.Equal(roundTrip, []resourcemanagerv1.ProjectRole{
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
		}) {
			t.Fatalf("ProjectRolesFromStorage() = (%v, %v)", roundTrip, err)
		}
		if _, err := biz.NormalizeProjectRoles(nil); !errors.Is(err, biz.ErrInvalidArgument) {
			t.Fatalf("NormalizeProjectRoles(nil) err = %v, want ErrInvalidArgument", err)
		}
		if _, err := biz.NormalizeProjectRoles([]resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_UNSPECIFIED}); !errors.Is(err, biz.ErrInvalidArgument) {
			t.Fatalf("NormalizeProjectRoles(UNSPECIFIED) err = %v, want ErrInvalidArgument", err)
		}
	})

	t.Run("MemberActorType and Format/ParseProjectMemberID", func(t *testing.T) {
		humanRaw, err := biz.MemberActorTypeToStorage(resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN)
		if err != nil || humanRaw != string(security.ActorTypeHuman) {
			t.Fatalf("MemberActorTypeToStorage(HUMAN) = (%q, %v)", humanRaw, err)
		}
		saRaw, err := biz.MemberActorTypeToStorage(resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT)
		if err != nil || saRaw != string(security.ActorTypeServiceAccount) {
			t.Fatalf("MemberActorTypeToStorage(SERVICE_ACCOUNT) = (%q, %v)", saRaw, err)
		}
		if sub, err := biz.MemberOpenFGASubject(resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "sa-01"); err != nil || sub != "service_account:sa-01" {
			t.Fatalf("MemberOpenFGASubject(SERVICE_ACCOUNT) = (%q, %v), want service_account:sa-01", sub, err)
		}

		for _, tc := range []struct {
			actorType resourcemanagerv1.MemberActorType
			actorID   string
			wantSeg   string
		}{
			{resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN, "usr_alice-1", "human-usr_alice-1"},
			{resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "01j9sa001", "service_account-01j9sa001"},
		} {
			seg, err := biz.FormatProjectMemberID(tc.actorType, tc.actorID)
			if err != nil || seg != tc.wantSeg {
				t.Fatalf("FormatProjectMemberID(%v, %q) = (%q, %v), want %q", tc.actorType, tc.actorID, seg, err, tc.wantSeg)
			}
			gotType, gotID, err := biz.ParseProjectMemberID(seg)
			if err != nil || gotType != tc.actorType || gotID != tc.actorID {
				t.Fatalf("ParseProjectMemberID(%q) = (%v, %q, %v)", seg, gotType, gotID, err)
			}
		}

		for _, invalid := range []string{
			"",
			"alice",
			"human-",
			"service_account-",
			"service-abc",
			"human:alice",
			"service_account:01",
			"human-a/b",
			"human-a b",
		} {
			if _, _, err := biz.ParseProjectMemberID(invalid); err == nil {
				t.Fatalf("ParseProjectMemberID(%q) succeeded, want error", invalid)
			}
		}
	})
}

func TestMembershipCompensationRollbacks(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}
	fgaErr := errors.New("openfga unavailable")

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
		memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "alice"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER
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
		if _, ok := memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}]; ok {
			t.Fatal("bob org membership was not rolled back")
		}
	})

	t.Run("UpdateOrganizationMember restores previous role", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER

		_, err := uc.UpdateOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationMemberName("org-1", "bob"), resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UpdateOrganizationMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if got := memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}]; got != resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER {
			t.Fatalf("bob org role after rollback = %v, want MEMBER", got)
		}
	})

	t.Run("RemoveOrganizationMember restores org and project memberships", func(t *testing.T) {
		uc, memberRepo, authzRepo := newMembershipHarness(t)
		humanType := resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN
		memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER
		memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}] = []resourcemanagerv1.ProjectRole{
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
		}
		memberRepo.projectOrg["proj-1"] = "org-1"
		memberRepo.projMembers[projMemberKey{projectID: "proj-2", actorType: humanType, actorID: "bob"}] = []resourcemanagerv1.ProjectRole{
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
		}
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
		if got := memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}]; got != resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER {
			t.Fatalf("restored org role = %v, want MEMBER", got)
		}
		if got := memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}]; !slices.Equal(got, []resourcemanagerv1.ProjectRole{
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
		}) {
			t.Fatalf("restored proj-1 roles = %v, want [EDITOR VIEWER]", got)
		}
	})

	t.Run("AddProjectMember rolls back DB insert", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		humanType := resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN
		memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER

		_, err := uc.AddProjectMember(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), humanType, "bob", []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER})
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("AddProjectMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if _, ok := memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}]; ok {
			t.Fatal("bob project membership was not rolled back")
		}
	})

	t.Run("UpdateProjectMember restores previous roles", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		humanType := resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN
		memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER
		memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}] = []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER}
		memberRepo.projectOrg["proj-1"] = "org-1"

		_, err := uc.UpdateProjectMember(
			ctx,
			alice,
			resourcemanagerv1.NewProjectMemberName("proj-1", "human-bob"),
			humanType,
			"bob",
			[]resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR, resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN},
		)
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UpdateProjectMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if got := memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}]; !slices.Equal(got, []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER}) {
			t.Fatalf("bob project roles after rollback = %v, want [VIEWER]", got)
		}
	})

	t.Run("RemoveProjectMember restores previous project membership", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		humanType := resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN
		memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "bob"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER
		memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}] = []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR}
		memberRepo.projectOrg["proj-1"] = "org-1"

		err := uc.RemoveProjectMember(ctx, alice, resourcemanagerv1.NewProjectMemberName("proj-1", "human-bob"), humanType, "bob")
		if !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("RemoveProjectMember() err = %v, want ErrDownstreamUnavailable", err)
		}
		if got := memberRepo.projMembers[projMemberKey{projectID: "proj-1", actorType: humanType, actorID: "bob"}]; !slices.Equal(got, []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR}) {
			t.Fatalf("bob project roles after rollback = %v, want [EDITOR]", got)
		}
	})
}
