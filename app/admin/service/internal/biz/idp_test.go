package biz

import (
	"context"
	"errors"
	"slices"
	"testing"

	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/security"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type stubIAMIdentityProviderRepo struct {
	calls         int
	lastCreate    *iamidpv1.CreateIdentityProviderRequest
	lastGet       *iamidpv1.GetIdentityProviderRequest
	lastList      *iamidpv1.ListIdentityProvidersRequest
	lastUpdate    *iamidpv1.UpdateIdentityProviderRequest
	lastDisable   *iamidpv1.DisableIdentityProviderRequest
	lastEnable    *iamidpv1.EnableIdentityProviderRequest
	lastDelete    *iamidpv1.DeleteIdentityProviderRequest
	createResp    *iamidpv1.IdentityProvider
	getResp       *iamidpv1.IdentityProvider
	listResp      *iamidpv1.ListIdentityProvidersResponse
	updateResp    *iamidpv1.IdentityProvider
	disableResp   *iamidpv1.IdentityProvider
	enableResp    *iamidpv1.IdentityProvider
	downstreamErr error
}

func (s *stubIAMIdentityProviderRepo) CreateIdentityProvider(_ context.Context, req *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	s.calls++
	s.lastCreate = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.createResp, nil
}

func (s *stubIAMIdentityProviderRepo) GetIdentityProvider(_ context.Context, req *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	s.calls++
	s.lastGet = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.getResp, nil
}

func (s *stubIAMIdentityProviderRepo) ListIdentityProviders(_ context.Context, req *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
	s.calls++
	s.lastList = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.listResp, nil
}

func (s *stubIAMIdentityProviderRepo) UpdateIdentityProvider(_ context.Context, req *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	s.calls++
	s.lastUpdate = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.updateResp, nil
}

func (s *stubIAMIdentityProviderRepo) DisableIdentityProvider(_ context.Context, req *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	s.calls++
	s.lastDisable = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.disableResp, nil
}

func (s *stubIAMIdentityProviderRepo) EnableIdentityProvider(_ context.Context, req *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	s.calls++
	s.lastEnable = req
	if s.downstreamErr != nil {
		return nil, s.downstreamErr
	}
	return s.enableResp, nil
}

func (s *stubIAMIdentityProviderRepo) DeleteIdentityProvider(_ context.Context, req *iamidpv1.DeleteIdentityProviderRequest) error {
	s.calls++
	s.lastDelete = req
	return s.downstreamErr
}

