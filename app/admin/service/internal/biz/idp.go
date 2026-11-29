package biz

import (
	"context"
	"fmt"

	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

// IAMIdentityProviderRepo abstracts downstream IAM IdentityProviderService gRPC operations.
type IAMIdentityProviderRepo interface {
	CreateIdentityProvider(ctx context.Context, req *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	GetIdentityProvider(ctx context.Context, req *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	ListIdentityProviders(ctx context.Context, req *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error)
	UpdateIdentityProvider(ctx context.Context, req *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	DisableIdentityProvider(ctx context.Context, req *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	EnableIdentityProvider(ctx context.Context, req *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	DeleteIdentityProvider(ctx context.Context, req *iamidpv1.DeleteIdentityProviderRequest) error
}

// IdentityProviderUsecase orchestrates IAM external identity provider lifecycle for platform administrators.
type IdentityProviderUsecase struct {
	repo IAMIdentityProviderRepo
}

// NewIdentityProviderUsecase constructs IdentityProviderUsecase backed by IAMIdentityProviderRepo.
func NewIdentityProviderUsecase(repo IAMIdentityProviderRepo) (*IdentityProviderUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("admin identity provider usecase: repo is nil")
	}
	return &IdentityProviderUsecase{repo: repo}, nil
}

func (uc *IdentityProviderUsecase) ListIdentityProviders(ctx context.Context, req *adminidpv1.ListIdentityProvidersRequest) (*adminidpv1.ListIdentityProvidersResponse, error) {
	if _, err := requireHumanActor(ctx); err != nil {
		return nil, err
	}
	resp, err := uc.repo.ListIdentityProviders(ctx, &iamidpv1.ListIdentityProvidersRequest{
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

func (uc *IdentityProviderUsecase) GetIdentityProvider(ctx context.Context, name iamidpv1.IdentityProviderName) (*iamidpv1.IdentityProvider, error) {
	formatted, err := formatForHumanActor(ctx, name)
	if err != nil {
		return nil, err
	}
	return uc.repo.GetIdentityProvider(ctx, &iamidpv1.GetIdentityProviderRequest{Name: formatted})
}

func (uc *IdentityProviderUsecase) CreateIdentityProvider(ctx context.Context, req *adminidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	if _, err := requireHumanActor(ctx); err != nil {
		return nil, err
	}
	return uc.repo.CreateIdentityProvider(ctx, &iamidpv1.CreateIdentityProviderRequest{
		IdentityProvider:   req.GetIdentityProvider(),
		IdentityProviderId: req.GetIdentityProviderId(),
	})
}

func (uc *IdentityProviderUsecase) UpdateIdentityProvider(ctx context.Context, name iamidpv1.IdentityProviderName, idp *iamidpv1.IdentityProvider, mask *fieldmaskpb.FieldMask) (*iamidpv1.IdentityProvider, error) {
	formatted, err := formatForHumanActor(ctx, name)
	if err != nil {
		return nil, err
	}
	sanitized := proto.CloneOf(idp)
	if sanitized == nil {
		sanitized = &iamidpv1.IdentityProvider{}
	}
	sanitized.Name = formatted

	return uc.repo.UpdateIdentityProvider(ctx, &iamidpv1.UpdateIdentityProviderRequest{
		IdentityProvider: sanitized,
		UpdateMask:       mask,
	})
}

func (uc *IdentityProviderUsecase) DisableIdentityProvider(ctx context.Context, name iamidpv1.IdentityProviderName, etag string) (*iamidpv1.IdentityProvider, error) {
	formatted, err := formatForHumanActor(ctx, name)
	if err != nil {
		return nil, err
	}
	return uc.repo.DisableIdentityProvider(ctx, &iamidpv1.DisableIdentityProviderRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *IdentityProviderUsecase) EnableIdentityProvider(ctx context.Context, name iamidpv1.IdentityProviderName, etag string) (*iamidpv1.IdentityProvider, error) {
	formatted, err := formatForHumanActor(ctx, name)
	if err != nil {
		return nil, err
	}
	return uc.repo.EnableIdentityProvider(ctx, &iamidpv1.EnableIdentityProviderRequest{
		Name: formatted,
		Etag: etag,
	})
}

func (uc *IdentityProviderUsecase) DeleteIdentityProvider(ctx context.Context, name iamidpv1.IdentityProviderName, etag string) error {
	formatted, err := formatForHumanActor(ctx, name)
	if err != nil {
		return err
	}
	return uc.repo.DeleteIdentityProvider(ctx, &iamidpv1.DeleteIdentityProviderRequest{
		Name: formatted,
		Etag: etag,
	})
}
