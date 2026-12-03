package idp

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"golang.org/x/sync/singleflight"
)

const defaultHTTPTimeout = 10 * time.Second

// Option customizes external identity provider Registry runtime settings.
type Option func(*Registry)

// WithHTTPClient overrides the HTTP client used for upstream OIDC discovery, token exchange, and REST API calls.
func WithHTTPClient(client *http.Client) Option {
	return func(r *Registry) {
		if client != nil {
			r.httpClient = client
			if client.Timeout > 0 {
				r.timeout = client.Timeout
			}
		}
	}
}

type cachedAdapter struct {
	etag    string
	adapter Adapter
}

// Registry caches active external identity provider Adapter instances keyed by idp_id + etag with lazy singleflight discovery.
type Registry struct {
	providers  *biz.IdentityProviderUsecase
	httpClient *http.Client
	timeout    time.Duration

	mu      sync.RWMutex
	entries map[string]cachedAdapter
	sf      singleflight.Group
}

// NewRegistry constructs an external identity provider adapter registry.
func NewRegistry(providers *biz.IdentityProviderUsecase, opts ...Option) (*Registry, error) {
	if providers == nil {
		return nil, fmt.Errorf("idp registry: providers usecase is nil")
	}
	r := &Registry{
		providers:  providers,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},
		timeout:    defaultHTTPTimeout,
		entries:    make(map[string]cachedAdapter),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r, nil
}

// NewDefaultRegistry provides the default Wire-injectable Registry constructor.
func NewDefaultRegistry(providers *biz.IdentityProviderUsecase) (*Registry, error) {
	return NewRegistry(providers)
}

// Resolve returns an active Adapter for idpID, lazily discovering OIDC endpoints and evicting stale entries when etag changes or the provider is disabled.
func (r *Registry) Resolve(ctx context.Context, idpID string) (Adapter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	runtimeCfg, err := r.providers.ResolveActiveRuntime(ctx, idpID)
	if err != nil {
		r.evict(idpID)
		return nil, err
	}
	etag := runtimeCfg.Provider.GetEtag()

	r.mu.RLock()
	if cached, ok := r.entries[idpID]; ok && cached.etag == etag {
		r.mu.RUnlock()
		return cached.adapter, nil
	}
	r.mu.RUnlock()

	key := idpID + ":" + etag
	ch := r.sf.DoChan(key, func() (any, error) {
		r.mu.RLock()
		if cached, ok := r.entries[idpID]; ok && cached.etag == etag {
			r.mu.RUnlock()
			return cached.adapter, nil
		}
		r.mu.RUnlock()

		adapter, buildErr := r.buildAdapter(runtimeCfg)
		if buildErr != nil {
			return nil, buildErr
		}

		r.mu.Lock()
		r.entries[idpID] = cachedAdapter{
			etag:    etag,
			adapter: adapter,
		}
		r.mu.Unlock()
		return adapter, nil
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(Adapter), nil
	}
}

func (r *Registry) evict(idpID string) {
	r.mu.Lock()
	delete(r.entries, idpID)
	r.mu.Unlock()
}

func (r *Registry) buildAdapter(runtimeCfg *biz.ActiveIdentityProviderRuntime) (Adapter, error) {
	p := runtimeCfg.Provider
	switch p.GetTemplate() {
	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC,
		identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE:
		discCtx, cancel := context.WithTimeout(context.Background(), r.timeout)
		defer cancel()
		return newOIDCAdapter(
			discCtx,
			p.GetIssuer(),
			p.GetClientId(),
			runtimeCfg.ClientSecret,
			p.GetCallbackUrl(),
			p.GetScopes(),
			r.httpClient,
		)
	case identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB:
		return newGitHubAdapter(
			p.GetClientId(),
			runtimeCfg.ClientSecret,
			p.GetCallbackUrl(),
			p.GetScopes(),
			r.httpClient,
		)
	default:
		return nil, fmt.Errorf("%w: unsupported template %v", biz.ErrIdpUnavailable, p.GetTemplate())
	}
}
