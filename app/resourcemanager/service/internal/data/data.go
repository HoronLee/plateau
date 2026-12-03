// Package data implements PostgreSQL Ent repositories and OpenFGA tuple synchronization for resourcemanager.service.
package data

import (
	"context"
	"fmt"

	"entgo.io/ent/dialect"
	entmodel "github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent"
	_ "github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent/runtime"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	infrakafka "github.com/Servora-Kit/plateau/infra/kafka"
	fgapkg "github.com/Servora-Kit/plateau/infra/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/google/wire"
	_ "github.com/jackc/pgx/v5/stdlib"
	fgaclient "github.com/openfga/go-sdk/client"
)

// ProviderSet wires shared ResourceManager persistence resources and repositories.
var ProviderSet = wire.NewSet(
	NewEntDriver,
	NewDBClient,
	NewData,
	NewAuthzRepo,
	NewOrganizationRepo,
	NewProjectRepo,
	NewMembershipRepo,
	fgapkg.New,
	infrakafka.New,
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
func NewEntDriver(config *corepb.Data) (dialect.Driver, error) {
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
