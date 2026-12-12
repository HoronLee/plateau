package mcp

import (
	"context"
	"errors"
	"fmt"
	"github.com/Servora-Kit/servora/security/loopback"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	security "github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authn/jwt"
	servoratransport "github.com/Servora-Kit/servora/transport"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

const (
	// tokenExtraKeyBearerAuth stores verified BearerAuth inside go-sdk auth.TokenInfo.Extra
	// so MCP JSON-RPC session goroutines can restore Actor and ClientID into tool contexts.
	tokenExtraKeyBearerAuth    = "plateau.actor_auth"
	wellKnownProtectedResource = "/.well-known/oauth-protected-resource"
)

// HTTPRouter is satisfied by *github.com/go-kratos/kratos/v3/transport/http.Server
// and standard library *net/http.ServeMux.
type HTTPRouter interface {
	Handle(path string, h http.Handler)
}

// Server hosts a stateless MCP Streamable HTTP endpoint backed by Plateau security and Kratos middlewares.
type Server struct {
	mcpServer       *mcp.Server
	httpHandler     http.Handler
	metadataHandler http.Handler
	resourceURL     string
	resourceHost    string
	resourcePath    string
	metadataPath    string
	middlewares     []middleware.Middleware
	operationFilter OperationFilterFunc
	log             *slog.Logger

	mu             sync.RWMutex
	toolOperations map[string]string // tool name -> Kratos operation
}

// NewServer constructs a stateless Plateau MCP server and its HTTP/RFC 9728 handlers.
func NewServer(opts ...ServerOption) (*Server, error) {
	var o serverOptions
	for _, opt := range opts {
		opt(&o)
	}
	if o.hasJWTAuthn && (o.jwtCfg == nil || o.jwtAuthn == nil) {
		return nil, fmt.Errorf("mcp server: jwt config and authenticator are required")
	}

	impl, err := resolveImplementation(&o)
	if err != nil {
		return nil, err
	}
	meta, resourceURL, resourceHost, resourcePath, defaultMetaURL, err := resolveResourceMetadata(&o)
	if err != nil {
		return nil, err
	}

	if o.hasJWTAuthn {
		if aud := strings.TrimSpace(o.jwtCfg.GetAudience()); aud != "" {
			canonicalAud, _, _, _, audErr := parseEndpointURL(aud, true)
			if audErr != nil {
				return nil, fmt.Errorf("mcp server: invalid jwt audience: %w", audErr)
			}
			if canonicalAud != resourceURL {
				return nil, fmt.Errorf("mcp server: jwt audience %q does not match resource %q", canonicalAud, resourceURL)
			}
		}
	}

	verifyBearer := o.verifyBearer
	if verifyBearer == nil && o.jwtAuthn != nil {
		verifyBearer = newHumanJWTBearerVerifier(o.jwtAuthn)
	}
	if verifyBearer == nil {
		return nil, fmt.Errorf("mcp server: bearer verifier is required")
	}

	metadataURL := strings.TrimSpace(o.metadataURL)
	metadataPath := wellKnownProtectedResource
	if metadataURL == "" {
		metadataURL = defaultMetaURL
	} else {
		_, _, parsedMetaPath, _, metaErr := parseEndpointURL(metadataURL, true)
		if metaErr != nil {
			return nil, fmt.Errorf("mcp server: invalid metadata_url: %w", metaErr)
		}
		metadataPath = parsedMetaPath
	}

	log := o.logger
	if log == nil {
		log = slog.Default()
	}
	log = log.With("scope", "transport/server/mcp", "server", impl.Name)

	mcpSrv := mcp.NewServer(&impl, &mcp.ServerOptions{
		Instructions: o.instructions,
		Logger:       log,
		Capabilities: &mcp.ServerCapabilities{
			Tools: &mcp.ToolCapabilities{},
		},
	})

	s := &Server{
		mcpServer:       mcpSrv,
		resourceURL:     resourceURL,
		resourceHost:    resourceHost,
		resourcePath:    resourcePath,
		metadataPath:    metadataPath,
		middlewares:     servoratransport.ServerMiddleware(o.obs, o.metrics, log, !o.disableRateLimit, o.middlewares...),
		operationFilter: o.operationFilter,
		log:             log,
		toolOperations:  make(map[string]string),
	}

	if s.operationFilter != nil {
		mcpSrv.AddReceivingMiddleware(s.listToolsFilterMiddleware())
	}
	registerWhoamiTool(s)
	for _, register := range o.registrars {
		register(s)
	}

	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return s.mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		DisableLocalhostProtection:   true,
		PropagateRequestCancellation: true,
		Logger:                       log,
	})

	bearerMiddleware := auth.RequireBearerToken(adaptBearerVerifier(verifyBearer), &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: metadataURL,
		Scopes:              slices.Clone(meta.ScopesSupported),
		ClockSkew:           o.clockSkew,
	})
	s.httpHandler = s.wrapHTTPHandler(bearerMiddleware(streamable))
	s.metadataHandler = auth.ProtectedResourceMetadataHandler(&meta)

	return s, nil
}

