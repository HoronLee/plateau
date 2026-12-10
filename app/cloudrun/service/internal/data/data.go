// Package data implements PostgreSQL Ent catalog storage, regional Knative Serving orchestration,
// managed Kubernetes Secrets, and multi-pod log streaming for cloudrun.service.
package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"entgo.io/ent/dialect"
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent"
	_ "github.com/HoronLee/plateau/app/cloudrun/service/internal/data/ent/runtime"
	entdriver "github.com/HoronLee/plateau/infra/entgo"
	"github.com/HoronLee/plateau/infra/k8s"
	infrakafka "github.com/HoronLee/plateau/infra/kafka"
	"github.com/HoronLee/plateau/infra/location"
	fgapkg "github.com/HoronLee/plateau/infra/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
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
	NewServiceRepo,
	NewRevisionRepo,
	fgapkg.New,
	infrakafka.New,
)

// Data bundles shared Ent PostgreSQL and regional Kubernetes/Knative clients.
type Data struct {
	ent     *entmodel.Client
	pool    *k8s.Pool
	serving *k8s.ClientCache[servingclientset.Interface]
}

// NewData validates and bundles shared data-layer dependencies.
func NewData(client *entmodel.Client, pool *k8s.Pool) (*Data, error) {
	if client == nil {
		return nil, fmt.Errorf("cloudrun data: ent client is nil")
	}
	if pool == nil {
		return nil, fmt.Errorf("cloudrun data: k8s pool is nil")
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
	}, nil
}

// NewEntDriver constructs an Ent SQL driver owning its connection pool via Plateau's shared helper.
func NewEntDriver(config *corepb.Data) (dialect.Driver, error) {
	return entdriver.NewDriver(config)
}

// NewDBClient runs idempotent Ent schema migration for the CloudRun services table.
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
func NewLocationHandler(pool *k8s.Pool) (*location.Handler, error) {
	return location.NewHandler(pool, biz.ProductCloudRun, location.WithMetadataBuilder(buildCloudRunLocationMetadata))
}

func buildCloudRunLocationMetadata(desc location.Descriptor) (map[string]string, error) {
	md := map[string]string{
		"default_cpu":         biz.DefaultCPU,
		"min_cpu_milli":       strconv.FormatInt(biz.MinCPUMilli, 10),
		"max_cpu_milli":       strconv.FormatInt(biz.MaxCPUMilli, 10),
		"default_memory":      biz.DefaultMemory,
		"min_memory_bytes":    strconv.FormatInt(biz.MinMemoryBytes, 10),
		"max_memory_bytes":    strconv.FormatInt(biz.MaxMemoryBytes, 10),
		"max_instance_count":  strconv.Itoa(int(biz.MaxMaxInstanceCount)),
		"max_concurrency":     strconv.Itoa(int(biz.MaxConcurrency)),
		"max_timeout_seconds": strconv.Itoa(int(biz.MaxTimeoutSeconds)),
	}
	if runDomain := strings.TrimSpace(desc.Labels["run_domain"]); runDomain != "" {
		md["run_domain"] = runDomain
	}
	return md, nil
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
