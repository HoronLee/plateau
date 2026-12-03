package data

import (
	"context"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

type identityProviderRepo struct {
	client identityv1.IdentityProviderServiceClient
}

// NewIdentityProviderRepo dials identity.service via Servora's shared gRPC Dialer.
func NewIdentityProviderRepo(data *Data) (biz.IdentityProviderRepo, error) {
	conn, err := data.grpcDialer.Dial(context.Background(), identityServiceName)
	if err != nil {
		return nil, err
	}
	return &identityProviderRepo{client: identityv1.NewIdentityProviderServiceClient(conn)}, nil
}

func (r *identityProviderRepo) CreateIdentityProvider(ctx context.Context, req *identityv1.CreateIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	return r.client.CreateIdentityProvider(ctx, req)
}

func (r *identityProviderRepo) GetIdentityProvider(ctx context.Context, req *identityv1.GetIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	return r.client.GetIdentityProvider(ctx, req)
}

func (r *identityProviderRepo) ListIdentityProviders(ctx context.Context, req *identityv1.ListIdentityProvidersRequest) (*identityv1.ListIdentityProvidersResponse, error) {
	return r.client.ListIdentityProviders(ctx, req)
}

func (r *identityProviderRepo) UpdateIdentityProvider(ctx context.Context, req *identityv1.UpdateIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	return r.client.UpdateIdentityProvider(ctx, req)
}

func (r *identityProviderRepo) DisableIdentityProvider(ctx context.Context, req *identityv1.DisableIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	return r.client.DisableIdentityProvider(ctx, req)
}

func (r *identityProviderRepo) EnableIdentityProvider(ctx context.Context, req *identityv1.EnableIdentityProviderRequest) (*identityv1.IdentityProvider, error) {
	return r.client.EnableIdentityProvider(ctx, req)
}

func (r *identityProviderRepo) DeleteIdentityProvider(ctx context.Context, req *identityv1.DeleteIdentityProviderRequest) error {
	_, err := r.client.DeleteIdentityProvider(ctx, req)
	return err
}
