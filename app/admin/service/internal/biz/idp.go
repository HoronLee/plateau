package biz

import (
	"context"
	"fmt"

	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

// IdentityProviderRepo abstracts downstream Identity IdentityProviderService gRPC operations.
type IdentityProviderRepo interface {
	CreateIdentityProvider(ctx context.Context, req *identityv1.CreateIdentityProviderRequest) (*identityv1.IdentityProvider, error)
	GetIdentityProvider(ctx context.Context, req *identityv1.GetIdentityProviderRequest) (*identityv1.IdentityProvider, error)
	ListIdentityProviders(ctx context.Context, req *identityv1.ListIdentityProvidersRequest) (*identityv1.ListIdentityProvidersResponse, error)
	UpdateIdentityProvider(ctx context.Context, req *identityv1.UpdateIdentityProviderRequest) (*identityv1.IdentityProvider, error)
	DisableIdentityProvider(ctx context.Context, req *identityv1.DisableIdentityProviderRequest) (*identityv1.IdentityProvider, error)
	EnableIdentityProvider(ctx context.Context, req *identityv1.EnableIdentityProviderRequest) (*identityv1.IdentityProvider, error)
	DeleteIdentityProvider(ctx context.Context, req *identityv1.DeleteIdentityProviderRequest) error
}

// IdentityProviderUsecase orchestrates Identity external identity provider lifecycle for platform administrators.
type IdentityProviderUsecase struct {
	repo IdentityProviderRepo
}

// NewIdentityProviderUsecase constructs IdentityProviderUsecase backed by IdentityProviderRepo.
func NewIdentityProviderUsecase(repo IdentityProviderRepo) (*IdentityProviderUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("admin identity provider usecase: repo is nil")
	}
	return &IdentityProviderUsecase{repo: repo}, nil
}

func (uc *IdentityProviderUsecase) ListIdentityProviders(ctx context.Context, req *adminidpv1.ListIdentityProvidersRequest) (*adminidpv1.ListIdentityProvidersResponse, error) {
	resp, err := uc.repo.ListIdentityProviders(ctx, &identityv1.ListIdentityProvidersRequest{
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	return &adminidpv1.ListIdentityProvidersResponse{
		IdentityProviders: resp.GetIdentityProviders(),
		NextPageToken:     resp.GetNextPageToken(),
		TotalSize:         resp.TotalSize,
	}, nil
}

func (uc *IdentityProviderUsecase) GetIdentityProvider(ctx context.Context, name identityv1.IdentityProviderName) (*identityv1.IdentityProvider, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	return uc.repo.GetIdentityProvider(ctx, &identityv1.GetIdentityProviderRequest{Name: formatted})
}

func (uc *IdentityProviderUsecase) CreateIdentityProvider(ctx context.Context, req *adminidpv1.CreateIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	return uc.repo.CreateIdentityProvider(ctx, &identityv1.CreateIdentityProviderRequest{
		IdentityProvider:   req.GetIdentityProvider(),
		IdentityProviderId: req.GetIdentityProviderId(),
	})
}

func (uc *IdentityProviderUsecase) UpdateIdentityProvider(ctx context.Context, name identityv1.IdentityProviderName, idp *identityv1.IdentityProvider, mask *fieldmaskpb.FieldMask) (*identityv1.IdentityProvider, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	sanitized := proto.CloneOf(idp)
	sanitized.Name = formatted

	return uc.repo.UpdateIdentityProvider(ctx, &identityv1.UpdateIdentityProviderRequest{
		IdentityProvider: sanitized,
		UpdateMask:       mask,
	})
}

func (uc *IdentityProviderUsecase) DisableIdentityProvider(ctx context.Context, name identityv1.IdentityProviderName, etag string) (*identityv1.IdentityProvider, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	return uc.repo.DisableIdentityProvider(ctx, &identityv1.DisableIdentityProviderRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *IdentityProviderUsecase) EnableIdentityProvider(ctx context.Context, name identityv1.IdentityProviderName, etag string) (*identityv1.IdentityProvider, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, err
	}
	return uc.repo.EnableIdentityProvider(ctx, &identityv1.EnableIdentityProviderRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *IdentityProviderUsecase) DeleteIdentityProvider(ctx context.Context, name identityv1.IdentityProviderName, etag string) error {
	formatted, err := name.Format()
	if err != nil {
		return err
	}
	return uc.repo.DeleteIdentityProvider(ctx, &identityv1.DeleteIdentityProviderRequest{
		Name: formatted,
		Etag: etag,
	})
}
