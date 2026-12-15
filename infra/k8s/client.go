// Package k8s provides Kubernetes client construction, Labeled Cluster Secret
// multi-cluster connection pooling, and idempotent tenant workload Namespace initialization.
package k8s

import (
	"errors"
	"fmt"
	"strings"
	"time"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// ProtoTimestamp converts a Kubernetes timestamp value to a Protobuf Timestamp,
// returning nil when Kubernetes leaves a metav1.Time field unset (zero).
func ProtoTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

const (
	// DefaultQPS is the default client-side request rate applied to Kubernetes REST configs.
	DefaultQPS float32 = 50
	// DefaultBurst is the default client-side burst applied to Kubernetes REST configs.
	DefaultBurst = 100
)

type clientOptions struct {
	qps        float32
	burst      int
	userAgent  string
	restConfig *rest.Config
}

// Option customizes Kubernetes REST config and client construction.
type Option func(*clientOptions)

// WithQPS overrides client-side QPS and burst limits on constructed REST configs.
func WithQPS(qps float32, burst int) Option {
	return func(o *clientOptions) {
		o.qps = qps
		o.burst = burst
	}
}

// WithUserAgent sets an explicit HTTP User-Agent on constructed REST configs.
func WithUserAgent(userAgent string) Option {
	return func(o *clientOptions) {
		o.userAgent = strings.TrimSpace(userAgent)
	}
}

// WithRESTConfig supplies an explicit base *rest.Config (cloned before modification)
// instead of loading from kubeconfig file or in-cluster environment.
func WithRESTConfig(cfg *rest.Config) Option {
	return func(o *clientOptions) {
		o.restConfig = cfg
	}
}

func resolveClientOptions(opts []Option) clientOptions {
	o := clientOptions{
		qps:   DefaultQPS,
		burst: DefaultBurst,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

func applyClientOptions(cfg *rest.Config, o clientOptions) *rest.Config {
	copied := rest.CopyConfig(cfg)
	if o.qps > 0 {
		copied.QPS = o.qps
	}
	if o.burst > 0 {
		copied.Burst = o.burst
	}
	if o.userAgent != "" {
		copied.UserAgent = o.userAgent
	}
	return copied
}

func normalizeConfig(cfg *k8spb.Cluster) (*k8spb.Cluster, error) {
	if cfg == nil {
		return nil, errors.New("k8s: cluster config is nil")
	}
	cloned := proto.Clone(cfg).(*k8spb.Cluster)
	if err := cloned.Apply(); err != nil {
		return nil, fmt.Errorf("k8s: config: %w", err)
	}
	if strings.TrimSpace(cloned.GetNamespace()) == "" {
		return nil, errors.New("k8s: config: namespace must not be empty")
	}
	return cloned, nil
}

// NewRESTConfig builds a *rest.Config from a Plateau Cluster configuration.
//
// Resolution order (unless overridden by WithRESTConfig):
//  1. Explicit cfg.kubeconfig file path when non-empty.
//  2. In-cluster service account credentials (rest.InClusterConfig).
//  3. Standard KUBECONFIG environment variable / ~/.kube/config loading rules.
func NewRESTConfig(cfg *k8spb.Cluster, opts ...Option) (*rest.Config, error) {
	normalized, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	o := resolveClientOptions(opts)
	return loadBaseRESTConfig(normalized, o)
}

func loadBaseRESTConfig(cfg *k8spb.Cluster, o clientOptions) (*rest.Config, error) {
	if o.restConfig != nil {
		return applyClientOptions(o.restConfig, o), nil
	}
	if path := strings.TrimSpace(cfg.GetKubeconfig()); path != "" {
		rc, err := clientcmd.BuildConfigFromFlags("", path)
		if err != nil {
			return nil, fmt.Errorf("k8s: load kubeconfig %q: %w", path, err)
		}
		return applyClientOptions(rc, o), nil
	}
	if rc, err := rest.InClusterConfig(); err == nil {
		return applyClientOptions(rc, o), nil
	}
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{},
	)
	rc, err := loader.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("k8s: load default kubernetes credentials: %w", err)
	}
	return applyClientOptions(rc, o), nil
}

// RESTConfigFromKubeconfig parses raw kubeconfig YAML bytes into a *rest.Config.
func RESTConfigFromKubeconfig(raw []byte, opts ...Option) (*rest.Config, error) {
	if len(raw) == 0 {
		return nil, errors.New("k8s: kubeconfig data is empty")
	}
	rc, err := clientcmd.RESTConfigFromKubeConfig(raw)
	if err != nil {
		return nil, fmt.Errorf("k8s: parse kubeconfig: %w", err)
	}
	return applyClientOptions(rc, resolveClientOptions(opts)), nil
}

// New constructs a required Kubernetes Clientset from Plateau Cluster configuration.
func New(cfg *k8spb.Cluster, opts ...Option) (kubernetes.Interface, error) {
	rc, err := NewRESTConfig(cfg, opts...)
	if err != nil {
		return nil, err
	}
	cs, err := kubernetes.NewForConfig(rc)
	if err != nil {
		return nil, fmt.Errorf("k8s: construct clientset: %w", err)
	}
	return cs, nil
}

// NewOptional constructs an optional Kubernetes Clientset from Plateau Cluster configuration.
//
// Return semantics:
//   - (nil, nil) — cfg is nil (not configured).
//   - (nil, err) — configured but invalid or credentials unavailable.
//   - (client, nil) — constructed successfully.
func NewOptional(cfg *k8spb.Cluster, opts ...Option) (kubernetes.Interface, error) {
	if cfg == nil {
		return nil, nil
	}
	return New(cfg, opts...)
}
