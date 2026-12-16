// Package data implements PostgreSQL Ent repositories, OpenFGA relation persistence, and Meilisearch indexing for app/blog.
package data

import (
	"context"
	"database/sql"
	"fmt"

	"entgo.io/ent/dialect"
	entmodel "github.com/HoronLee/plateau/app/blog/service/internal/data/ent"
	_ "github.com/HoronLee/plateau/app/blog/service/internal/data/ent/runtime"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	meilisearchpb "github.com/Servora-Kit/servora/api/go/servora/infra/meilisearch/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	inframeili "github.com/Servora-Kit/servora/infra/meilisearch"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	infraredis "github.com/Servora-Kit/servora/infra/redis"
	infras3 "github.com/Servora-Kit/servora/infra/s3"
	sessionpostgres "github.com/Servora-Kit/servora/security/session/postgres"
	"github.com/alexedwards/scs/v2"
	"github.com/google/wire"
	_ "github.com/jackc/pgx/v5/stdlib"
	meilisdk "github.com/meilisearch/meilisearch-go"
	fgaclient "github.com/openfga/go-sdk/client"
	goredis "github.com/redis/go-redis/v9"
)

// ProviderSet wires shared blog persistence resources and repository implementations.
var ProviderSet = wire.NewSet(
	NewSQLDB,
	NewEntDriver,
	NewDBClient,
	NewHTTPSessionManager,
	NewData,
	NewProfileRepo,
	NewSiteRepo,
	NewRoleRepo,
	NewCategoryRepo,
	NewTagRepo,
	NewPostRepo,
	NewPostSearchRepo,
	NewAttachmentRepo,
	NewPageRepo,
	NewLinkRepo,
	NewCommentRepo,
	fgapkg.New,
	infranats.NewOptional,
	inframeili.NewOptional,
	infraredis.NewOptional,
	infras3.NewOptional,
)

// Data bundles shared Ent, OpenFGA, optional Meilisearch, optional Redis, and optional S3 clients.
type Data struct {
	ent         *entmodel.Client
	fga         *fgaclient.OpenFgaClient
	meili       meilisdk.ServiceManager
	redis       *goredis.Client
	s3          *infras3.Client
	indexPrefix string
}

// NewData validates and bundles shared data-layer dependencies.
func NewData(
	client *entmodel.Client,
	fga *fgaclient.OpenFgaClient,
	meili meilisdk.ServiceManager,
	meiliCfg *meilisearchpb.Meilisearch,
	s3Client *infras3.Client,
	redisClient *goredis.Client,
) (*Data, error) {
	if client == nil {
		return nil, fmt.Errorf("blog data: ent client is nil")
	}
	if fga == nil {
		return nil, fmt.Errorf("blog data: OpenFGA client is nil")
	}
	prefix := "blog_"
	if meiliCfg != nil && meiliCfg.GetIndexPrefix() != "" {
		prefix = meiliCfg.GetIndexPrefix()
	}
	return &Data{
		ent:         client,
		fga:         fga,
		meili:       meili,
		redis:       redisClient,
		s3:          s3Client,
		indexPrefix: prefix,
	}, nil
}

// NewSQLDB opens and pings the PostgreSQL pool shared by Ent and SCS.
func NewSQLDB(config *dbv1.Database) (*sql.DB, func(), error) {
	return entdriver.OpenDB(config, entdriver.WithRequiredDialect(dialect.Postgres))
}

// NewEntDriver resolves the SQL driver through Plateau's Ent integration.
func NewEntDriver(config *dbv1.Database, db *sql.DB) (dialect.Driver, error) {
	return entdriver.NewDriver(config, entdriver.WithDB(db))
}

// NewDBClient runs idempotent Ent schema migration for blog tables.
func NewDBClient(driver dialect.Driver) (*entmodel.Client, func(), error) {
	if driver == nil {
		return nil, nil, fmt.Errorf("blog database driver is nil")
	}
	client := entmodel.NewClient(entmodel.Driver(driver))
	if err := client.Schema.Create(context.Background()); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("create blog schema: %w", err)
	}
	return client, func() { _ = client.Close() }, nil
}

// NewHTTPSessionManager constructs the PostgreSQL SCS session store after Ent schema creation.
func NewHTTPSessionManager(config *sessionpb.Session, db *sql.DB, client *entmodel.Client) (*scs.SessionManager, func(), error) {
	if client == nil {
		return nil, nil, fmt.Errorf("blog session schema client is nil")
	}
	return sessionpostgres.New(config, db)
}
