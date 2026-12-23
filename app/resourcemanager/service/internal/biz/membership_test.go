package biz_test

import (
	"errors"
	"slices"
	"testing"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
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
		saRepo := newFakeServiceAccountRepo()
		userClient := newFakeIdentityUserClient()
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewMembershipUsecase(memberRepo, orgRepo, projRepo, saRepo, userClient, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		return uc, memberRepo, authzRepo
	}

	t.Run("AddOrganizationMember rolls back DB insert", func(t *testing.T) {
		uc, memberRepo, _ := newMembershipHarness(t)
		_, err := uc.AddOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), "bob", "", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER)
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

func TestMembershipEmailLookupAndDisplayEnrichment(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}

	orgRepo := newFakeOrgRepo()
	orgRepo.orgs["org-1"] = &resourcemanagerv1.Organization{
		Name:           resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
		OrganizationId: "org-1",
		Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
		State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
	}
	projRepo := newFakeProjectRepo()
	projRepo.projects["proj-1"] = &resourcemanagerv1.Project{
		Name:      resourcemanagerv1.NewProjectName("proj-1").MustFormat(),
		ProjectId: "proj-1",
		Parent:    resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
		State:     resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE,
	}
	memberRepo := newFakeMembershipRepo()
	memberRepo.orgMembers[orgMemberKey{orgID: "org-1", userID: "alice"}] = resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER

	saRepo := newFakeServiceAccountRepo()
	saRepo.accounts["01938sa01"] = &resourcemanagerv1.ServiceAccount{
		Name:             resourcemanagerv1.NewServiceAccountName("proj-1", "01938sa01").MustFormat(),
		ServiceAccountId: "01938sa01",
		Parent:           resourcemanagerv1.NewProjectName("proj-1").MustFormat(),
		AccountId:        "ci-deployer",
		DisplayName:      proto.String("CI Deployer"),
		State:            resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE,
	}

	userClient := newFakeIdentityUserClient()
	userClient.users["alice"] = &identityv1.User{
		UserId: "alice",
		Email:  proto.String("alice@plateau.dev"),
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE,
		Profile: &identityv1.UserProfile{
			Name:    proto.String("Alice Chen"),
			Picture: proto.String("https://cdn.plateau.dev/alice.png"),
		},
	}
	userClient.users["bob"] = &identityv1.User{
		UserId: "bob",
		Email:  proto.String("bob@plateau.dev"),
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE,
		Profile: &identityv1.UserProfile{
			Nickname: proto.String("Bobby"),
		},
	}
	userClient.users["pending"] = &identityv1.User{
		UserId: "pending",
		Email:  proto.String("pending@plateau.dev"),
		Status: identityv1.UserStatus_USER_STATUS_PENDING_EMAIL_VERIFICATION,
	}
	userClient.users["deleted"] = &identityv1.User{
		UserId:     "deleted",
		Email:      proto.String("deleted@plateau.dev"),
		Status:     identityv1.UserStatus_USER_STATUS_ACTIVE,
		DeleteTime: timestamppb.Now(),
	}

	uc, err := biz.NewMembershipUsecase(memberRepo, orgRepo, projRepo, saRepo, userClient, &failingAuthzRepo{}, authorizer)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Add by exact normalized email resolves active user and populates display fields.
	added, err := uc.AddOrganizationMember(
		ctx,
		alice,
		resourcemanagerv1.NewOrganizationName("org-1"),
		"",
		"  BOB@Plateau.Dev ",
		resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN,
	)
	if err != nil {
		t.Fatalf("AddOrganizationMember(email) err = %v", err)
	}
	if added.GetUserId() != "bob" || added.GetEmail() != "bob@plateau.dev" || added.GetDisplayName() != "Bobby" {
		t.Fatalf("added org member = %+v", added)
	}

	// 2. Unknown, pending, deleted, empty, or conflicting user_id+email are rejected properly.
	for _, mail := range []string{"nobody@plateau.dev", "pending@plateau.dev", "deleted@plateau.dev"} {
		if _, err := uc.AddOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), "", mail, resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER); !errors.Is(err, biz.ErrUserNotFound) {
			t.Fatalf("AddOrganizationMember(%q) err = %v, want ErrUserNotFound", mail, err)
		}
	}
	if _, err := uc.AddOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), "", "", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER); !errors.Is(err, biz.ErrInvalidArgument) {
		t.Fatalf("AddOrganizationMember(empty) err = %v, want ErrInvalidArgument", err)
	}
	if _, err := uc.AddOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), "alice", "bob@plateau.dev", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER); !errors.Is(err, biz.ErrInvalidArgument) {
		t.Fatalf("AddOrganizationMember(mismatch) err = %v, want ErrInvalidArgument", err)
	}

	// 3. Project members enrich both human users and service accounts.
	_, err = uc.AddProjectMember(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN, "bob", []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR})
	if err != nil {
		t.Fatalf("AddProjectMember(human) err = %v", err)
	}
	saMember, err := uc.AddProjectMember(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "01938sa01", []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER})
	if err != nil {
		t.Fatalf("AddProjectMember(sa) err = %v", err)
	}
	if saMember.GetAccountId() != "ci-deployer" || saMember.GetDisplayName() != "CI Deployer" {
		t.Fatalf("saMember display = %+v", saMember)
	}

	projList, err := uc.ListProjectMembers(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), corecrud.ListQuery{})
	if err != nil || len(projList.Items()) != 2 {
		t.Fatalf("ListProjectMembers() = (%d, %v)", len(projList.Items()), err)
	}

	// 4. Read-path graceful degradation when Identity is temporarily unreachable.
	userClient.listErr = errors.New("identity unreachable")
	orgList, err := uc.ListOrganizationMembers(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), corecrud.ListQuery{})
	if err != nil || len(orgList.Items()) != 2 {
		t.Fatalf("ListOrganizationMembers() degraded = (%d, %v), want 2 items without error", len(orgList.Items()), err)
	}
	if _, err := uc.AddOrganizationMember(ctx, alice, resourcemanagerv1.NewOrganizationName("org-1"), "", "bob@plateau.dev", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER); !errors.Is(err, biz.ErrDownstreamUnavailable) {
		t.Fatalf("AddOrganizationMember(email) during outage err = %v, want ErrDownstreamUnavailable", err)
	}
}

