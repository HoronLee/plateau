// Package cimd resolves OAuth Client ID Metadata Documents (draft-ietf-oauth-client-id-metadata-document).
package cimd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	"github.com/HoronLee/plateau/security/safehttp"
	"github.com/Servora-Kit/servora/infra/cache"
	"github.com/Servora-Kit/servora/security/loopback"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/sync/singleflight"
)

const (
	// MaxDocumentBytes caps CIMD JSON payload size at 5 KiB per specification guidance.
	MaxDocumentBytes int64 = 5 << 10

	defaultCacheTTL = 10 * time.Minute
	minCacheTTL     = time.Minute
	maxCacheTTL     = 24 * time.Hour
	cacheKeyPrefix  = "identity:cimd:"
)

var (
	// ErrDisabled indicates CIMD support is turned off in OIDC configuration.
	ErrDisabled = errors.New("cimd: client metadata documents are disabled")
	// ErrInvalidClientID indicates client_id is not a valid CIMD HTTPS metadata URL.
	ErrInvalidClientID = errors.New("cimd: invalid client metadata URL")
	// ErrInvalidMetadata indicates the fetched document violated CIMD security invariants.
	ErrInvalidMetadata = errors.New("cimd: invalid client metadata document")
)

// Metadata represents a validated OAuth Client ID Metadata Document.
type Metadata struct {
	oauthex.ClientRegistrationMetadata
	ClientID string `json:"client_id"`
}

// MarshalJSON encodes the embedded OAuth client registration metadata together with client_id.
// Explicit marshaling avoids method promotion from oauthex.ClientRegistrationMetadata dropping client_id.
func (m Metadata) MarshalJSON() ([]byte, error) {
	base, err := json.Marshal(&m.ClientRegistrationMetadata)
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(base, &obj); err != nil {
		return nil, err
	}
	clientID, err := json.Marshal(m.ClientID)
	if err != nil {
		return nil, err
	}
	obj["client_id"] = clientID
	return json.Marshal(obj)
}

// UnmarshalJSON decodes both the embedded OAuth client registration metadata and client_id.
func (m *Metadata) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &m.ClientRegistrationMetadata); err != nil {
		return err
	}
	var id struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	m.ClientID = id.ClientID
	return nil
}

// DisplayName returns client_name when present, falling back to client_id.
func (m *Metadata) DisplayName() string {
	if name := strings.TrimSpace(m.ClientName); name != "" {
		return name
	}
	return m.ClientID
}

// AllowedGrantTypes returns normalized grant types (defaulting to authorization_code and refresh_token).
func (m *Metadata) AllowedGrantTypes() []string {
	if len(m.GrantTypes) == 0 {
		return []string{"authorization_code", "refresh_token"}
	}
	return slices.Clone(m.GrantTypes)
}

// AllowedResponseTypes returns normalized response types (defaulting to code per RFC 7591).
func (m *Metadata) AllowedResponseTypes() []string {
	if len(m.ResponseTypes) == 0 {
		return []string{biz.ResponseTypeCode}
	}
	return slices.Clone(m.ResponseTypes)
}

// AllowedScopes returns space-split scopes declared by the document, or fallback when omitted.
func (m *Metadata) AllowedScopes(fallback []string) []string {
	fields := strings.Fields(m.Scope)
	if len(fields) == 0 {
		return slices.Clone(fallback)
	}
	return fields
}