func TestIdentityProviderUsecaseOrchestrationAndGuards(t *testing.T) {
	if _, err := NewIdentityProviderUsecase(nil); err == nil {
		t.Fatal("NewIdentityProviderUsecase(nil) succeeded, want error")
	}

	total := int64(1)
	repo := &stubIAMIdentityProviderRepo{
		listResp: &iamidpv1.ListIdentityProvidersResponse{
			IdentityProviders: []*iamidpv1.IdentityProvider{{Name: "identityProviders/google", IdpId: "google"}},
			NextPageToken:     "cursor-next",
			TotalSize:         &total,
		},
		getResp:     &iamidpv1.IdentityProvider{Name: "identityProviders/google", IdpId: "google"},
		createResp:  &iamidpv1.IdentityProvider{Name: "identityProviders/google", IdpId: "google"},
		updateResp:  &iamidpv1.IdentityProvider{Name: "identityProviders/google", DisplayName: proto.String("Google Workspace")},
		disableResp: &iamidpv1.IdentityProvider{Name: "identityProviders/google", Status: iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED},
		enableResp:  &iamidpv1.IdentityProvider{Name: "identityProviders/google", Status: iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE},
	}

	uc, err := NewIdentityProviderUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}

	targetName := iamidpv1.NewIdentityProviderName("google")
	for _, badCtx := range []context.Context{
		context.Background(),
		security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeService, ID: "admin"}),
	} {
		if _, err := uc.ListIdentityProviders(badCtx, &adminidpv1.ListIdentityProvidersRequest{}); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("ListIdentityProviders err = %v, want ErrUnauthenticated", err)
		}
		if _, err := uc.GetIdentityProvider(badCtx, targetName); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("GetIdentityProvider err = %v, want ErrUnauthenticated", err)
		}
		if _, err := uc.CreateIdentityProvider(badCtx, &adminidpv1.CreateIdentityProviderRequest{}); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("CreateIdentityProvider err = %v, want ErrUnauthenticated", err)
		}
		if _, err := uc.UpdateIdentityProvider(badCtx, targetName, &iamidpv1.IdentityProvider{}, nil); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("UpdateIdentityProvider err = %v, want ErrUnauthenticated", err)
		}
		if _, err := uc.DisableIdentityProvider(badCtx, targetName, "e1"); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("DisableIdentityProvider err = %v, want ErrUnauthenticated", err)
		}
		if _, err := uc.EnableIdentityProvider(badCtx, targetName, "e1"); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("EnableIdentityProvider err = %v, want ErrUnauthenticated", err)
		}
		if err := uc.DeleteIdentityProvider(badCtx, targetName, "e1"); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("DeleteIdentityProvider err = %v, want ErrUnauthenticated", err)
		}
	}
	if repo.calls != 0 {
		t.Fatalf("downstream repo called %d times for non-human actors, want 0", repo.calls)
	}

	adminCtx := security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeHuman, ID: "admin-1"})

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

	if _, err := uc.GetIdentityProvider(adminCtx, iamidpv1.NewIdentityProviderName("bad/id")); err == nil {
		t.Fatal("GetIdentityProvider(bad/id) succeeded, want validation error")
	}
	got, err := uc.GetIdentityProvider(adminCtx, targetName)
	if err != nil || got.GetIdpId() != "google" || repo.lastGet.GetName() != "identityProviders/google" {
		t.Fatalf("GetIdentityProvider got=%+v req=%+v err=%v", got, repo.lastGet, err)
	}

	created, err := uc.CreateIdentityProvider(adminCtx, &adminidpv1.CreateIdentityProviderRequest{
		IdentityProviderId: "google",
		IdentityProvider: &iamidpv1.IdentityProvider{
			DisplayName:  proto.String("Google"),
			Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
			ClientId:     proto.String("gid"),
			ClientSecret: proto.String("gsec"),
		},
	})
	if err != nil || created.GetName() != "identityProviders/google" ||
		repo.lastCreate.GetIdentityProviderId() != "google" ||
		repo.lastCreate.GetIdentityProvider().GetClientSecret() != "gsec" {
		t.Fatalf("CreateIdentityProvider created=%+v req=%+v err=%v", created, repo.lastCreate, err)
	}

	callerPatch := &iamidpv1.IdentityProvider{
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
	if err != nil || disabled.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED ||
		repo.lastDisable.GetName() != "identityProviders/google" || repo.lastDisable.GetEtag() != "etag-2" {
		t.Fatalf("DisableIdentityProvider resp=%+v req=%+v err=%v", disabled, repo.lastDisable, err)
	}

	enabled, err := uc.EnableIdentityProvider(adminCtx, targetName, "etag-3")
	if err != nil || enabled.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE ||
		repo.lastEnable.GetName() != "identityProviders/google" || repo.lastEnable.GetEtag() != "etag-3" {
		t.Fatalf("EnableIdentityProvider resp=%+v req=%+v err=%v", enabled, repo.lastEnable, err)
	}

	if err := uc.DeleteIdentityProvider(adminCtx, targetName, "etag-4"); err != nil ||
		repo.lastDelete.GetName() != "identityProviders/google" || repo.lastDelete.GetEtag() != "etag-4" {
		t.Fatalf("DeleteIdentityProvider req=%+v err=%v", repo.lastDelete, err)
	}
}
