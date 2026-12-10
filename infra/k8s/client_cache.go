package k8s

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"k8s.io/client-go/rest"
)

// ClientFactory constructs a typed Kubernetes or CRD client from a defensive copy of a location's *rest.Config.
type ClientFactory[T any] func(*rest.Config) (T, error)

type cachedTypedClient[T any] struct {
	source      *rest.Config
	fingerprint [32]byte
	client      T
}

// ClientCache caches per-location typed Kubernetes/CRD clients (such as Knative Serving or
// CloudNativePG clientsets) backed by a multi-cluster Pool. Cached clients are automatically
// invalidated and rebuilt whenever the underlying regional Cluster Secret credentials rotate.
type ClientCache[T any] struct {
	pool    *Pool
	product string
	factory ClientFactory[T]

	mu      sync.RWMutex
	entries map[string]cachedTypedClient[T]
}

// NewClientCache constructs a regional typed-client cache bound to pool and product capability whitelist.
func NewClientCache[T any](pool *Pool, product string, factory ClientFactory[T]) (*ClientCache[T], error) {
	if pool == nil {
		return nil, errors.New("k8s: client cache pool is nil")
	}
	trimmed := strings.TrimSpace(product)
	if trimmed == "" {
		return nil, errors.New("k8s: client cache product must not be empty")
	}
	if factory == nil {
		return nil, errors.New("k8s: client cache factory is nil")
	}
	return &ClientCache[T]{
		pool:    pool,
		product: trimmed,
		factory: factory,
		entries: make(map[string]cachedTypedClient[T]),
	}, nil
}

// ClientFor returns the cached typed client for locationID enabled for the configured product,
// constructing or refreshing it transparently when credentials are first seen or rotated.
func (c *ClientCache[T]) ClientFor(locationID string) (T, error) {
	var zero T
	entry, err := c.pool.lookup(locationID, c.product)
	if err != nil {
		return zero, err
	}
	if entry.restConfig == nil {
		return zero, fmt.Errorf("k8s: location %q has no underlying rest.Config", entry.descriptor.LocationID)
	}

	locKey := entry.descriptor.LocationID
	c.mu.RLock()
	cached, ok := c.entries[locKey]
	c.mu.RUnlock()
	if ok && cached.source == entry.restConfig && cached.fingerprint == entry.fingerprint {
		return cached.client, nil
	}

	built, err := c.factory(rest.CopyConfig(entry.restConfig))
	if err != nil {
		return zero, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if snap := c.pool.snapshot.Load(); snap != nil {
		for k := range c.entries {
			if _, active := snap.byID[k]; !active {
				delete(c.entries, k)
			}
		}
	}

	if existing, exists := c.entries[locKey]; exists &&
		existing.source == entry.restConfig &&
		existing.fingerprint == entry.fingerprint {
		return existing.client, nil
	}

	if latest, latestErr := c.pool.lookup(locKey, c.product); latestErr == nil &&
		latest.restConfig == entry.restConfig &&
		latest.fingerprint == entry.fingerprint {
		c.entries[locKey] = cachedTypedClient[T]{
			source:      entry.restConfig,
			fingerprint: entry.fingerprint,
			client:      built,
		}
	}
	return built, nil
}