// RegisterHTTPServer mounts the MCP Streamable HTTP endpoint together with both
// root and RFC 9728 §3.1 path-inserted Protected Resource Metadata routes onto r.
func RegisterHTTPServer(r HTTPRouter, srv *Server) {
	r.Handle(srv.resourcePath, srv.httpHandler)
	r.Handle(srv.metadataPath, srv.metadataHandler)
	if pathInserted := wellKnownProtectedResource + srv.resourcePath; pathInserted != srv.metadataPath {
		r.Handle(pathInserted, srv.metadataHandler)
	}
}

// Handler returns the HTTP handler for the stateless Streamable HTTP /mcp endpoint.
func (s *Server) Handler() http.Handler {
	return s.httpHandler
}

// ProtectedResourceMetadataHandler returns the RFC 9728 metadata HTTP handler.
func (s *Server) ProtectedResourceMetadataHandler() http.Handler {
	return s.metadataHandler
}

func resolveImplementation(o *serverOptions) (mcp.Implementation, error) {
	var impl mcp.Implementation
	if o.implementation != nil {
		impl = *o.implementation
	}
	impl.Name = strings.TrimSpace(impl.Name)
	if impl.Name == "" {
		impl.Name = strings.TrimSpace(o.app.GetName())
	}
	if impl.Name == "" {
		return mcp.Implementation{}, fmt.Errorf("mcp server: implementation name is required")
	}
	impl.Version = strings.TrimSpace(impl.Version)
	if impl.Version == "" {
		impl.Version = strings.TrimSpace(o.app.GetVersion())
	}
	if impl.Version == "" {
		impl.Version = "v0.0.0"
	}
	return impl, nil
}

func resolveResourceMetadata(o *serverOptions) (meta oauthex.ProtectedResourceMetadata, resourceURL, resourceHost, resourcePath, defaultMetaURL string, err error) {
	if o.resourceMetadata != nil {
		meta = *o.resourceMetadata
	}
	rawResource := strings.TrimSpace(meta.Resource)
	if rawResource == "" {
		if externalURL := strings.TrimRight(strings.TrimSpace(o.app.GetExternalUrl()), "/"); externalURL != "" {
			rawResource = externalURL + "/mcp"
		}
	}
	resourceURL, resourceHost, resourcePath, defaultMetaURL, err = parseEndpointURL(rawResource, true)
	if err != nil {
		return oauthex.ProtectedResourceMetadata{}, "", "", "", "", err
	}

	rawAuthServers := meta.AuthorizationServers
	if len(rawAuthServers) == 0 {
		if issuer := strings.TrimSpace(o.jwtCfg.GetIssuer()); issuer != "" {
			rawAuthServers = []string{issuer}
		}
	}
	if len(rawAuthServers) == 0 {
		return oauthex.ProtectedResourceMetadata{}, "", "", "", "", fmt.Errorf("mcp server: at least one authorization server is required")
	}
	authServers := make([]string, 0, len(rawAuthServers))
	for _, raw := range rawAuthServers {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return oauthex.ProtectedResourceMetadata{}, "", "", "", "", fmt.Errorf("mcp server: authorization server URL must not be empty")
		}
		authServers = append(authServers, trimmed)
	}

	meta.Resource = resourceURL
	meta.AuthorizationServers = authServers
	meta.ScopesSupported = slices.Clone(meta.ScopesSupported)
	if len(meta.BearerMethodsSupported) == 0 {
		meta.BearerMethodsSupported = []string{"header"}
	} else {
		meta.BearerMethodsSupported = slices.Clone(meta.BearerMethodsSupported)
	}
	return meta, resourceURL, resourceHost, resourcePath, defaultMetaURL, nil
}

