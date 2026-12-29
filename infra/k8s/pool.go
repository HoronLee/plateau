package k8s

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"github.com/HoronLee/plateau/infra/location"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
)

var (
	// ErrLocationNotFound indicates that the target location does not exist or does not enable the requested product.
	ErrLocationNotFound = errors.New("k8s: location not found or capability not enabled")
	// ErrNamespaceConflict indicates an existing workload Namespace does not belong to the requested project.
	ErrNamespaceConflict = errors.New("k8s: workload namespace belongs to another project")
)

var _ location.Provider = (*Pool)(nil)

type poolOptions struct {
	mgmtClient kubernetes.Interface
	clientOpts []Option
}

// PoolOption configures multi-cluster Pool construction.
type PoolOption func(*poolOptions)

// WithManagementClient injects an existing management-cluster Kubernetes client
// used to watch Labeled Cluster Secrets (and reused as the local fallback client when applicable).
func WithManagementClient(client kubernetes.Interface) PoolOption {
	return func(o *poolOptions) {
		o.mgmtClient = client
	}
}

// WithClientOptions applies Option settings to REST configs constructed by the pool.
func WithClientOptions(opts ...Option) PoolOption {
	return func(o *poolOptions) {
		o.clientOpts = append(o.clientOpts, opts...)
	}
}

type clusterEntry struct {
	secretName       string
	descriptor       location.Descriptor
	allowAllProducts bool
	inCluster        bool
	capabilities     map[string]struct{}
	fingerprint      [32]byte
	restConfig       *rest.Config
	client           kubernetes.Interface
}

func (e *clusterEntry) supports(product string) bool {
	if e.allowAllProducts {
		return true
	}
	_, ok := e.capabilities[product]
	return ok
}

type poolSnapshot struct {
	ordered []*clusterEntry
	byID    map[string]*clusterEntry
}

// Pool maintains a hot-reloaded registry of regional Kubernetes clusters discovered from
// Labeled Cluster Secrets in the management cluster, with optional local in-cluster fallback.
type Pool struct {
	namespace       string
	localFallback   bool
	localRESTConfig *rest.Config
	localClient     kubernetes.Interface
	clientOpts      []Option
	logger          *slog.Logger

	lister   corelisters.SecretNamespaceLister
	mu       sync.Mutex
	snapshot atomic.Pointer[poolSnapshot]
}

// NewPoolOptional constructs an optional multi-cluster Pool.
// When cfg is nil, it returns (nil, nil, nil).
func NewPoolOptional(ctx context.Context, cfg *k8spb.Cluster, logger *slog.Logger, opts ...PoolOption) (*Pool, func(), error) {
	if cfg == nil {
		return nil, nil, nil
	}
	return NewPool(ctx, cfg, logger, opts...)
}

// NewPool constructs and synchronizes a multi-cluster Pool watching Labeled Cluster Secrets.
func NewPool(ctx context.Context, cfg *k8spb.Cluster, logger *slog.Logger, opts ...PoolOption) (*Pool, func(), error) {
	normalized, err := normalizeConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	var po poolOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&po)
		}
	}
	if logger == nil {
		logger = slog.Default()
	}

	co := resolveClientOptions(po.clientOpts)
	var localREST *rest.Config
	mgmtClient := po.mgmtClient
	if mgmtClient == nil {
		localREST, err = loadBaseRESTConfig(normalized, co)
		if err != nil {
			return nil, nil, err
		}
		mgmtClient, err = kubernetes.NewForConfig(localREST)
		if err != nil {
			return nil, nil, fmt.Errorf("k8s: construct management clientset: %w", err)
		}
	} else if co.restConfig != nil || strings.TrimSpace(normalized.GetKubeconfig()) != "" {
		localREST, err = loadBaseRESTConfig(normalized, co)
		if err != nil {
			return nil, nil, err
		}
	}

	ns := strings.TrimSpace(normalized.GetNamespace())
	selector := fmt.Sprintf("%s=%s", LabelSecretType, SecretTypeCluster)
	factory := informers.NewSharedInformerFactoryWithOptions(
		mgmtClient,
		0,
		informers.WithNamespace(ns),
		informers.WithTweakListOptions(func(lo *metav1.ListOptions) {
			lo.LabelSelector = selector
		}),
	)
	secretInformer := factory.Core().V1().Secrets()

	p := &Pool{
		namespace:       ns,
		localFallback:   normalized.GetLocalFallback(),
		localRESTConfig: localREST,
		localClient:     mgmtClient,
		clientOpts:      po.clientOpts,
		logger:          logger,
		lister:          secretInformer.Lister().Secrets(ns),
	}
	p.snapshot.Store(&poolSnapshot{byID: map[string]*clusterEntry{}})

	handler := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { p.rebuild() },
		UpdateFunc: func(any, any) { p.rebuild() },
		DeleteFunc: func(any) { p.rebuild() },
	}
	if _, err := secretInformer.Informer().AddEventHandler(handler); err != nil {
		return nil, nil, fmt.Errorf("k8s: register cluster secret event handler: %w", err)
	}

	stopCh := make(chan struct{})
	var stopOnce sync.Once
	cleanup := func() {
		stopOnce.Do(func() {
			close(stopCh)
			factory.Shutdown()
		})
	}

	factory.Start(stopCh)
	syncCtx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-syncCtx.Done():
		case <-stopCh:
			cancel()
		}
	}()
	synced := cache.WaitForCacheSync(syncCtx.Done(), secretInformer.Informer().HasSynced)
	cancel()
	if !synced {
		cleanup()
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("k8s: sync cluster secret informer: %w", err)
		}
		return nil, nil, errors.New("k8s: failed to sync cluster secret informer cache")
	}

	p.rebuild()
	return p, cleanup, nil
}

