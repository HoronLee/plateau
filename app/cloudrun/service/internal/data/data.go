// Package data manages the CloudRun service catalog, regional workloads, and application logs.
package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	entmodel "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent"
	_ "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/runtime"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/infra/location"
	"github.com/HoronLee/plateau/infra/logging"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	"github.com/google/wire"
	_ "github.com/jackc/pgx/v5/stdlib"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	servingclientset "knative.dev/serving/pkg/client/clientset/versioned"
)

// ProviderSet wires shared CloudRun persistence, Kubernetes multi-cluster pool, and repositories.
var ProviderSet = wire.NewSet(
	NewEntDriver,
	NewDBClient,
	NewK8sPool,
	NewLocationHandler,
	NewData,
	NewLogReader,
	NewServiceRepo,
	NewRevisionRepo,
	fgapkg.New,
	infranats.NewOptional,
)

// Data bundles shared Ent PostgreSQL catalog, regional Kubernetes/Knative clients, and runtime configuration.
type Data struct {
	ent     *entmodel.Client
	pool    *k8s.Pool
	serving *k8s.ClientCache[servingclientset.Interface]
	cfg     *conf.Cloudrun
	logging *logging.Reader
	log     *slog.Logger
}

// NewData validates and bundles shared data-layer dependencies.
func NewData(client *entmodel.Client, pool *k8s.Pool, cfg *conf.Cloudrun, logger *slog.Logger, logging *logging.Reader) (*Data, error) {
	if client == nil {
		return nil, fmt.Errorf("cloudrun data: ent client is nil")
	}
	if pool == nil {
		return nil, fmt.Errorf("cloudrun data: k8s pool is nil")
	}
	normCfg, err := biz.NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	servingCache, err := k8s.NewClientCache(pool, biz.ProductCloudRun, func(rc *rest.Config) (servingclientset.Interface, error) {
		return servingclientset.NewForConfig(rc)
	})
	if err != nil {
		return nil, err
	}
	return &Data{
		ent:     client,
		pool:    pool,
		serving: servingCache,
		cfg:     normCfg,
		logging: logging,
		log:     logger.With("scope", "cloudrun/data"),
	}, nil
}

// NewLogReader constructs the read-only ClickHouse application log reader.
func NewLogReader(cfg *clickhousepb.ClickHouse, settings *conf.Cloudrun) (*logging.Reader, func(), error) {
	return logging.Open(context.Background(), cfg, time.Duration(settings.GetLogRetentionDays())*24*time.Hour)
}

// NewEntDriver constructs an Ent SQL driver owning its connection pool via Plateau's shared helper.
func NewEntDriver(config *dbv1.Database) (dialect.Driver, error) {
	return entdriver.NewDriver(config)
}

// NewDBClient migrates the CloudRun service catalog table.
func NewDBClient(driver dialect.Driver) (*entmodel.Client, func(), error) {
	if driver == nil {
		return nil, nil, fmt.Errorf("cloudrun database driver is nil")
	}
	client := entmodel.NewClient(entmodel.Driver(driver))
	if err := client.Schema.Create(context.Background()); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("create cloudrun schema: %w", err)
	}
	return client, func() { _ = client.Close() }, nil
}

// NewK8sPool constructs the hot-reloaded multi-cluster Kubernetes connection pool.
func NewK8sPool(cfg *k8spb.Cluster, logger *slog.Logger) (*k8s.Pool, func(), error) {
	return k8s.NewPool(context.Background(), cfg, logger)
}

// NewLocationHandler constructs the shared read-only LocationService handler filtered for CloudRun.
func NewLocationHandler(pool *k8s.Pool, cfg *conf.Cloudrun) (*location.Handler, error) {
	normCfg, err := biz.NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	minMemBytes, _, maxMemBytes, err := biz.ParseConfiguredMemoryBounds(normCfg)
	if err != nil {
		return nil, err
	}
	staticMD := map[string]string{
		"default_cpu":                biz.FormatCPUMilli(normCfg.GetDefaultCpuMilli()),
		"min_cpu_milli":              strconv.Itoa(int(normCfg.GetMinCpuMilli())),
		"max_cpu_milli":              strconv.Itoa(int(normCfg.GetMaxCpuMilli())),
		"default_memory":             normCfg.GetDefaultMemory(),
		"min_memory_bytes":           strconv.FormatInt(minMemBytes, 10),
		"max_memory_bytes":           strconv.FormatInt(maxMemBytes, 10),
		"default_min_instance_count": strconv.Itoa(int(normCfg.GetDefaultMinInstanceCount())),
		"max_min_instance_count":     strconv.Itoa(int(normCfg.GetMaxMinInstanceCount())),
		"default_max_instance_count": strconv.Itoa(int(normCfg.GetDefaultMaxInstanceCount())),
		"max_instance_count":         strconv.Itoa(int(normCfg.GetMaxInstanceCountLimit())),
		"default_max_concurrency":    strconv.Itoa(int(normCfg.GetDefaultMaxConcurrency())),
		"max_concurrency":            strconv.Itoa(int(normCfg.GetMaxConcurrencyLimit())),
		"default_timeout_seconds":    strconv.Itoa(int(normCfg.GetDefaultTimeoutSeconds())),
		"max_timeout_seconds":        strconv.Itoa(int(normCfg.GetMaxTimeoutSeconds())),
	}

	return location.NewHandler(pool, biz.ProductCloudRun, location.WithMetadataBuilder(func(desc location.Descriptor) (map[string]string, error) {
		md := make(map[string]string, len(staticMD)+1)
		for k, v := range staticMD {
			md[k] = v
		}
		if runDomain := strings.TrimSpace(desc.Labels["run_domain"]); runDomain != "" {
			md["run_domain"] = runDomain
		}
		return md, nil
	}))
}

func (d *Data) clientsFor(locationID string) (kubernetes.Interface, servingclientset.Interface, error) {
	coreClient, err := d.pool.ClientFor(locationID, biz.ProductCloudRun)
	if err != nil {
		return nil, nil, err
	}
	servingClient, err := d.serving.ClientFor(locationID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve knative serving client for %q: %w", locationID, err)
	}
	return coreClient, servingClient, nil
}

func translateEntError(err error) error {
	if err == nil {
		return nil
	}
	if entmodel.IsNotFound(err) {
		return errors.Join(biz.ErrNotFound, err)
	}
	if entmodel.IsConstraintError(err) {
		return errors.Join(biz.ErrAlreadyExists, err)
	}
	return err
}