func newHumanJWTBearerVerifier(authn *jwt.Authenticator) BearerVerifier {
	return func(ctx context.Context, token string, _ *http.Request) (BearerAuth, error) {
		claims, actor, err := jwt.AuthenticateClaimsFor[jwt.HumanClaims](ctx, authn, "Bearer "+token)
		if err != nil {
			if errors.Is(err, jwt.ErrInvalidToken) || errors.Is(err, jwt.ErrMissingCredentials) ||
				errors.Is(err, jwt.ErrMalformedCredentials) || errors.Is(err, jwt.ErrActorMapping) {
				return BearerAuth{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
			}
			return BearerAuth{}, err
		}
		var exp time.Time
		if claims.ExpiresAt != nil {
			exp = claims.ExpiresAt.Time
		}
		return BearerAuth{
			Actor:      actor,
			ClientID:   claims.GetClientID(),
			Expiration: exp,
		}, nil
	}
}

func (s *Server) wrapHTTPHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowedHost(r.Context(), r.Host, s.resourceHost) {
			http.Error(w, fmt.Sprintf("Forbidden: invalid Host header %q", r.Host), http.StatusForbidden)
			return
		}
		if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-Ip") == "" {
			if ip := hostOnly(r.RemoteAddr); ip != "" {
				cloned := r.Header.Clone()
				cloned.Set("X-Real-Ip", ip)
				r2 := r.Clone(r.Context())
				r2.Header = cloned
				r = r2
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) listToolsFilterMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if err != nil || method != "tools/list" {
				return res, err
			}
			listRes, ok := res.(*mcp.ListToolsResult)
			if !ok || len(listRes.Tools) == 0 {
				return res, nil
			}
			authn, ok := bearerAuthFromExtra(req.GetExtra())
			if !ok {
				listRes.Tools = nil
				return listRes, nil
			}

			s.mu.RLock()
			opsSet := make(map[string]struct{}, len(listRes.Tools))
			ops := make([]string, 0, len(listRes.Tools))
			toolOps := make(map[string]string, len(listRes.Tools))
			for _, t := range listRes.Tools {
				if op, hasOp := s.toolOperations[t.Name]; hasOp {
					toolOps[t.Name] = op
					if _, seen := opsSet[op]; !seen {
						opsSet[op] = struct{}{}
						ops = append(ops, op)
					}
				}
			}
			s.mu.RUnlock()

			if len(ops) == 0 {
				return listRes, nil
			}
			allowed, err := s.operationFilter(withBearerAuth(ctx, authn), authn.Actor, ops)
			if err != nil {
				return nil, fmt.Errorf("authorize tools/list: %w", err)
			}

			filtered := make([]*mcp.Tool, 0, len(listRes.Tools))
			for _, t := range listRes.Tools {
				op, hasOp := toolOps[t.Name]
				if !hasOp || allowed[op] {
					filtered = append(filtered, t)
				}
			}
			listRes.Tools = filtered
			return listRes, nil
		}
	}
}

func adaptBearerVerifier(verify BearerVerifier) auth.TokenVerifier {
	return func(ctx context.Context, token string, req *http.Request) (*auth.TokenInfo, error) {
		authn, err := verify(ctx, token, req)
		if err != nil {
			return nil, err
		}
		if !authn.Actor.Valid() || authn.Actor.Type == security.ActorTypeAnonymous {
			return nil, fmt.Errorf("%w: invalid authenticated actor", auth.ErrInvalidToken)
		}
		return &auth.TokenInfo{
			Scopes:     slices.Clone(authn.Scopes),
			Expiration: authn.Expiration,
			UserID:     string(authn.Actor.Type) + ":" + authn.Actor.ID,
			Extra: map[string]any{
				tokenExtraKeyBearerAuth: authn,
			},
		}, nil
	}
}

func bearerAuthFromExtra(extra *mcp.RequestExtra) (BearerAuth, bool) {
	if extra == nil || extra.TokenInfo == nil || extra.TokenInfo.Extra == nil {
		return BearerAuth{}, false
	}
	authn, ok := extra.TokenInfo.Extra[tokenExtraKeyBearerAuth].(BearerAuth)
	if !ok || !authn.Actor.Valid() || authn.Actor.Type == security.ActorTypeAnonymous {
		return BearerAuth{}, false
	}
	return authn, true
}

func withBearerAuth(ctx context.Context, authn BearerAuth) context.Context {
	ctx = security.WithActor(ctx, authn.Actor)
	ctx = security.WithClientID(ctx, authn.ClientID)
	return ctx
}

func parseEndpointURL(raw string, requireNonRootPath bool) (canonical, host, cleanPath, defaultMetadataURL string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", "", fmt.Errorf("mcp server: resource_url is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", "", "", "", fmt.Errorf("mcp server: parse resource_url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", "", "", "", fmt.Errorf("mcp server: resource_url scheme must be http or https")
	}
	if u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return "", "", "", "", fmt.Errorf("mcp server: resource_url must be an origin+path URI without userinfo, query, or fragment")
	}
	if requireNonRootPath && (u.Path == "" || u.Path == "/") {
		return "", "", "", "", fmt.Errorf("mcp server: resource_url must include an endpoint path such as /mcp")
	}
	hostname := strings.ToLower(u.Hostname())
	if scheme == "http" && !loopback.IsLoopbackHost(hostname) {
		return "", "", "", "", fmt.Errorf("mcp server: http resource_url is restricted to loopback hosts, got %q", hostname)
	}
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	origin := scheme + "://" + u.Host
	return u.String(), hostname, u.Path, origin + wellKnownProtectedResource, nil
}

func allowedHost(ctx context.Context, reqHost, resourceHost string) bool {
	localAddr, ok := ctx.Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || localAddr == nil {
		return true
	}
	if !loopback.IsLoopbackHost(hostOnly(localAddr.String())) {
		return true
	}
	h := hostOnly(reqHost)
	if h == "" {
		return false
	}
	return loopback.IsLoopbackHost(h) || strings.EqualFold(h, resourceHost)
}

func hostOnly(hostport string) string {
	trimmed := strings.TrimSpace(hostport)
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(trimmed, "[]")
}
