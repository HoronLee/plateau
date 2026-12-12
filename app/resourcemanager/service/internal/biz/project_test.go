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
)

func TestProjectCompensationRollbacks(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}
	fgaErr := errors.New("openfga unavailable")
	projPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.Project](resourcemanagerv1.ProjectCRUDDescriptor())

	t.Run("CreateProject rolls back DB row", func(t *testing.T) {
		orgRepo := newFakeOrgRepo()
		orgRepo.orgs["org-1"] = &resourcemanagerv1.Organization{
			Name:           resourcemanagerv1.NewOrganizationName("org-1").MustFormat(),
			OrganizationId: "org-1",
			Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
			State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
		}
		projRepo := newFakeProjectRepo()
		saRepo := newFakeServiceAccountRepo()
		idRepo := newFakeIdentityOAuthRepo()
		authzRepo := &failingAuthzRepo{err: fgaErr}
		uc, err := biz.NewProjectUsecase(projRepo, orgRepo, saRepo, idRepo, authzRepo, authorizer)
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

	t.Run("DeleteProject and UndeleteProject compensate partial Identity cascade failures", func(t *testing.T) {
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
			Etag:      `W/"initial"`,
		}
		saRepo := newFakeServiceAccountRepo()
		for _, id := range []string{"sa-1", "sa-2"} {
			saRepo.accounts[id] = &resourcemanagerv1.ServiceAccount{
				Name:             resourcemanagerv1.NewServiceAccountName("proj-1", id).MustFormat(),
				ServiceAccountId: id,
				Parent:           resourcemanagerv1.NewProjectName("proj-1").MustFormat(),
				AccountId:        id,
				Oauth2ClientId:   "sa_" + id,
				State:            resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE,
			}
		}
		idRepo := newFakeIdentityOAuthRepo()
		idRepo.clientStatuses["oauthClients/sa_sa-1"] = identityv1.ClientStatus_CLIENT_STATUS_ACTIVE
		idRepo.clientStatuses["oauthClients/sa_sa-2"] = identityv1.ClientStatus_CLIENT_STATUS_ACTIVE
		idRepo.failDisableName = "oauthClients/sa_sa-2"

		authzRepo := &failingAuthzRepo{setProjectDeletedErr: fgaErr}
		uc, err := biz.NewProjectUsecase(projRepo, orgRepo, saRepo, idRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}

		if _, err := uc.DeleteProject(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), ""); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("DeleteProject(fga fail) err = %v, want ErrDownstreamUnavailable", err)
		}
		if projRepo.projects["proj-1"].GetDeleteTime() != nil {
			t.Fatal("DeleteProject failed to restore active project state after OpenFGA failure")
		}

		authzRepo.setProjectDeletedErr = nil
		if _, err := uc.DeleteProject(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), ""); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("DeleteProject() err = %v, want ErrDownstreamUnavailable", err)
		}
		if projRepo.projects["proj-1"].GetDeleteTime() != nil {
			t.Fatal("DeleteProject failed to restore active project state after Identity failure")
		}
		if authzRepo.projectDeleted["proj-1"] {
			t.Fatal("DeleteProject failed to clear OpenFGA deleted tuple after Identity failure")
		}
		if idRepo.clientStatuses["oauthClients/sa_sa-1"] != identityv1.ClientStatus_CLIENT_STATUS_ACTIVE {
			t.Fatal("DeleteProject failed to re-enable previously paused sa-1")
		}

		idRepo.failDisableName = ""
		deleted, err := uc.DeleteProject(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), "")
		if err != nil {
			t.Fatalf("DeleteProject() error = %v", err)
		}
		if !authzRepo.projectDeleted["proj-1"] {
			t.Fatal("expected projectDeleted[proj-1] = true after DeleteProject")
		}

		authzRepo.setProjectDeletedErr = fgaErr
		if _, err := uc.UndeleteProject(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), deleted.GetEtag()); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UndeleteProject(fga fail) err = %v, want ErrDownstreamUnavailable", err)
		}
		if projRepo.projects["proj-1"].GetDeleteTime() == nil {
			t.Fatal("UndeleteProject failed to soft-delete project back after OpenFGA failure")
		}
		deletedEtag := projRepo.projects["proj-1"].GetEtag()

		authzRepo.setProjectDeletedErr = nil
		idRepo.failEnableName = "oauthClients/sa_sa-2"
		if _, err := uc.UndeleteProject(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), deletedEtag); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UndeleteProject() err = %v, want ErrDownstreamUnavailable", err)
		}
		if projRepo.projects["proj-1"].GetDeleteTime() == nil {
			t.Fatal("UndeleteProject failed to soft-delete project back after Identity failure")
		}
		if !authzRepo.projectDeleted["proj-1"] {
			t.Fatal("UndeleteProject failed to restore OpenFGA deleted tuple after Identity failure")
		}
		if idRepo.clientStatuses["oauthClients/sa_sa-1"] != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
			t.Fatal("UndeleteProject failed to re-disable previously resumed sa-1")
		}
	})
}
