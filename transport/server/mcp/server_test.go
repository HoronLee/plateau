package mcp_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	securityerrorspb "github.com/HoronLee/plateau/api/gen/go/plateau/security/errors/v1"
	jwtkeypb "github.com/HoronLee/plateau/api/gen/go/plateau/security/jwt/v1"
	mcppb "github.com/HoronLee/plateau/api/gen/go/plateau/security/mcp/v1"
	security "github.com/HoronLee/plateau/security"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	platmcp "github.com/HoronLee/plateau/transport/server/mcp"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	"github.com/go-jose/go-jose/v4"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestServerProtectedResourceMetadataAndHostGuard(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	resourceURL := httpSrv.URL + "/mcp"
	srv, err := platmcp.NewServer(
		platmcp.WithImplementation(&mcp.Implementation{
			Name:    "plateau-test",
			Version: "1.0.0",
		}),
		platmcp.WithResourceMetadata(&oauthex.ProtectedResourceMetadata{
			Resource:             resourceURL,
			ResourceName:         "Plateau Test MCP",
			AuthorizationServers: []string{"http://127.0.0.1:20000"},
		}),
		platmcp.WithBearerVerifier(func(_ context.Context, token string, _ *http.Request) (platmcp.BearerAuth, error) {
			if token != "valid-token" {
				return platmcp.BearerAuth{}, fmt.Errorf("%w: bad token", platmcp.ErrInvalidToken)
			}
			return platmcp.BearerAuth{
				Actor:      security.Actor{Type: security.ActorTypeHuman, ID: "usr_01"},
				ClientID:   "https://client.example/mcp.json",
				Expiration: time.Now().Add(5 * time.Minute),
			}, nil
		}),
	)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	platmcp.RegisterHTTPServer(mux, srv)

	// 1. Missing bearer token returns 401 + WWW-Authenticate challenge pointing to metadata.
	unauthResp, err := httpSrv.Client().Post(resourceURL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST /mcp unauthenticated error = %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", unauthResp.StatusCode)
	}
	challenges, err := oauthex.ParseWWWAuthenticate(unauthResp.Header.Values("WWW-Authenticate"))
	if err != nil || len(challenges) == 0 {
		t.Fatalf("ParseWWWAuthenticate(%v) = %v, %v", unauthResp.Header.Values("WWW-Authenticate"), challenges, err)
	}
	metaURL := challenges[0].Params["resource_metadata"]
	if want := httpSrv.URL + "/.well-known/oauth-protected-resource"; metaURL != want {
		t.Fatalf("resource_metadata = %q, want %q", metaURL, want)
	}

	// 2. Protected resource metadata passes SDK RFC 9728 validation and CORS preflight.
	meta, err := oauthex.GetProtectedResourceMetadata(context.Background(), metaURL, resourceURL, httpSrv.Client())
	if err != nil {
		t.Fatalf("GetProtectedResourceMetadata() error = %v", err)
	}
	if !slices.Equal(meta.AuthorizationServers, []string{"http://127.0.0.1:20000"}) {
		t.Fatalf("AuthorizationServers = %v", meta.AuthorizationServers)
	}

	optReq, _ := http.NewRequest(http.MethodOptions, metaURL, nil)
	optResp, err := httpSrv.Client().Do(optReq)
	if err != nil {
		t.Fatalf("OPTIONS metadata error = %v", err)
	}
	_ = optResp.Body.Close()
	if optResp.StatusCode != http.StatusNoContent || optResp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("OPTIONS status=%d allow-origin=%q", optResp.StatusCode, optResp.Header.Get("Access-Control-Allow-Origin"))
	}

	// 3. RFC 6761 *.localhost Host header succeeds on loopback listener, while untrusted Host fails 403.
	rfc6761Req, _ := http.NewRequest(http.MethodPost, resourceURL, strings.NewReader(`{}`))
	rfc6761Req.Host = "admin.plateau.localhost:8080"
	rfc6761Resp, err := httpSrv.Client().Do(rfc6761Req)
	if err != nil {
		t.Fatalf("RFC 6761 host request error = %v", err)
	}
	_ = rfc6761Resp.Body.Close()
	if rfc6761Resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("RFC 6761 host status = %d, want 401 (passed host check to bearer check)", rfc6761Resp.StatusCode)
	}

	rebindReq, _ := http.NewRequest(http.MethodPost, resourceURL, strings.NewReader(`{}`))
	rebindReq.Host = "evil.attacker.example"
	rebindResp, err := httpSrv.Client().Do(rebindReq)
	if err != nil {
		t.Fatalf("DNS rebinding host request error = %v", err)
	}
	_ = rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("DNS rebinding status = %d, want 403", rebindResp.StatusCode)
	}
}

