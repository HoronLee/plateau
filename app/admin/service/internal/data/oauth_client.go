package data

import (
	"context"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

type identityOAuthClientRepo struct {
	client identityv1.OAuthClientServiceClient
}

// NewIdentityOAuthClientRepo dials identity.service via Servora's shared gRPC Dialer.
func NewIdentityOAuthClientRepo(data *Data) (biz.IdentityOAuthClientRepo, error) {
	conn, err := data.grpcDialer.Dial(context.Background(), identityServiceName)
	if err != nil {
		return nil, err
	}
	return &identityOAuthClientRepo{client: identityv1.NewOAuthClientServiceClient(conn)}, nil
}

func (r *identityOAuthClientRepo) RegisterOAuthClient(ctx context.Context, req *identityv1.RegisterOAuthClientRequest) (*identityv1.RegisterOAuthClientResponse, error) {
	return r.client.RegisterOAuthClient(ctx, req)
}

func (r *identityOAuthClientRepo) GetOAuthClient(ctx context.Context, req *identityv1.GetOAuthClientRequest) (*identityv1.OAuthClient, error) {
	return r.client.GetOAuthClient(ctx, req)
}

func (r *identityOAuthClientRepo) ListOAuthClients(ctx context.Context, req *identityv1.ListOAuthClientsRequest) (*identityv1.ListOAuthClientsResponse, error) {
	return r.client.ListOAuthClients(ctx, req)
}

func (r *identityOAuthClientRepo) UpdateOAuthClient(ctx context.Context, req *identityv1.UpdateOAuthClientRequest) (*identityv1.OAuthClient, error) {
	return r.client.UpdateOAuthClient(ctx, req)
}

func (r *identityOAuthClientRepo) DisableOAuthClient(ctx context.Context, req *identityv1.DisableOAuthClientRequest) (*identityv1.OAuthClient, error) {
	return r.client.DisableOAuthClient(ctx, req)
}

func (r *identityOAuthClientRepo) EnableOAuthClient(ctx context.Context, req *identityv1.EnableOAuthClientRequest) (*identityv1.OAuthClient, error) {
	return r.client.EnableOAuthClient(ctx, req)
}

func (r *identityOAuthClientRepo) DeleteOAuthClient(ctx context.Context, req *identityv1.DeleteOAuthClientRequest) error {
	_, err := r.client.DeleteOAuthClient(ctx, req)
	return err
}

func (r *identityOAuthClientRepo) CreateOAuthClientSecret(ctx context.Context, req *identityv1.CreateOAuthClientSecretRequest) (*identityv1.CreateOAuthClientSecretResponse, error) {
	return r.client.CreateOAuthClientSecret(ctx, req)
}

func (r *identityOAuthClientRepo) DeleteOAuthClientSecret(ctx context.Context, req *identityv1.DeleteOAuthClientSecretRequest) error {
	_, err := r.client.DeleteOAuthClientSecret(ctx, req)
	return err
}
