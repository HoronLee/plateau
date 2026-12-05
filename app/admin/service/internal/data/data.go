// Package data implements Admin OpenFGA seed storage and Identity/Audit/ResourceManager gRPC clients.
package data

import (
	"fmt"
	"log/slog"

	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	infrakafka "github.com/Servora-Kit/plateau/infra/kafka"
	fgapkg "github.com/Servora-Kit/plateau/infra/openfga"
	platgrpc "github.com/Servora-Kit/plateau/transport/client/grpc"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/google/wire"
	fgaclient "github.com/openfga/go-sdk/client"
)

// ProviderSet provides the OpenFGA client, Kafka client, and downstream gRPC clients for Admin.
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
	infrakafka.New,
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
	dataCfg *corepb.Data,
	obs *corepb.Observability,
	mtc *metrics.Metrics,
	oidcCfg *oidcpb.OIDCClient,
	discovery registry.Discovery,
	l *slog.Logger,
) (*grpcclient.Dialer, func(), error) {
	return platgrpc.NewServiceDialer("admin/client/grpc", dataCfg, obs, mtc, oidcCfg, discovery, l)
}