func TestServerWithAppAndJWTAuthnOptions(t *testing.T) {
	t.Parallel()

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{
			Keys: []jose.JSONWebKey{{Key: &privKey.PublicKey, KeyID: "kid-1", Algorithm: "RS256", Use: "sig"}},
		})
	})
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	const issuer = "http://127.0.0.1:20000"
	jwtCfg := &jwtconfpb.JwtAuthnConfig{
		Issuer:   issuer,
		Audience: httpSrv.URL + "/mcp",
		Jwks:     &jwtkeypb.JWKS{Uri: httpSrv.URL + "/keys"},
	}
	jwtAuthn, cleanup, err := authnjwt.NewDefault(jwtCfg)
	if err != nil {
		t.Fatalf("authnjwt.NewDefault: %v", err)
	}
	t.Cleanup(cleanup)

	// Audience drift between app.external_url and jwt_authn.audience fails fast.
	if _, driftErr := platmcp.NewServer(
		platmcp.WithApp(&bootstrapv1.App{Name: "demo.service", Version: "1.2.3", ExternalUrl: "http://127.0.0.1:19999"}),
		platmcp.WithJWTAuthn(jwtCfg, jwtAuthn),
	); driftErr == nil {
		t.Fatal("expected audience mismatch error")
	}

	srv, err := platmcp.NewServer(
		platmcp.WithApp(&bootstrapv1.App{Name: "demo.service", Version: "1.2.3", ExternalUrl: httpSrv.URL}),
		platmcp.WithJWTAuthn(jwtCfg, jwtAuthn),
	)
	if err != nil {
		t.Fatalf("NewServer(WithApp, WithJWTAuthn) error = %v", err)
	}
	platmcp.RegisterHTTPServer(mux, srv)

	now := time.Now()
	tok := jwtlib.NewWithClaims(jwtlib.SigningMethodRS256, jwtlib.MapClaims{
		"iss":        issuer,
		"aud":        []string{httpSrv.URL + "/mcp"},
		"sub":        "usr_jwt_99",
		"client_id":  "https://claude.example/mcp.json",
		"jti":        "jti-1",
		"iat":        now.Unix(),
		"exp":        now.Add(5 * time.Minute).Unix(),
		"token_use":  "access",
		"actor_type": "human",
	})
	tok.Header["kid"] = "kid-1"
	tok.Header["typ"] = "JWT"
	signed, err := tok.SignedString(privKey)
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}

	authedHTTP := &http.Client{
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.Header.Set("Authorization", "Bearer "+signed)
			return httpSrv.Client().Transport.RoundTrip(r2)
		}),
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   httpSrv.URL + "/mcp",
		HTTPClient: authedHTTP,
	}, nil)
	if err != nil {
		t.Fatalf("client.Connect() error = %v", err)
	}
	defer func() { _ = session.Close() }()

	whoamiRes, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "whoami"})
	if err != nil || whoamiRes.IsError {
		t.Fatalf("CallTool(whoami) = %+v, %v", whoamiRes, err)
	}
	var who struct {
		ActorID  string `json:"actorId"`
		ClientID string `json:"clientId"`
	}
	if err := json.Unmarshal([]byte(whoamiRes.Content[0].(*mcp.TextContent).Text), &who); err != nil {
		t.Fatalf("unmarshal whoami: %v", err)
	}
	if who.ActorID != "usr_jwt_99" || who.ClientID != "https://claude.example/mcp.json" {
		t.Fatalf("whoami = %+v", who)
	}
}

