// Package data provides the Admin session store, OpenFGA seed storage and Identity/Audit clients.
package data

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"entgo.io/ent/dialect"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/data/ent/migrate"
	platgrpc "github.com/HoronLee/plateau/transport/client/grpc"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	"github.com/Servora-Kit/servora/obs/metrics"
	sessionpostgres "github.com/Servora-Kit/servora/security/session/postgres"
	grpcclient "github.com/Servora-Kit/servora/transport/client/grpc"
	"github.com/alexedwards/scs/v2"
	"github.com/google/wire"
	_ "github.com/jackc/pgx/v5/stdlib"
	fgaclient "github.com/openfga/go-sdk/client"
)

// ProviderSet provides the OpenFGA client, NATS JetStream client, and downstream gRPC clients for Admin.
var ProviderSet = wire.NewSet(
	NewSQLDB,
	NewHTTPSessionManager,
	NewDialer,
	NewData,
	NewIdentityUserRepo,
	NewIdentityOAuthClient,
	NewIdentityProviderRepo,
	NewAdminSeedRepo,
	NewAuditEventRepo,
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

// NewSQLDB owns the pool shared by the startup migration and SCS.
func NewSQLDB(config *dbv1.Database) (*sql.DB, func(), error) {
	return entdriver.OpenDB(config, entdriver.WithRequiredDialect(dialect.Postgres))
}

// NewHTTPSessionManager creates the session table before starting the SCS cleanup loop.
func NewHTTPSessionManager(config *sessionpb.Session, database *dbv1.Database, db *sql.DB) (*scs.SessionManager, func(), error) {
	driver, err := entdriver.NewDriver(database, entdriver.WithDB(db))
	if err != nil {
		return nil, nil, err
	}
	if err := migrate.NewSchema(driver).Create(context.Background()); err != nil {
		return nil, nil, fmt.Errorf("create admin schema: %w", err)
	}
	return sessionpostgres.New(config, db)
}

// NewDialer constructs Servora's shared gRPC Dialer with tracing, metrics, logging, and OAuth2 client_credentials middleware.
func NewDialer(
	clientCfg *clientv1.Client,
	obs *obsv1.Observability,
	mtc *metrics.Metrics,
	oidcCfg *oidcpb.OIDCClient,
	l *slog.Logger,
) (*grpcclient.Dialer, func(), error) {
	return platgrpc.NewServiceDialer("admin/client/grpc", clientCfg, obs, mtc, oidcCfg, nil, l)
}
