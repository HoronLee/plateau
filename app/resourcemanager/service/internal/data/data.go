// Package data implements PostgreSQL Ent repositories, OpenFGA tuple synchronization, and Identity gRPC clients for resourcemanager.service.
package data

import (
	"context"
	"fmt"
	"log/slog"

	"entgo.io/ent/dialect"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	entmodel "github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent"
	_ "github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/runtime"
	platgrpc "github.com/HoronLee/plateau/transport/client/grpc"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	"github.com/Servora-Kit/servora/obs/metrics"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/google/wire"
	_ "github.com/jackc/pgx/v5/stdlib"
	fgaclient "github.com/openfga/go-sdk/client"
)

// ProviderSet wires shared ResourceManager persistence resources and repositories.
var ProviderSet = wire.NewSet(
	NewEntDriver,
	NewDBClient,
	NewDialer,
	NewData,
	NewAuthzRepo,
	NewOrganizationRepo,
	NewProjectRepo,
	NewMembershipRepo,
	NewServiceAccountRepo,
	NewIdentityOAuthClient,
	NewIdentityUserClient,
	fgapkg.New,
	infranats.NewOptional,
)

// Data bundles shared Ent and OpenFGA clients.
type Data struct {
	ent *entmodel.Client
	fga *fgaclient.OpenFgaClient
}

// NewData validates and bundles shared data-layer dependencies.
func NewData(client *entmodel.Client, fga *fgaclient.OpenFgaClient) (*Data, error) {
	if client == nil {
		return nil, fmt.Errorf("resourcemanager data: ent client is nil")
	}
	if fga == nil {
		return nil, fmt.Errorf("resourcemanager data: OpenFGA client is nil")
	}
	return &Data{ent: client, fga: fga}, nil
}

// NewEntDriver constructs an Ent SQL driver owning its connection pool directly via Plateau's shared helper.
func NewEntDriver(config *dbv1.Database) (dialect.Driver, error) {
	return entdriver.NewDriver(config)
}

// NewDBClient runs idempotent Ent schema migration for ResourceManager tables.
func NewDBClient(driver dialect.Driver) (*entmodel.Client, func(), error) {
	if driver == nil {
		return nil, nil, fmt.Errorf("resourcemanager database driver is nil")
	}
	client := entmodel.NewClient(entmodel.Driver(driver))
	if err := client.Schema.Create(context.Background()); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("create resourcemanager schema: %w", err)
	}
	return client, func() { _ = client.Close() }, nil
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
	return platgrpc.NewServiceDialer("resourcemanager/client/grpc", clientCfg, obs, mtc, oidcCfg, discovery, l)
}
