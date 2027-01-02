// Package data implements stateless Kubernetes CRD and Secret storage for the DevOps control plane.
package data

import (
	"context"
	"fmt"
	"log/slog"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	devopsv1alpha1 "github.com/HoronLee/plateau/controller/api/devops/v1alpha1"
	"github.com/HoronLee/plateau/infra/k8s"
	"github.com/HoronLee/plateau/infra/location"
	"github.com/HoronLee/plateau/internal/ns"
	svrk8s "github.com/Servora-Kit/servora/infra/k8s"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	fgapkg "github.com/Servora-Kit/servora/infra/openfga"
	"github.com/google/wire"
	tektonv1 "github.com/tektoncd/pipeline/pkg/apis/pipeline/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
)

// ProviderSet wires stateless DevOps Kubernetes access, location discovery, repositories, OpenFGA, and NATS.
var ProviderSet = wire.NewSet(
	NewK8sPool,
	NewLocationHandler,
	NewControlClient,
	NewData,
	NewIdentityTokenExchanger,
	NewOCIRegistry,
	NewGitProvider,
	NewTektonResultsClient,
	NewArgoCDClient,
	NewRepoConnRepo,
	NewEnvRepo,
	NewApplicationRepo,
	NewPipelineRepo,
	NewPipelineRunRepo,
	NewDeploymentRepo,
	fgapkg.New,
	infranats.NewOptional,
)

// Data bundles shared management-cluster Kubernetes access and normalized DevOps runtime configuration.
type Data struct {
	pool    *k8s.Pool
	client  ctrlclient.Client
	control kubernetes.Interface
	cfg     *conf.Devops
	log     *slog.Logger
}

// NewData validates and bundles shared stateless data-layer dependencies.
func NewData(pool *k8s.Pool, client ctrlclient.Client, cfg *conf.Devops, logger *slog.Logger) (*Data, error) {
	if pool == nil {
		return nil, fmt.Errorf("devops data: k8s pool is nil")
	}
	if client == nil {
		return nil, fmt.Errorf("devops data: control client is nil")
	}
	// Pin core requests to the control cluster alongside the long-lived CRD
	// client. A regional pool refresh must not redirect namespace or Pod reads.
	control, err := pool.ClientFor(biz.DefaultControlLocation, ns.DevOps.Product)
	if err != nil {
		return nil, fmt.Errorf("devops data: resolve control client: %w", err)
	}
	normCfg, err := biz.NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Data{
		pool:    pool,
		client:  client,
		control: control,
		cfg:     normCfg,
		log:     logger.With("scope", "devops/data"),
	}, nil
}

// NewK8sPool constructs the hot-reloaded multi-cluster Kubernetes connection pool.
func NewK8sPool(cfg *k8spb.Cluster, logger *slog.Logger) (*k8s.Pool, func(), error) {
	return k8s.NewPool(context.Background(), cfg, logger)
}

// NewLocationHandler constructs the read-only LocationService handler filtered for DevOps clusters.
func NewLocationHandler(pool *k8s.Pool) (*location.Handler, error) {
	return location.NewHandler(pool, ns.DevOps.Product)
}

// NewControlClient constructs the management-cluster controller-runtime client registered with DevOps and Tekton CRDs.
func NewControlClient(pool *k8s.Pool) (ctrlclient.Client, error) {
	if pool == nil {
		return nil, fmt.Errorf("devops data: k8s pool is nil")
	}
	rc, err := pool.RESTConfigFor(biz.DefaultControlLocation, ns.DevOps.Product)
	if err != nil {
		return nil, fmt.Errorf("devops data: resolve control cluster rest config: %w", err)
	}
	return svrk8s.NewRuntimeClient(rc, devopsv1alpha1.AddToScheme, tektonv1.AddToScheme)
}

// NewScheme registers core/v1, devops.plateau.dev/v1alpha1, and tekton.dev/v1 into a Kubernetes runtime Scheme.
func NewScheme() (*runtime.Scheme, error) {
	return svrk8s.NewScheme(devopsv1alpha1.AddToScheme, tektonv1.AddToScheme)
}
