// Package data implements Admin OpenFGA seed storage and Identity/Audit/ResourceManager gRPC clients.
package data

import (
	"fmt"
	"log/slog"

	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	platgrpc "github.com/HoronLee/plateau/transport/client/grpc"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	"github.com/Servora-Kit/servora/obs/metrics"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/google/wire"
	fgaclient "github.com/openfga/go-sdk/client"
)

// ProviderSet provides the OpenFGA client, NATS JetStream client, and downstream gRPC clients for Admin.
var ProviderSet = wire.NewSet(
	NewDialer,
	NewData,
	NewIdentityUserRepo,
	NewIdentityOAuthClient,
	NewIdentityProviderRepo,
	NewAdminSeedRepo,
	NewAuditEventRepo,
	NewTenantRepo,
	fgapkg.New,
	infranats.NewOptional,
)

// Data owns shared Admin downstream client resources.
type Data struct {
	grpcDialer *grpcclient.Dialer
	fga        *fgaclient.OpenFgaClient
}

// NewData validates and bundles shared data-layer dependencies.
func NewData(dialer *grpcclient.Dialer, fga *fgaclient.OpenFgaClient) (*Data, error) {
	if dialer == nil {
		return nil, fmt.Errorf("admin data: grpc dialer is nil")
	}
	if fga == nil {
		return nil, fmt.Errorf("admin data: OpenFGA client is nil")
	}
	return &Data{grpcDialer: dialer, fga: fga}, nil
}

// NewDialer constructs Servora's shared gRPC Dialer with tracing, metrics, logging, and OAuth2 client_credentials middleware.
func NewDialer(
	clientCfg *clientv1.Client,
	obs *obsv1.Observability,
	mtc *metrics.Metrics,
	oidcCfg *oidcpb.OIDCClient,
	discovery registry.Discovery,
	l *slog.Logger,
) (*grpcclient.Dialer, func(), error) {
	return platgrpc.NewServiceDialer("admin/client/grpc", clientCfg, obs, mtc, oidcCfg, discovery, l)
}