func (p *Pool) rebuild() {
	p.mu.Lock()
	defer p.mu.Unlock()

	secrets, err := p.lister.List(labels.Everything())
	if err != nil {
		p.logger.Error("failed to list cluster secrets from informer cache", "namespace", p.namespace, "err", err)
		return
	}
	sorted := slices.Clone(secrets)
	slices.SortFunc(sorted, func(a, b *corev1.Secret) int {
		return strings.Compare(a.Name, b.Name)
	})

	prev := p.snapshot.Load()
	byID := make(map[string]*clusterEntry, len(sorted)+1)

	for _, sec := range sorted {
		if sec.Labels[LabelSecretType] != SecretTypeCluster {
			continue
		}
		parsed, parseErr := parseClusterSecret(sec)
		if parseErr != nil {
			p.logger.Error("skipping invalid cluster secret",
				"namespace", sec.Namespace,
				"secret", sec.Name,
				"err", parseErr,
			)
			continue
		}
		if winner, dup := byID[parsed.locationID]; dup {
			p.logger.Warn("ignoring duplicate cluster secret for location",
				"location", parsed.locationID,
				"ignored_secret", sec.Name,
				"active_secret", winner.secretName,
			)
			continue
		}

		entry, buildErr := p.buildOrReuseEntry(prev, parsed)
		if buildErr != nil {
			p.logger.Error("skipping cluster secret with invalid client credentials",
				"namespace", sec.Namespace,
				"secret", sec.Name,
				"location", parsed.locationID,
				"err", buildErr,
			)
			continue
		}
		byID[parsed.locationID] = entry
	}

	if p.localFallback {
		if _, overridden := byID[DefaultLocalLocationID]; !overridden {
			byID[DefaultLocalLocationID] = &clusterEntry{
				descriptor: location.Descriptor{
					LocationID:  DefaultLocalLocationID,
					DisplayName: DefaultLocalDisplayName,
				},
				allowAllProducts: true,
				inCluster:        true,
				restConfig:       p.localRESTConfig,
				client:           p.localClient,
			}
		}
	}

	ordered := make([]*clusterEntry, 0, len(byID))
	for _, entry := range byID {
		ordered = append(ordered, entry)
	}
	slices.SortFunc(ordered, func(a, b *clusterEntry) int {
		return strings.Compare(a.descriptor.LocationID, b.descriptor.LocationID)
	})

	p.snapshot.Store(&poolSnapshot{
		ordered: ordered,
		byID:    byID,
	})
}

