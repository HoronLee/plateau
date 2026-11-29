package data

import (
	"context"
	"fmt"

	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	gogrpc "google.golang.org/grpc"
)

type iamIdentityProviderRepo struct {
	conn   *gogrpc.ClientConn
	client iamidpv1.IdentityProviderServiceClient
}

// NewIAMIdentityProviderRepo dials iam.service via Servora's gRPC Dialer and returns biz.IAMIdentityProviderRepo with connection cleanup.
func NewIAMIdentityProviderRepo(data *Data) (biz.IAMIdentityProviderRepo, func(), error) {
	if data == nil || data.grpcDialer == nil {
		return nil, nil, fmt.Errorf("admin iam identity provider repo: dialer is nil")
	}
	conn, err := data.grpcDialer.Dial(context.Background(), iamServiceName)
	if err != nil {
		return nil, nil, fmt.Errorf("dial %s: %w", iamServiceName, err)
	}
	cleanup := func() { _ = conn.Close() }
	return &iamIdentityProviderRepo{conn: conn, client: iamidpv1.NewIdentityProviderServiceClient(conn)}, cleanup, nil
}

func (r *iamIdentityProviderRepo) CreateIdentityProvider(ctx context.Context, req *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	recoverConnTransientFailure(ctx, r.conn)
	return r.client.CreateIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) GetIdentityProvider(ctx context.Context, req *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	recoverConnTransientFailure(ctx, r.conn)
	return r.client.GetIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) ListIdentityProviders(ctx context.Context, req *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
	recoverConnTransientFailure(ctx, r.conn)
	return r.client.ListIdentityProviders(ctx, req)
}

func (r *iamIdentityProviderRepo) UpdateIdentityProvider(ctx context.Context, req *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	recoverConnTransientFailure(ctx, r.conn)
	return r.client.UpdateIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) DisableIdentityProvider(ctx context.Context, req *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	recoverConnTransientFailure(ctx, r.conn)
	return r.client.DisableIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) EnableIdentityProvider(ctx context.Context, req *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	recoverConnTransientFailure(ctx, r.conn)
	return r.client.EnableIdentityProvider(ctx, req)
}

func (r *iamIdentityProviderRepo) DeleteIdentityProvider(ctx context.Context, req *iamidpv1.DeleteIdentityProviderRequest) error {
	recoverConnTransientFailure(ctx, r.conn)
	_, err := r.client.DeleteIdentityProvider(ctx, req)
	return err
}
