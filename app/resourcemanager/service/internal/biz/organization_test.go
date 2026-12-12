package biz_test

import (
	"errors"
	"slices"
	"testing"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	corecrud "github.com/Servora-Kit/servora/crud"
	"google.golang.org/protobuf/proto"
)

func TestOrganizationStorageConversions(t *testing.T) {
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
}

func TestOrganizationCompensationRollbacks(t *testing.T) {
	ctx := t.Context()
	authorizer := newAllowAllAuthorizer(t)
	alice := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}
	fgaErr := errors.New("openfga unavailable")
	orgPlan := corecrud.MustBuildResourcePlan[*resourcemanagerv1.Organization](resourcemanagerv1.OrganizationCRUDDescriptor())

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

		if _, err := uc.EnsurePersonalOrganization(ctx, alice, "Alice"); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("existing EnsurePersonalOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		if len(orgRepo.hardDeletedOrgIDs) != 0 || orgRepo.personalByOwner[alice.ID] == nil {
			t.Fatalf("existing personal org should remain untouched: deleted=%v", orgRepo.hardDeletedOrgIDs)
		}
	})

	t.Run("FreezeOrganization and UnfreezeOrganization roll back DB state and freeze_reason on OpenFGA failure", func(t *testing.T) {
		ops := security.Actor{Type: security.ActorTypeHuman, ID: "ops"}
		orgRepo := newFakeOrgRepo()
		orgRepo.orgs["org-freeze"] = &resourcemanagerv1.Organization{
			Name:           resourcemanagerv1.NewOrganizationName("org-freeze").MustFormat(),
			OrganizationId: "org-freeze",
			Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
			State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
			Etag:           `W/"v1"`,
		}
		authzRepo := &failingAuthzRepo{setOrgFrozenErr: fgaErr}
		uc, err := biz.NewOrganizationUsecase(orgRepo, authzRepo, authorizer)
		if err != nil {
			t.Fatal(err)
		}

		orgName := resourcemanagerv1.NewOrganizationName("org-freeze")
		if _, err := uc.FreezeOrganization(ctx, ops, orgName, "billing overdue", ""); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("FreezeOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		afterFailedFreeze := orgRepo.orgs["org-freeze"]
		if afterFailedFreeze.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE || afterFailedFreeze.GetFreezeReason() != "" {
			t.Fatalf("FreezeOrganization rollback left unexpected org state: %+v", afterFailedFreeze)
		}

		authzRepo.setOrgFrozenErr = nil
		frozen, err := uc.FreezeOrganization(ctx, ops, orgName, "compliance hold", "")
		if err != nil {
			t.Fatalf("FreezeOrganization() error = %v", err)
		}
		if !authzRepo.orgFrozen["org-freeze"] {
			t.Fatal("expected orgFrozen[org-freeze] = true")
		}

		authzRepo.setOrgFrozenErr = fgaErr
		if _, err := uc.UnfreezeOrganization(ctx, ops, orgName, frozen.GetEtag()); !errors.Is(err, biz.ErrDownstreamUnavailable) {
			t.Fatalf("UnfreezeOrganization() err = %v, want ErrDownstreamUnavailable", err)
		}
		afterFailedUnfreeze := orgRepo.orgs["org-freeze"]
		if afterFailedUnfreeze.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN ||
			afterFailedUnfreeze.GetFreezeReason() != "compliance hold" {
			t.Fatalf("UnfreezeOrganization failed to restore original frozen state and freeze_reason: %+v", afterFailedUnfreeze)
		}
	})
}
