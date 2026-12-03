package biz

import (
	"context"
	"slices"
	"testing"

	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type stubIdentityProviderRepo struct {
	calls         int
	lastCreate    *identityv1.CreateIdentityProviderRequest
	lastGet       *identityv1.GetIdentityProviderRequest
	lastList      *identityv1.ListIdentityProvidersRequest
	lastUpdate    *identityv1.UpdateIdentityProviderRequest
	lastDisable   *identityv1.DisableIdentityProviderRequest
	lastEnable    *identityv1.EnableIdentityProviderRequest
	lastDelete    *identityv1.DeleteIdentityProviderRequest
	createResp    *identityv1.IdentityProvider
	getResp       *identityv1.IdentityProvider
	listResp      *identityv1.ListIdentityProvidersResponse
	updateResp    *identityv1.IdentityProvider
	disableResp   *identityv1.IdentityProvider
	enableResp    *identityv1.IdentityProvider
	downstreamErr error
}

func (s *stubIdentityProviderRepo) CreateIdentityProvider(_ context.Context, req *identityv1.CreateIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	s.calls++
	s.lastCreate = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.createResp, nil
}

func (s *stubIdentityProviderRepo) GetIdentityProvider(_ context.Context, req *identityv1.GetIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	s.calls++
	s.lastGet = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.getResp, nil
}

func (s *stubIdentityProviderRepo) ListIdentityProviders(_ context.Context, req *identityv1.ListIdentityProvidersRequest) (*identityv1.ListIdentityProvidersResponse, error) {
	s.calls++
	s.lastList = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.listResp, nil
}

func (s *stubIdentityProviderRepo) UpdateIdentityProvider(_ context.Context, req *identityv1.UpdateIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	s.calls++
	s.lastUpdate = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.updateResp, nil
}

func (s *stubIdentityProviderRepo) DisableIdentityProvider(_ context.Context, req *identityv1.DisableIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	s.calls++
	s.lastDisable = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.disableResp, nil
}

func (s *stubIdentityProviderRepo) EnableIdentityProvider(_ context.Context, req *identityv1.EnableIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	s.calls++
	s.lastEnable = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.enableResp, nil
}

func (s *stubIdentityProviderRepo) DeleteIdentityProvider(_ context.Context, req *identityv1.DeleteIdentityProviderRequest) error {
	s.calls++
	s.lastDelete = req
	return s.downstreamErr
}

func TestIdentityProviderUsecaseOrchestrationAndGuards(t *testing.T) {
	if _, err := NewIdentityProviderUsecase(nil); err == nil {
		t.Fatal("NewIdentityProviderUsecase(nil) succeeded, want error")
	}

	total := int64(1)
	repo := &stubIdentityProviderRepo{
		listResp: &identityv1.ListIdentityProvidersResponse{
			IdentityProviders: []*identityv1.IdentityProvider{{Name: "identityProviders/google", IdpId: "google"}},
			NextPageToken:     "cursor-next",
			TotalSize:         &total,
		},
		getResp:     &identityv1.IdentityProvider{Name: "identityProviders/google", IdpId: "google"},
		createResp:  &identityv1.IdentityProvider{Name: "identityProviders/google", IdpId: "google"},
		updateResp:  &identityv1.IdentityProvider{Name: "identityProviders/google", DisplayName: proto.String("Google Workspace")},
		disableResp: &identityv1.IdentityProvider{Name: "identityProviders/google", Status: identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED},
		enableResp:  &identityv1.IdentityProvider{Name: "identityProviders/google", Status: identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE},
	}

	uc, err := NewIdentityProviderUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}

	targetName := identityv1.NewIdentityProviderName("google")
	adminCtx := t.Context()

	listResp, err := uc.ListIdentityProviders(adminCtx, &adminidpv1.ListIdentityProvidersRequest{
		PageSize:     20,
		PageToken:    "cursor-1",
		Filter:       `status = "IDENTITY_PROVIDER_STATUS_ACTIVE"`,
		OrderBy:      "create_time desc",
		IncludeTotal: true,
	})
	if err != nil {
		t.Fatalf("ListIdentityProviders err = %v", err)
	}
	if repo.lastList.GetPageSize() != 20 || repo.lastList.GetPageToken() != "cursor-1" ||
		repo.lastList.GetFilter() != `status = "IDENTITY_PROVIDER_STATUS_ACTIVE"` || repo.lastList.GetOrderBy() != "create_time desc" ||
		!repo.lastList.GetIncludeTotal() {
		t.Fatalf("unexpected ListIdentityProvidersRequest: %+v", repo.lastList)
	}
	if len(listResp.GetIdentityProviders()) != 1 || listResp.GetNextPageToken() != "cursor-next" || listResp.GetTotalSize() != 1 {
		t.Fatalf("unexpected ListIdentityProvidersResponse: %+v", listResp)
	}

	if _, err := uc.GetIdentityProvider(adminCtx, identityv1.NewIdentityProviderName("bad/id")); err == nil {
		t.Fatal("GetIdentityProvider(bad/id) succeeded, want validation error")
	}
	got, err := uc.GetIdentityProvider(adminCtx, targetName)
	if err != nil || got.GetIdpId() != "google" || repo.lastGet.GetName() != "identityProviders/google" {
		t.Fatalf("GetIdentityProvider got=%+v req=%+v err=%v", got, repo.lastGet, err)
	}

	created, err := uc.CreateIdentityProvider(adminCtx, &adminidpv1.CreateIdentityProviderRequest{
		IdentityProviderId: "google",
		IdentityProvider: &identityv1.IdentityProvider{
			DisplayName:  proto.String("Google"),
			Template:     identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
			ClientId:     proto.String("gid"),
			ClientSecret: proto.String("gsec"),
		},
	})
	if err != nil || created.GetName() != "identityProviders/google" ||
		repo.lastCreate.GetIdentityProviderId() != "google" ||
		repo.lastCreate.GetIdentityProvider().GetClientSecret() != "gsec" {
		t.Fatalf("CreateIdentityProvider created=%+v req=%+v err=%v", created, repo.lastCreate, err)
	}

	callerPatch := &identityv1.IdentityProvider{
		Name:        "tampered/name",
		DisplayName: proto.String("Google Workspace"),
		Etag:        "etag-1",
	}
	mask := &fieldmaskpb.FieldMask{Paths: []string{"display_name"}}
	updated, err := uc.UpdateIdentityProvider(adminCtx, targetName, callerPatch, mask)
	if err != nil {
		t.Fatalf("UpdateIdentityProvider err = %v", err)
	}
	if callerPatch.Name != "tampered/name" {
		t.Fatalf("caller IdentityProvider mutated: Name = %q", callerPatch.Name)
	}
	if repo.lastUpdate.GetIdentityProvider().GetName() != "identityProviders/google" ||
		repo.lastUpdate.GetIdentityProvider().GetEtag() != "etag-1" ||
		!slices.Equal(repo.lastUpdate.GetUpdateMask().GetPaths(), []string{"display_name"}) ||
		updated.GetDisplayName() != "Google Workspace" {
		t.Fatalf("unexpected UpdateIdentityProvider result: req=%+v resp=%+v", repo.lastUpdate, updated)
	}

	disabled, err := uc.DisableIdentityProvider(adminCtx, targetName, "etag-2")
	if err != nil || disabled.GetStatus() != identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED ||
		repo.lastDisable.GetName() != "identityProviders/google" || repo.lastDisable.GetEtag() != "etag-2" {
		t.Fatalf("DisableIdentityProvider resp=%+v req=%+v err=%v", disabled, repo.lastDisable, err)
	}

	enabled, err := uc.EnableIdentityProvider(adminCtx, targetName, "etag-3")
	if err != nil || enabled.GetStatus() != identityv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE ||
		repo.lastEnable.GetName() != "identityProviders/google" || repo.lastEnable.GetEtag() != "etag-3" {
		t.Fatalf("EnableIdentityProvider resp=%+v req=%+v err=%v", enabled, repo.lastEnable, err)
	}

	if err := uc.DeleteIdentityProvider(adminCtx, targetName, "etag-4"); err != nil ||
		repo.lastDelete.GetName() != "identityProviders/google" || repo.lastDelete.GetEtag() != "etag-4" {
		t.Fatalf("DeleteIdentityProvider req=%+v err=%v", repo.lastDelete, err)
	}
}
