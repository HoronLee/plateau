package data

import (
	"context"

	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

type iamIdentityProviderRepo struct {
	client iamidpv1.IdentityProviderServiceClient
}

// NewIAMIdentityProviderRepo dials iam.service via Servora's gRPC Dialer and returns biz.IAMIdentityProviderRepo with connection cleanup.
func NewIAMIdentityProviderRepo(data *Data) (biz.IAMIdentityProviderRepo, func(), error) {
	conn, cleanup, err := data.dialService(iamServiceName)
	if err != nil {
		return nil, nil, err
	}
	return &iamIdentityProviderRepo{client: iamidpv1.NewIdentityProviderServiceClient(conn)}, cleanup, nil
}

func (r *iamIdentityProviderRepo) CreateIdentityProvider(ctx context.Context, req *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	return r.client.CreateIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) GetIdentityProvider(ctx context.Context, req *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	return r.client.GetIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) ListIdentityProviders(ctx context.Context, req *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
	return r.client.ListIdentityProviders(ctx, req)
}

func (r *iamIdentityProviderRepo) UpdateIdentityProvider(ctx context.Context, req *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	return r.client.UpdateIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) DisableIdentityProvider(ctx context.Context, req *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	return r.client.DisableIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) EnableIdentityProvider(ctx context.Context, req *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	return r.client.EnableIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) DeleteIdentityProvider(ctx context.Context, req *iamidpv1.DeleteIdentityProviderRequest) error {
	_, err := r.client.DeleteIdentityProvider(ctx, req)
	return err
}
