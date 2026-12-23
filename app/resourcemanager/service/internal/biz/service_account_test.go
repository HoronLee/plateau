package biz_test

import (
	"errors"
	"strings"
	"testing"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/proto"
)

func TestServiceAccountStateConversions(t *testing.T) {
	for _, tc := range []struct {
		enum resourcemanagerv1.ServiceAccountState
		raw  string
	}{
		{resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE, biz.ServiceAccountStateActive},
		{resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED, biz.ServiceAccountStateDisabled},
	} {
		raw, err := biz.ServiceAccountStateToStorage(tc.enum)
		if err != nil || raw != tc.raw {
			t.Fatalf("ServiceAccountStateToStorage(%v) = (%q, %v)", tc.enum, raw, err)
		}
		got, err := biz.ServiceAccountStateFromStorage(raw)
		if err != nil || got != tc.enum {
			t.Fatalf("ServiceAccountStateFromStorage(%q) = (%v, %v)", raw, got, err)
		}
	}
	if _, err := biz.ServiceAccountStateToStorage(resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_UNSPECIFIED); !errors.Is(err, biz.ErrInvalidArgument) {
		t.Fatalf("ServiceAccountStateToStorage(UNSPECIFIED) err = %v, want ErrInvalidArgument", err)
	}
}

func TestServiceAccountCompensationRollbacks(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}
	saPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.ServiceAccount](resourcemanagerv1.ServiceAccountCRUDDescriptor())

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
	idRepo := newFakeIdentityOAuthRepo()
	idRepo.registerErr = errors.New("identity unavailable")
	uc, err := biz.NewServiceAccountUsecase(
		saRepo, projRepo, orgRepo, idRepo, &failingAuthzRepo{}, authorizer,
		&jwtconfpb.JwtAuthnConfig{Audience: "https://api.plateau.test"},
	)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := saPlan.PrepareCreate(&resourcemanagerv1.ServiceAccount{
		DisplayName: proto.String("CI Runner"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = uc.CreateServiceAccount(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), "ci-runner", prepared)
	if !errors.Is(err, biz.ErrDownstreamUnavailable) {
		t.Fatalf("CreateServiceAccount() err = %v, want ErrDownstreamUnavailable", err)
	}
	if len(saRepo.hardDeletedIDs) != 1 || len(saRepo.accounts) != 0 {
		t.Fatalf("service account not rolled back: deleted=%v remaining=%d", saRepo.hardDeletedIDs, len(saRepo.accounts))
	}
}

func TestServiceAccountAccountIDValidation(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}
	saPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.ServiceAccount](resourcemanagerv1.ServiceAccountCRUDDescriptor())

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
	idRepo := newFakeIdentityOAuthRepo()
	uc, err := biz.NewServiceAccountUsecase(
		saRepo, projRepo, orgRepo, idRepo, &failingAuthzRepo{}, authorizer,
		&jwtconfpb.JwtAuthnConfig{Audience: "https://api.plateau.test"},
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, badID := range []string{"", "a", "1ab", "ab-", "A1", "a" + strings.Repeat("b", 63)} {
		prepared, prepErr := saPlan.PrepareCreate(&resourcemanagerv1.ServiceAccount{})
		if prepErr != nil {
			t.Fatal(prepErr)
		}
		if _, err := uc.CreateServiceAccount(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), badID, prepared); !errors.Is(err, biz.ErrInvalidArgument) {
			t.Fatalf("CreateServiceAccount(%q) err = %v, want ErrInvalidArgument", badID, err)
		}
	}

	for _, validID := range []string{"ab", "a1", "ci-bot", "a" + strings.Repeat("b", 62)} {
		prepared, prepErr := saPlan.PrepareCreate(&resourcemanagerv1.ServiceAccount{})
		if prepErr != nil {
			t.Fatal(prepErr)
		}
		created, err := uc.CreateServiceAccount(ctx, alice, resourcemanagerv1.NewProjectName("proj-1"), validID, prepared)
		if err != nil {
			t.Fatalf("CreateServiceAccount(%q) unexpected err = %v", validID, err)
		}
		if created.GetAccountId() != validID || created.GetServiceAccountId() == "" || created.GetServiceAccountId() == validID {
			t.Fatalf("CreateServiceAccount(%q) = %+v", validID, created)
		}
	}
}

func TestServiceAccountServiceActorAuthorization(t *testing.T) {
	ctx := t.Context()
	authorizer := newCheckAuthorizer(t, func(user, relation, object string) bool {
		return user == "service:controller" &&
			relation == biz.RelationServiceManageServiceAccounts &&
			object == "platform:default"
	})
	controllerActor := security.Actor{Type: security.ActorTypeService, ID: "controller"}
	otherService := security.Actor{Type: security.ActorTypeService, ID: "other"}
	saPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.ServiceAccount](resourcemanagerv1.ServiceAccountCRUDDescriptor())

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
	idRepo := newFakeIdentityOAuthRepo()
	uc, err := biz.NewServiceAccountUsecase(
		saRepo, projRepo, orgRepo, idRepo, &failingAuthzRepo{}, authorizer,
		&jwtconfpb.JwtAuthnConfig{Audience: "https://api.plateau.test"},
	)
	if err != nil {
		t.Fatal(err)
	}

	prepared, err := saPlan.PrepareCreate(&resourcemanagerv1.ServiceAccount{
		DisplayName: proto.String("DevOps Registry"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateServiceAccount(ctx, otherService, resourcemanagerv1.NewProjectName("proj-1"), "devops-registry", prepared); err == nil {
		t.Fatal("CreateServiceAccount(unauthorized service) succeeded, want permission denied")
	}

	created, err := uc.CreateServiceAccount(ctx, controllerActor, resourcemanagerv1.NewProjectName("proj-1"), "devops-registry", prepared)
	if err != nil {
		t.Fatalf("CreateServiceAccount(controller) err = %v", err)
	}
	saName := resourcemanagerv1.NewServiceAccountName("proj-1", created.GetServiceAccountId())

	if _, _, err := uc.IssueServiceAccountKey(ctx, otherService, saName, "managed", nil); err == nil {
		t.Fatal("IssueServiceAccountKey(unauthorized service) succeeded, want permission denied")
	}
	key, secretValue, err := uc.IssueServiceAccountKey(ctx, controllerActor, saName, "managed", nil)
	if err != nil || key.GetKeyId() == "" || secretValue == "" {
		t.Fatalf("IssueServiceAccountKey(controller) = (%+v, %q, %v)", key, secretValue, err)
	}

	keyName := resourcemanagerv1.NewServiceAccountKeyName("proj-1", created.GetServiceAccountId(), key.GetKeyId())
	if err := uc.DeleteServiceAccountKey(ctx, otherService, keyName); err == nil {
		t.Fatal("DeleteServiceAccountKey(unauthorized service) succeeded, want permission denied")
	}
	if err := uc.DeleteServiceAccountKey(ctx, controllerActor, keyName); err != nil {
		t.Fatalf("DeleteServiceAccountKey(controller) err = %v", err)
	}
}