// IsMetadataURL reports whether raw satisfies CIMD client_id URL syntax requirements:
// HTTPS (or loopback HTTP when allowLoopbackHTTP is true), non-root path without dot segments,
// and no userinfo, query, or fragment.
func IsMetadataURL(raw string, allowLoopbackHTTP bool) bool {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "?#") {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return false
	}
	switch parsed.Scheme {
	case "https":
	case "http":
		if !allowLoopbackHTTP || !loopback.IsLoopbackHost(parsed.Hostname()) {
			return false
		}
	default:
		return false
	}
	if parsed.Path == "" || parsed.Path == "/" || !strings.HasPrefix(parsed.Path, "/") {
		return false
	}
	for _, seg := range strings.Split(parsed.Path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

type options struct {
	enabled           bool
	allowLoopbackHTTP bool
	allowFakeIP       bool
	maxBytes          int64
	httpClient        *http.Client
	cache             *cache.Support
	logger            *slog.Logger
}

// Option customizes Resolver construction.
type Option func(*options)

// WithEnabled toggles whether Resolver accepts CIMD lookups (enabled by default).
func WithEnabled(enabled bool) Option {
	return func(o *options) {
		o.enabled = enabled
	}
}

// WithAllowLoopbackHTTP permits loopback HTTP CIMD URLs for local development and testing.
func WithAllowLoopbackHTTP(allow bool) Option {
	return func(o *options) {
		o.allowLoopbackHTTP = allow
	}
}

// WithAllowFakeIP permits HTTPS CIMD fetches over local TUN Fake-IP ranges during local development.
func WithAllowFakeIP(allow bool) Option {
	return func(o *options) {
		o.allowFakeIP = allow
	}
}

// WithLogger sets the structured logger used to record CIMD resolution failures.
func WithLogger(logger *slog.Logger) Option {
	return func(o *options) {
		o.logger = logger
	}
}

// WithHTTPClient injects a pre-configured SSRF-safe *http.Client.
func WithHTTPClient(client *http.Client) Option {
	return func(o *options) {
		o.httpClient = client
	}
}

// WithCache injects a shared cache.Support instance.
func WithCache(support *cache.Support) Option {
	return func(o *options) {
		o.cache = support
	}
}

// Resolver fetches, validates, and caches CIMD metadata documents.
type Resolver struct {
	enabled           bool
	allowLoopbackHTTP bool
	maxBytes          int64
	httpClient        *http.Client
	cache             *cache.Support
	log               *slog.Logger
	inflight          singleflight.Group
}

// NewResolver constructs a CIMD Resolver backed by safehttp and infra/cache.
func NewResolver(opts ...Option) (*Resolver, error) {
	cfg := options{
		enabled:  true,
		maxBytes: MaxDocumentBytes,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.httpClient == nil {
		client, err := safehttp.NewClient(
			safehttp.WithAllowLoopbackHTTP(cfg.allowLoopbackHTTP),
			safehttp.WithAllowFakeIP(cfg.allowFakeIP),
		)
		if err != nil {
			return nil, err
		}
		cfg.httpClient = client
	}
	if cfg.cache == nil {
		cfg.cache = cache.NewSupport(cache.NewMemoryStore(), cache.Options{
			TTL:          defaultCacheTTL,
			Singleflight: true,
		})
	}
	log := cfg.logger
	if log == nil {
		log = slog.Default()
	}
	return &Resolver{
		enabled:           cfg.enabled,
		allowLoopbackHTTP: cfg.allowLoopbackHTTP,
		maxBytes:          cfg.maxBytes,
		httpClient:        cfg.httpClient,
		cache:             cfg.cache,
		log:               log.With("scope", "identity/oidc/cimd"),
	}, nil
}

// Enabled reports whether CIMD resolution is active.
func (r *Resolver) Enabled() bool {
	return r.enabled
}

// IsClientID reports whether clientID is a syntactically valid CIMD URL for this resolver's mode.
func (r *Resolver) IsClientID(clientID string) bool {
	return r.enabled && IsMetadataURL(clientID, r.allowLoopbackHTTP)
}

// Resolve fetches and validates the metadata document for clientID, using cached bytes when fresh.
func (r *Resolver) Resolve(ctx context.Context, clientID string) (*Metadata, error) {
	if !r.enabled {
		return nil, ErrDisabled
	}
	if !IsMetadataURL(clientID, r.allowLoopbackHTTP) {
		return nil, ErrInvalidClientID
	}

	cacheKey := cacheKeyPrefix + clientID
	if r.cache.Enabled() {
		if cached, err := r.cache.Get(ctx, cacheKey); err == nil && len(cached) > 0 {
			var doc Metadata
			if err := json.Unmarshal(cached, &doc); err == nil {
				return &doc, nil
			}
		}
	}

	val, err, _ := r.inflight.Do(clientID, func() (any, error) {
		doc, ttl, cacheable, err := r.fetchAndValidate(ctx, clientID)
		if err != nil {
			return nil, err
		}
		if cacheable && r.cache.Enabled() {
			if encoded, marshalErr := json.Marshal(doc); marshalErr == nil {
				_ = r.cache.Set(ctx, cacheKey, encoded, ttl)
			}
		}
		return doc, nil
	})
	if err != nil {
		r.log.WarnContext(ctx, "resolve CIMD client metadata failed", "client_id", clientID, "err", err)
		return nil, err
	}
	cloned := *(val.(*Metadata))
	cloned.RedirectURIs = slices.Clone(cloned.RedirectURIs)
	cloned.GrantTypes = slices.Clone(cloned.GrantTypes)
	cloned.ResponseTypes = slices.Clone(cloned.ResponseTypes)
	cloned.Contacts = slices.Clone(cloned.Contacts)
	return &cloned, nil
}

func (r *Resolver) fetchAndValidate(ctx context.Context, clientID string) (*Metadata, time.Duration, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%w: %w", ErrInvalidClientID, err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, 0, false, fmt.Errorf("cimd: fetch metadata: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, 0, false, fmt.Errorf("cimd: unexpected status %d", resp.StatusCode)
	}
	body, err := safehttp.ReadBounded(resp.Body, r.maxBytes)
	if err != nil {
		return nil, 0, false, fmt.Errorf("cimd: read metadata: %w", err)
	}

	doc, err := parseAndValidate(body, clientID)
	if err != nil {
		return nil, 0, false, err
	}
	ttl, cacheable := resolveCacheTTL(resp.Header.Values("Cache-Control"))
	return doc, ttl, cacheable, nil
}

func parseAndValidate(body []byte, expectedClientID string) (*Metadata, error) {
	var envelope struct {
		ClientSecret any `json:"client_secret"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: malformed JSON: %w", ErrInvalidMetadata, err)
	}
	if envelope.ClientSecret != nil {
		return nil, fmt.Errorf("%w: symmetric client_secret is forbidden", ErrInvalidMetadata)
	}
	var doc Metadata
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: malformed JSON: %w", ErrInvalidMetadata, err)
	}
	if doc.ClientID != expectedClientID {
		return nil, fmt.Errorf("%w: client_id mismatch", ErrInvalidMetadata)
	}
	switch doc.TokenEndpointAuthMethod {
	case "", biz.AuthMethodNone:
		doc.TokenEndpointAuthMethod = biz.AuthMethodNone
	default:
		return nil, fmt.Errorf("%w: unsupported token_endpoint_auth_method %q", ErrInvalidMetadata, doc.TokenEndpointAuthMethod)
	}
	if len(doc.RedirectURIs) == 0 {
		return nil, fmt.Errorf("%w: redirect_uris must not be empty", ErrInvalidMetadata)
	}
	for _, uri := range doc.RedirectURIs {
		if err := biz.ValidateClientRedirectURI(biz.AppTypeNative, uri); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidMetadata, err)
		}
	}
	if slices.Contains(doc.GrantTypes, "client_credentials") {
		return nil, fmt.Errorf("%w: client_credentials grant is forbidden for CIMD clients", ErrInvalidMetadata)
	}
	if len(doc.GrantTypes) > 0 && !slices.Contains(doc.GrantTypes, "authorization_code") {
		return nil, fmt.Errorf("%w: grant_types must include authorization_code", ErrInvalidMetadata)
	}
	if len(doc.ResponseTypes) > 0 && !slices.Contains(doc.ResponseTypes, biz.ResponseTypeCode) {
		return nil, fmt.Errorf("%w: response_types must include code", ErrInvalidMetadata)
	}
	if doc.LogoURI != "" {
		safeLogo, ok := biz.SanitizeSafeImageURL(doc.LogoURI)
		if !ok {
			return nil, fmt.Errorf("%w: invalid logo_uri", ErrInvalidMetadata)
		}
		doc.LogoURI = safeLogo
	}
	if doc.ClientURI != "" {
		if _, ok := biz.SanitizeSafeImageURL(doc.ClientURI); !ok {
			return nil, fmt.Errorf("%w: invalid client_uri", ErrInvalidMetadata)
		}
	}
	return &doc, nil
}

func resolveCacheTTL(headers []string) (time.Duration, bool) {
	hasMaxAge := false
	var parsedTTL time.Duration
	for _, header := range headers {
		for _, part := range strings.Split(header, ",") {
			directive := strings.ToLower(strings.TrimSpace(part))
			if directive == "no-store" {
				return 0, false
			}
			if after, ok := strings.CutPrefix(directive, "max-age="); ok {
				seconds, err := strconv.ParseInt(strings.Trim(after, `"`), 10, 64)
				if err == nil {
					hasMaxAge = true
					parsedTTL = time.Duration(seconds) * time.Second
				}
			}
		}
	}
	if !hasMaxAge {
		return defaultCacheTTL, true
	}
	if parsedTTL < minCacheTTL {
		return minCacheTTL, true
	}
	if parsedTTL > maxCacheTTL {
		return maxCacheTTL, true
	}
	return parsedTTL, true
}
