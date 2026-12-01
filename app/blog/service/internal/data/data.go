// Package data implements PostgreSQL Ent repositories, OpenFGA relation persistence, and Meilisearch indexing for app/blog.
package data

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"entgo.io/ent/dialect"
	meilisearchpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/meilisearch/v1"
	sessionpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/session/v1"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	_ "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/runtime"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	infrakafka "github.com/Servora-Kit/plateau/infra/kafka"
	inframeili "github.com/Servora-Kit/plateau/infra/meilisearch"
	fgapkg "github.com/Servora-Kit/plateau/infra/openfga"
	infraredis "github.com/Servora-Kit/plateau/infra/redis"
	infras3 "github.com/Servora-Kit/plateau/infra/s3"
	sessions "github.com/Servora-Kit/plateau/security/session"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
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
	infrakafka.New,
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
func NewSQLDB(config *corepb.Data) (*sql.DB, func(), error) {
	if config.GetDatabase().GetSource() == "" {
		return nil, nil, fmt.Errorf("blog PostgreSQL configuration is required")
	}
	switch config.GetDatabase().GetDriver() {
	case "postgres", "postgresql", "pgx":
	default:
		return nil, nil, fmt.Errorf("blog requires PostgreSQL")
	}
	db, err := sql.Open("pgx", config.GetDatabase().GetSource())
	if err != nil {
		return nil, nil, fmt.Errorf("open blog database: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, nil, fmt.Errorf("connect blog database: %w", err)
	}
	return db, func() { _ = db.Close() }, nil
}

// NewEntDriver resolves the SQL driver through Plateau's Ent integration.
func NewEntDriver(config *corepb.Data, db *sql.DB) (dialect.Driver, error) {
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
	return sessions.NewPostgres(config, db)
}