func (p *Pool) buildOrReuseEntry(prev *poolSnapshot, parsed parsedClusterSecret) (*clusterEntry, error) {
	if old, ok := prev.byID[parsed.locationID]; ok && !old.allowAllProducts && old.fingerprint == parsed.fingerprint {
		return &clusterEntry{
			secretName: parsed.secretName,
			descriptor: location.Descriptor{
				LocationID:  parsed.locationID,
				DisplayName: parsed.displayName,
				Labels:      maps.Clone(parsed.labels),
			},
			inCluster:    parsed.inCluster,
			capabilities: parsed.capabilities,
			fingerprint:  parsed.fingerprint,
			restConfig:   old.restConfig,
			client:       old.client,
		}, nil
	}

	var rc *rest.Config
	var client kubernetes.Interface
	if parsed.inCluster {
		rc = p.localRESTConfig
		client = p.localClient
	} else {
		var err error
		rc, err = RESTConfigFromKubeconfig(parsed.kubeconfig, p.clientOpts...)
		if err != nil {
			return nil, err
		}
		client, err = kubernetes.NewForConfig(rc)
		if err != nil {
			return nil, fmt.Errorf("construct clientset: %w", err)
		}
	}

	return &clusterEntry{
		secretName: parsed.secretName,
		descriptor: location.Descriptor{
			LocationID:  parsed.locationID,
			DisplayName: parsed.displayName,
			Labels:      maps.Clone(parsed.labels),
		},
		inCluster:    parsed.inCluster,
		capabilities: parsed.capabilities,
		fingerprint:  parsed.fingerprint,
		restConfig:   rc,
		client:       client,
	}, nil
}

// ListLocations returns all active locations supporting product, ordered by LocationID.
func (p *Pool) ListLocations(product string) []location.Descriptor {
	trimmed := strings.TrimSpace(product)
	if trimmed == "" {
		return nil
	}
	snap := p.snapshot.Load()
	out := make([]location.Descriptor, 0, len(snap.ordered))
	for _, entry := range snap.ordered {
		if !entry.supports(trimmed) {
			continue
		}
		out = append(out, cloneDescriptor(entry.descriptor))
	}
	return out
}

// GetLocation looks up one active location supporting product.
func (p *Pool) GetLocation(locationID, product string) (location.Descriptor, bool) {
	entry, err := p.lookup(locationID, product)
	if err != nil {
		return location.Descriptor{}, false
	}
	return cloneDescriptor(entry.descriptor), true
}

// ClientFor returns the cached Kubernetes Clientset for a location enabled for product.
func (p *Pool) ClientFor(locationID, product string) (kubernetes.Interface, error) {
	entry, err := p.lookup(locationID, product)
	if err != nil {
		return nil, err
	}
	if entry.client == nil {
		return nil, fmt.Errorf("%w: %q has no initialized client", ErrLocationNotFound, locationID)
	}
	return entry.client, nil
}

// ClusterUID returns the immutable kube-system Namespace UID of the regional cluster
// enabled for product, matching the cluster identity injected into node log collectors.
func (p *Pool) ClusterUID(ctx context.Context, locationID, product string) (string, error) {
	client, err := p.ClientFor(locationID, product)
	if err != nil {
		return "", err
	}
	ns, err := client.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("k8s: get kube-system namespace for location %q: %w", locationID, err)
	}
	uid := strings.TrimSpace(string(ns.UID))
	if uid == "" {
		return "", fmt.Errorf("k8s: location %q kube-system namespace has empty UID", locationID)
	}
	return uid, nil
}

// IsInCluster reports whether locationID enabled for product targets the local management cluster itself.
func (p *Pool) IsInCluster(locationID, product string) (bool, error) {
	entry, err := p.lookup(locationID, product)
	if err != nil {
		return false, err
	}
	return entry.inCluster, nil
}

// RESTConfigFor returns a defensive copy of the *rest.Config for a location enabled for product,
// suitable for constructing typed CRD clients (e.g. Knative Serving or CloudNativePG).
func (p *Pool) RESTConfigFor(locationID, product string) (*rest.Config, error) {
	entry, err := p.lookup(locationID, product)
	if err != nil {
		return nil, err
	}
	if entry.restConfig == nil {
		return nil, fmt.Errorf("k8s: location %q has no underlying rest.Config", locationID)
	}
	return rest.CopyConfig(entry.restConfig), nil
}

func (p *Pool) lookup(locationID, product string) (*clusterEntry, error) {
	loc := strings.TrimSpace(locationID)
	prod := strings.TrimSpace(product)
	if loc == "" || prod == "" {
		return nil, ErrLocationNotFound
	}
	snap := p.snapshot.Load()
	entry, ok := snap.byID[loc]
	if !ok || !entry.supports(prod) {
		return nil, fmt.Errorf("%w: location=%q product=%q", ErrLocationNotFound, loc, prod)
	}
	return entry, nil
}

func cloneDescriptor(d location.Descriptor) location.Descriptor {
	return location.Descriptor{
		LocationID:  d.LocationID,
		DisplayName: d.DisplayName,
		Labels:      maps.Clone(d.Labels),
	}
}
