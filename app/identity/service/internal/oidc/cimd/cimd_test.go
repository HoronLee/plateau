package cimd_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/oidc/cimd"
)

func TestIsMetadataURL(t *testing.T) {
	valid := []struct {
		raw      string
		loopback bool
	}{
		{"https://cursor.com/mcp/client-metadata.json", false},
		{"https://vscode.dev/oauth/client.json", false},
		{"http://127.0.0.1:19000/oauth/client.json", true},
		{"http://app.localhost:3000/client.json", true},
	}
	for _, tc := range valid {
		if !cimd.IsMetadataURL(tc.raw, tc.loopback) {
			t.Errorf("IsMetadataURL(%q, %v) = false, want true", tc.raw, tc.loopback)
		}
	}

	invalid := []struct {
		raw      string
		loopback bool
	}{
		{"admin", true},
		{"https://cursor.com", false},
		{"https://cursor.com/", false},
		{"https://cursor.com/./client.json", false},
		{"https://cursor.com/a/../client.json", false},
		{"https://cursor.com/client.json?env=prod", false},
		{"https://cursor.com/client.json#frag", false},
		{"https://user:pass@cursor.com/client.json", false},
		{"http://127.0.0.1:19000/client.json", false},
		{"http://example.com/client.json", true},
	}
	for _, tc := range invalid {
		if cimd.IsMetadataURL(tc.raw, tc.loopback) {
			t.Errorf("IsMetadataURL(%q, %v) = true, want false", tc.raw, tc.loopback)
		}
	}
}

func TestResolverResolveAndCache(t *testing.T) {
	var hits atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count := hits.Add(1)
		switch r.URL.Path {
		case "/cached.json":
			w.Header().Set("Cache-Control", "public, max-age=300")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":     srvURL + "/cached.json",
				"client_name":   "Cursor MCP",
				"redirect_uris": []string{"http://127.0.0.1/callback", "cursor://anysphere.cursor-mcp/oauth/callback"},
				"logo_uri":      "https://cursor.com/logo.png",
			})
		case "/nostore.json":
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":     srvURL + "/nostore.json",
				"redirect_uris": []string{"http://localhost/cb"},
			})
		case "/flaky.json":
			if count == 1 {
				http.Error(w, "upstream outage", http.StatusBadGateway)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":     srvURL + "/flaky.json",
				"redirect_uris": []string{"http://localhost/cb"},
			})
		case "/oversized.json":
			_, _ = w.Write([]byte(`{"client_id":"` + srvURL + `/oversized.json","client_name":"` + strings.Repeat("x", int(cimd.MaxDocumentBytes)) + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	resolver, err := cimd.NewResolver(cimd.WithAllowLoopbackHTTP(true))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}

	ctx := context.Background()
	doc1, err := resolver.Resolve(ctx, srvURL+"/cached.json")
	if err != nil {
		t.Fatalf("Resolve first: %v", err)
	}
	if doc1.DisplayName() != "Cursor MCP" || doc1.TokenEndpointAuthMethod != "none" {
		t.Fatalf("unexpected metadata: %+v", doc1)
	}
	doc2, err := resolver.Resolve(ctx, srvURL+"/cached.json")
	if err != nil {
		t.Fatalf("Resolve cached: %v", err)
	}
	if doc2.ClientID != doc1.ClientID || hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit for cached doc, got %d", hits.Load())
	}

	hits.Store(0)
	if _, err := resolver.Resolve(ctx, srvURL+"/nostore.json"); err != nil {
		t.Fatalf("Resolve nostore 1: %v", err)
	}
	if _, err := resolver.Resolve(ctx, srvURL+"/nostore.json"); err != nil {
		t.Fatalf("Resolve nostore 2: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected no-store doc not cached (2 hits), got %d", hits.Load())
	}

	hits.Store(0)
	if _, err := resolver.Resolve(ctx, srvURL+"/flaky.json"); err == nil {
		t.Fatal("expected error on initial 502")
	}
	if _, err := resolver.Resolve(ctx, srvURL+"/flaky.json"); err != nil {
		t.Fatalf("expected recovery when error is not cached: %v", err)
	}

	if _, err := resolver.Resolve(ctx, srvURL+"/oversized.json"); err == nil {
		t.Fatal("expected error on oversized document")
	}

	disabled, err := cimd.NewResolver(cimd.WithEnabled(false), cimd.WithAllowLoopbackHTTP(true))
	if err != nil {
		t.Fatalf("NewResolver disabled: %v", err)
	}
	if _, err := disabled.Resolve(ctx, srvURL+"/cached.json"); !errors.Is(err, cimd.ErrDisabled) {
		t.Fatalf("disabled Resolve err = %v, want ErrDisabled", err)
	}
}

func TestResolverRejectsInvalidDocuments(t *testing.T) {
	var srvURL string
	var currentPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(currentPayload)
	}))
	defer srv.Close()
	srvURL = srv.URL

	resolver, err := cimd.NewResolver(cimd.WithAllowLoopbackHTTP(true))
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	clientID := srvURL + "/client.json"

	cases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "mismatched client_id",
			payload: map[string]any{
				"client_id":     clientID + "/",
				"redirect_uris": []string{"http://127.0.0.1/cb"},
			},
		},
		{
			name: "confidential auth method",
			payload: map[string]any{
				"client_id":                  clientID,
				"token_endpoint_auth_method": "client_secret_basic",
				"redirect_uris":              []string{"http://127.0.0.1/cb"},
			},
		},
		{
			name: "symmetric client_secret present",
			payload: map[string]any{
				"client_id":     clientID,
				"client_secret": "secret",
				"redirect_uris": []string{"http://127.0.0.1/cb"},
			},
		},
		{
			name: "client_credentials grant",
			payload: map[string]any{
				"client_id":     clientID,
				"grant_types":   []string{"authorization_code", "client_credentials"},
				"redirect_uris": []string{"http://127.0.0.1/cb"},
			},
		},
		{
			name: "non-loopback http redirect_uri",
			payload: map[string]any{
				"client_id":     clientID,
				"redirect_uris": []string{"http://evil.example.com/cb"},
			},
		},
		{
			name: "xss logo_uri",
			payload: map[string]any{
				"client_id":     clientID,
				"redirect_uris": []string{"http://127.0.0.1/cb"},
				"logo_uri":      "javascript:alert(1)",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			currentPayload = tc.payload
			if _, err := resolver.Resolve(context.Background(), clientID); !errors.Is(err, cimd.ErrInvalidMetadata) {
				t.Fatalf("Resolve() err = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}