func TestMembershipServiceActorProjectRoleAuthorization(t *testing.T) {
	ctx := t.Context()
	authorizer := newCheckAuthorizer(t, func(user, relation, object string) bool {
		return user == "service:controller" &&
			relation == biz.RelationServiceManageServiceAccounts &&
			object == "platform:default"
	})
	controllerActor := security.Actor{Type: security.ActorTypeService, ID: "controller"}
	otherService := security.Actor{Type: security.ActorTypeService, ID: "other"}

	orgRepo := newFakeOrgRepo()
	orgRepo.orgs["org-1"] = &resourcemanagerv1.Organization{
		Name:           resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
		OrganizationId: "org-1",
		Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
		State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
	}
	projRepo := newFakeProjectRepo()
	projRepo.projects["proj-1"] = &resourcemanagerv1.Project{
		Name:      resourcemanagerv1.NewProjectName("proj-1").MustFormat(),
		ProjectId: "proj-1",
		Parent:    resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
		State:     resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE,
	}
	saRepo := newFakeServiceAccountRepo()
	saRepo.accounts["sa-1"] = &resourcemanagerv1.ServiceAccount{
		Name:             resourcemanagerv1.NewServiceAccountName("proj-1", "sa-1").MustFormat(),
		ServiceAccountId: "sa-1",
		Parent:           resourcemanagerv1.NewProjectName("proj-1").MustFormat(),
		AccountId:        "devops-registry",
		State:            resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE,
	}
	uc, err := biz.NewMembershipUsecase(
		newFakeMembershipRepo(), orgRepo, projRepo, saRepo, newFakeIdentityUserClient(), &failingAuthzRepo{}, authorizer,
	)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := uc.AddProjectMember(
		ctx, otherService, resourcemanagerv1.NewProjectName("proj-1"),
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "sa-1",
		[]resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
	); err == nil {
		t.Fatal("AddProjectMember(unauthorized service) succeeded, want permission denied")
	}

	member, err := uc.AddProjectMember(
		ctx, controllerActor, resourcemanagerv1.NewProjectName("proj-1"),
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "sa-1",
		[]resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
	)
	if err != nil || len(member.GetRoles()) != 1 {
		t.Fatalf("AddProjectMember(controller) = (%+v, %v)", member, err)
	}

	memberName := resourcemanagerv1.NewProjectMemberName("proj-1", "service_account-sa-1")
	if _, err := uc.UpdateProjectMember(
		ctx, otherService, memberName,
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "sa-1",
		[]resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
	); err == nil {
		t.Fatal("UpdateProjectMember(unauthorized service) succeeded, want permission denied")
	}
	updated, err := uc.UpdateProjectMember(
		ctx, controllerActor, memberName,
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, "sa-1",
		[]resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
	)
	if err != nil || !slices.Equal(updated.GetRoles(), []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR}) {
		t.Fatalf("UpdateProjectMember(controller) = (%+v, %v)", updated, err)
	}
}
