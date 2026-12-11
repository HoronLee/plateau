// Package mcp adapts the official Model Context Protocol Go SDK to Kratos
// server middleware, Plateau Actor/ClientID propagation, and ProtoJSON tools.
package mcp

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	security "github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authn/jwt"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	"github.com/Servora-Kit/servora/obs/metrics"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

// Kind identifies the MCP server transport in Kratos server contexts.
const Kind transport.Kind = "mcp"

// ErrInvalidToken marks bearer verification failures that map to HTTP 401
// Unauthorized with an RFC 9728 WWW-Authenticate challenge.
var ErrInvalidToken = auth.ErrInvalidToken

// BearerAuth carries the verified Plateau Actor and OAuth token metadata extracted at HTTP authn.
type BearerAuth struct {
	Actor      security.Actor
	ClientID   string
	Scopes     []string
	Expiration time.Time
}

// BearerVerifier validates a raw Bearer token and returns the authenticated Plateau Actor metadata.
// Return an error wrapping [ErrInvalidToken] when the token is malformed, expired, or untrusted.
type BearerVerifier func(ctx context.Context, token string, req *http.Request) (BearerAuth, error)

// OperationFilterFunc evaluates which Kratos operation names an authenticated Actor may see in tools/list.
type OperationFilterFunc func(ctx context.Context, actor security.Actor, operations []string) (map[string]bool, error)

// Registrar registers MCP tools or generated Proto service handlers onto a [Server].
type Registrar func(*Server)

// ServerOption configures a Plateau [Server], matching Servora HTTP/gRPC server options.
type ServerOption func(*serverOptions)

type serverOptions struct {
	app              *bootstrapv1.App
	obs              *obsv1.Observability
	metrics          *metrics.Metrics
	logger           *slog.Logger
	disableRateLimit bool
	hasJWTAuthn      bool
	jwtCfg           *jwtconfpb.JwtAuthnConfig
	jwtAuthn         *jwt.Authenticator
	implementation   *mcp.Implementation
	resourceMetadata *oauthex.ProtectedResourceMetadata
	metadataURL      string
	verifyBearer     BearerVerifier
	middlewares      []middleware.Middleware
	operationFilter  OperationFilterFunc
	registrars       []Registrar
	instructions     string
	clockSkew        time.Duration
}

// WithApp derives default MCP implementation metadata (app.name, app.version)
// and the default RFC 9728 Protected Resource URI (<app.external_url>/mcp).
func WithApp(app *bootstrapv1.App) ServerOption {
	return func(o *serverOptions) {
		o.app = app
	}
}

// WithObservability configures tracing, metrics, and structured logging for the MCP server.
func WithObservability(obs *obsv1.Observability, m *metrics.Metrics, l *slog.Logger) ServerOption {
	return func(o *serverOptions) {
		o.obs = obs
		o.metrics = m
		o.logger = l
	}
}

// WithoutRateLimit disables the default server rate-limiting middleware on MCP tool calls.
func WithoutRateLimit() ServerOption {
	return func(o *serverOptions) {
		o.disableRateLimit = true
	}
}

// WithJWTAuthn configures standard HumanClaims Bearer JWT verification and
// derives the default RFC 9728 AuthorizationServers list from cfg.issuer.
func WithJWTAuthn(cfg *jwtconfpb.JwtAuthnConfig, authn *jwt.Authenticator) ServerOption {
	return func(o *serverOptions) {
		o.hasJWTAuthn = true
		o.jwtCfg = cfg
		o.jwtAuthn = authn
	}
}

// WithImplementation overrides the MCP server implementation descriptor.
func WithImplementation(impl *mcp.Implementation) ServerOption {
	return func(o *serverOptions) {
		o.implementation = impl
	}
}

// WithResourceMetadata overrides RFC 9728 Protected Resource Metadata fields.
func WithResourceMetadata(meta *oauthex.ProtectedResourceMetadata) ServerOption {
	return func(o *serverOptions) {
		o.resourceMetadata = meta
	}
}

// WithMetadataURL overrides the Protected Resource Metadata URL advertised in WWW-Authenticate.
func WithMetadataURL(url string) ServerOption {
	return func(o *serverOptions) {
		o.metadataURL = url
	}
}

// WithBearerVerifier overrides the Bearer token verifier used on the MCP HTTP endpoint.
func WithBearerVerifier(verify BearerVerifier) ServerOption {
	return func(o *serverOptions) {
		o.verifyBearer = verify
	}
}

// WithMiddleware appends business/security Kratos server middlewares executed after the standard chain.
func WithMiddleware(mw ...middleware.Middleware) ServerOption {
	return func(o *serverOptions) {
		o.middlewares = slices.Clone(mw)
	}
}

// WithOperationFilter installs an authorization filter applied to Proto tools during tools/list.
func WithOperationFilter(fn OperationFilterFunc) ServerOption {
	return func(o *serverOptions) {
		o.operationFilter = fn
	}
}

// WithServices registers generated MCP service bindings or custom tools during NewServer.
func WithServices(registrars ...Registrar) ServerOption {
	return func(o *serverOptions) {
		o.registrars = slices.Clone(registrars)
	}
}

// WithInstructions sets optional server-level MCP instructions returned during initialization.
func WithInstructions(instructions string) ServerOption {
	return func(o *serverOptions) {
		o.instructions = instructions
	}
}

// WithClockSkew sets clock-skew tolerance for Bearer token expiration checks at the HTTP edge.
func WithClockSkew(d time.Duration) ServerOption {
	return func(o *serverOptions) {
		o.clockSkew = d
	}
}