func TestServerToolsListFilteringAndProtoToolExecution(t *testing.T) {
	t.Parallel()

	const (
		opEcho   = "/test.v1.DemoService/Echo"
		opDelete = "/test.v1.DemoService/Delete"
	)

	var (
		capturedKind      transport.Kind
		capturedOperation string
		capturedReqID     string
		capturedClientIP  string
		capturedActor     security.Actor
		capturedClientID  string
	)

	kratosMW := func(next middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			if tr, ok := transport.FromServerContext(ctx); ok {
				capturedKind = tr.Kind()
				capturedOperation = tr.Operation()
				capturedReqID = tr.RequestHeader().Get("X-Request-Id")
				capturedClientIP = tr.RequestHeader().Get("X-Real-Ip")
			}
			capturedActor, _ = security.ActorFrom(ctx)
			capturedClientID, _ = security.ClientIDFrom(ctx)
			if capturedOperation == opDelete {
				return nil, securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("cannot delete resource")
			}
			return next(ctx, req)
		}
	}

	mux := http.NewServeMux()
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)

	type customIn struct {
		Tag string `json:"tag"`
	}
	type customOut struct {
		Summary string `json:"summary"`
	}

	srv, err := platmcp.NewServer(
		platmcp.WithImplementation(&mcp.Implementation{
			Name:    "plateau-demo",
			Version: "0.1.0",
		}),
		platmcp.WithObservability(&obsv1.Observability{}, nil, slog.New(slog.NewTextHandler(io.Discard, nil))),
		platmcp.WithoutRateLimit(),
		platmcp.WithResourceMetadata(&oauthex.ProtectedResourceMetadata{
			Resource:             httpSrv.URL + "/mcp",
			AuthorizationServers: []string{"http://127.0.0.1:20000"},
		}),
		platmcp.WithBearerVerifier(func(_ context.Context, token string, _ *http.Request) (platmcp.BearerAuth, error) {
			if token != "good-token" {
				return platmcp.BearerAuth{}, fmt.Errorf("%w: invalid", platmcp.ErrInvalidToken)
			}
			return platmcp.BearerAuth{
				Actor:      security.Actor{Type: security.ActorTypeHuman, ID: "usr_42"},
				ClientID:   "https://cursor.example/client.json",
				Expiration: time.Now().Add(10 * time.Minute),
			}, nil
		}),
		platmcp.WithMiddleware(kratosMW),
		platmcp.WithOperationFilter(func(_ context.Context, actor security.Actor, operations []string) (map[string]bool, error) {
			if actor.ID != "usr_42" {
				t.Errorf("filter actor = %+v", actor)
			}
			out := make(map[string]bool, len(operations))
			for _, op := range operations {
				out[op] = op == opEcho
			}
			return out, nil
		}),
		platmcp.WithServices(func(s *platmcp.Server) {
			platmcp.RegisterProtoMethod(s, platmcp.ProtoToolSpec{
				Name:        "demo_echo",
				Description: "Echoes a tool rule message",
				Operation:   opEcho,
				Safety:      mcppb.ToolSafety_TOOL_SAFETY_READ_ONLY,
				InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"description":{"type":"string"}}}`),
			}, func(_ context.Context, req *mcppb.ToolRule) (*mcppb.ToolRule, error) {
				return &mcppb.ToolRule{
					Name:        "echo:" + req.GetName(),
					Description: req.GetDescription(),
				}, nil
			})

			platmcp.RegisterProtoMethod(s, platmcp.ProtoToolSpec{
				Name:        "demo_delete",
				Description: "Deletes an item",
				Operation:   opDelete,
				Safety:      mcppb.ToolSafety_TOOL_SAFETY_DESTRUCTIVE,
				InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}}}`),
			}, func(_ context.Context, req *mcppb.ToolRule) (*mcppb.ToolRule, error) {
				return &mcppb.ToolRule{Name: "deleted:" + req.GetName()}, nil
			})

			platmcp.RegisterProtoMethod(s, platmcp.ProtoToolSpec{
				Name:        "demo_unavailable",
				Description: "Returns a 503 error wrapping a downstream timeout",
				Operation:   "/test.v1.DemoService/Unavailable",
				Safety:      mcppb.ToolSafety_TOOL_SAFETY_READ_ONLY,
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}, func(_ context.Context, _ *mcppb.ToolRule) (*mcppb.ToolRule, error) {
				return nil, kerrors.ServiceUnavailable("DEMO_DOWNSTREAM_UNAVAILABLE", "downstream timed out").WithCause(context.DeadlineExceeded)
			})

			platmcp.AddTool(s, &mcp.Tool{
				Name:        "custom_ping",
				Description: "Custom non-proto tool",
			}, func(ctx context.Context, _ *mcp.CallToolRequest, in customIn) (*mcp.CallToolResult, customOut, error) {
				actor, _ := security.ActorFrom(ctx)
				cid, _ := security.ClientIDFrom(ctx)
				return nil, customOut{Summary: fmt.Sprintf("%s|%s|%s", actor.ID, cid, in.Tag)}, nil
			})
		}),
	)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	platmcp.RegisterHTTPServer(mux, srv)

	authedHTTP := &http.Client{
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			r2.Header.Set("Authorization", "Bearer good-token")
			r2.Header.Set("X-Request-Id", "req-mcp-1")
			return httpSrv.Client().Transport.RoundTrip(r2)
		}),
	}

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   httpSrv.URL + "/mcp",
		HTTPClient: authedHTTP,
	}, nil)
	if err != nil {
		t.Fatalf("client.Connect() error = %v", err)
	}
	defer func() { _ = session.Close() }()

	// 1. ListTools hides demo_delete while keeping whoami, custom_ping, and demo_echo.
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	gotNames := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		gotNames = append(gotNames, tool.Name)
	}
	slices.Sort(gotNames)
	wantNames := []string{"custom_ping", "demo_echo", "whoami"}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("ListTools names = %v, want %v", gotNames, wantNames)
	}

	// 2. Built-in whoami returns Actor and ClientID.
	whoamiRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "whoami"})
	if err != nil {
		t.Fatalf("CallTool(whoami) error = %v", err)
	}
	if whoamiRes.IsError || len(whoamiRes.Content) == 0 {
		t.Fatalf("unexpected whoami result: %+v", whoamiRes)
	}
	var who struct {
		ActorType string `json:"actorType"`
		ActorID   string `json:"actorId"`
		ClientID  string `json:"clientId"`
	}
	if err := json.Unmarshal([]byte(whoamiRes.Content[0].(*mcp.TextContent).Text), &who); err != nil {
		t.Fatalf("unmarshal whoami: %v", err)
	}
	if who.ActorType != "human" || who.ActorID != "usr_42" || who.ClientID != "https://cursor.example/client.json" {
		t.Fatalf("whoami = %+v", who)
	}

	// 3. Authorized Proto tool call traverses Kratos middleware and encodes ProtoJSON.
	echoRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "demo_echo",
		Arguments: map[string]any{"name": "hello", "description": "world"},
	})
	if err != nil {
		t.Fatalf("CallTool(demo_echo) error = %v", err)
	}
	if echoRes.IsError {
		t.Fatalf("CallTool(demo_echo) returned tool error: %s", echoRes.Content[0].(*mcp.TextContent).Text)
	}
	var echoed mcppb.ToolRule
	if err := json.Unmarshal([]byte(echoRes.Content[0].(*mcp.TextContent).Text), &echoed); err != nil {
		t.Fatalf("unmarshal echo output: %v", err)
	}
	if echoed.GetName() != "echo:hello" || echoed.GetDescription() != "world" {
		t.Fatalf("echoed = %+v", &echoed)
	}
	if capturedKind != platmcp.Kind || capturedOperation != opEcho || capturedReqID != "req-mcp-1" || capturedClientIP == "" {
		t.Fatalf("transporter meta = kind:%q op:%q reqID:%q ip:%q", capturedKind, capturedOperation, capturedReqID, capturedClientIP)
	}
	if capturedActor.ID != "usr_42" || capturedClientID != "https://cursor.example/client.json" {
		t.Fatalf("captured identity = %+v, clientID=%q", capturedActor, capturedClientID)
	}

	// 4. Direct call to filtered-out tool fails closed at Kratos middleware as tool error (IsError=true).
	delRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "demo_delete",
		Arguments: map[string]any{"name": "x"},
	})
	if err != nil {
		t.Fatalf("CallTool(demo_delete) protocol error = %v", err)
	}
	if !delRes.IsError {
		t.Fatalf("expected IsError=true for denied tool call")
	}
	if text := delRes.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "PERMISSION_DENIED") {
		t.Fatalf("denied error text = %q, want PERMISSION_DENIED", text)
	}

	// 4b. Structured Kratos error wrapping context.DeadlineExceeded preserves its Kratos reason.
	unavailRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "demo_unavailable"})
	if err != nil {
		t.Fatalf("CallTool(demo_unavailable) protocol error = %v", err)
	}
	if !unavailRes.IsError {
		t.Fatalf("expected IsError=true for unavailable tool call")
	}
	if text := unavailRes.Content[0].(*mcp.TextContent).Text; text != "DEMO_DOWNSTREAM_UNAVAILABLE: service unavailable" {
		t.Fatalf("unavailable error text = %q, want %q", text, "DEMO_DOWNSTREAM_UNAVAILABLE: service unavailable")
	}

	// 5. Custom AddTool receives verified Actor and ClientID.
	pingRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "custom_ping",
		Arguments: map[string]any{"tag": "ok"},
	})
	if err != nil || pingRes.IsError {
		t.Fatalf("CallTool(custom_ping) = %+v, %v", pingRes, err)
	}
	if text := pingRes.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "usr_42|https://cursor.example/client.json|ok") {
		t.Fatalf("custom_ping text = %q", text)
	}
}
