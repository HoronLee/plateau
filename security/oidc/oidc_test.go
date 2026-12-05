package oidc

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	oidcv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-kratos/kratos/v3/transport"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	testClientSecret = "unit-test-oidc-client-secret-32b!"
	testCookieSecret = "unit-test-cookie-secret-at-least-32-bytes"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

type fakeClientTransport struct {
	header headerMap
}

type headerMap map[string][]string

func (h headerMap) Get(key string) string {
	vals := h[http.CanonicalHeaderKey(key)]
	if len(vals) == 0 {
		return ""
	}
	return vals[0]
}
func (h headerMap) Set(key, value string) { h[http.CanonicalHeaderKey(key)] = []string{value} }
func (h headerMap) Add(key, value string) {
	k := http.CanonicalHeaderKey(key)
	h[k] = append(h[k], value)
}
func (h headerMap) Keys() []string {
	out := make([]string, 0, len(h))
	for k := range h {
		out = append(out, k)
	}
	return out
}
func (h headerMap) Values(key string) []string { return h[http.CanonicalHeaderKey(key)] }

func (t *fakeClientTransport) Kind() transport.Kind            { return transport.KindGRPC }
func (t *fakeClientTransport) Endpoint() string                { return "127.0.0.1:20001" }
func (t *fakeClientTransport) Operation() string               { return "/plateau.identity.v1.UserService/ListUsers" }
func (t *fakeClientTransport) RequestHeader() transport.Header { return t.header }
func (t *fakeClientTransport) ReplyHeader() transport.Header   { return t.header }

type mockOP struct {
	server           *httptest.Server
	signer           jose.Signer
	jwk              jose.JSONWebKey
	discoveryHits    atomic.Int32
	userinfoHits     atomic.Int32
	lastChallenge    string
	lastChallengeAlg string
	lastNonce        string
	overrideNonce    string
	userinfoSub      string
	idTokenExtra     map[string]any
}

func newMockOP(t *testing.T) *mockOP {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwk := jose.JSONWebKey{Key: &priv.PublicKey, KeyID: "kid-1", Algorithm: string(jose.RS256), Use: "sig"}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: priv}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "kid-1"))
	if err != nil {
		t.Fatal(err)
	}

	op := &mockOP{signer: signer, jwk: jwk, userinfoSub: "user-123"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		op.discoveryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                op.server.URL,
			"authorization_endpoint":                op.server.URL + "/authorize",
			"token_endpoint":                        op.server.URL + "/oauth/token",
			"userinfo_endpoint":                     op.server.URL + "/userinfo",
			"jwks_uri":                              op.server.URL + "/jwks.json",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
		})
	})
	mux.HandleFunc("/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{op.jwk}})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		pass, _ = url.QueryUnescape(pass)
		if !ok || user != "admin" || pass != testClientSecret {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		verifier := r.FormValue("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if gotChallenge != op.lastChallenge || r.FormValue("code") != "good-code" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}

		accessToken := "access-token-abc"
		atHash, err := oidc.ClaimHash(accessToken, jose.RS256)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		nonce := op.lastNonce
		if op.overrideNonce != "" {
			nonce = op.overrideNonce
		}
		now := time.Now().UTC().Truncate(time.Second)
		claims := map[string]any{
			"iss":       op.server.URL,
			"sub":       "user-123",
			"aud":       "admin",
			"exp":       now.Add(5 * time.Minute).Unix(),
			"iat":       now.Unix(),
			"auth_time": now.Add(-time.Minute).Unix(),
			"nonce":     nonce,
			"at_hash":   atHash,
		}
		for k, v := range op.idTokenExtra {
			claims[k] = v
		}
		payload, _ := json.Marshal(claims)
		jws, err := op.signer.Sign(payload)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		idToken, _ := jws.CompactSerialize()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": accessToken,
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     idToken,
		})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-token-abc" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		op.userinfoHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":                op.userinfoSub,
			"email":              "admin@plateau.local",
			"email_verified":     true,
			"name":               "Platform Admin",
			"given_name":         "Platform",
			"family_name":        "Admin",
			"nickname":           "Plat",
			"preferred_username": "padmin",
			"picture":            "https://cdn.plateau.local/avatar.png",
			"locale":             "zh-CN",
		})
	})

	op.server = httptest.NewServer(mux)
	t.Cleanup(op.server.Close)
	return op
}

func TestRelyingPartyValidationAndEagerDiscovery(t *testing.T) {
	if _, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new("https://id.example.com"),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "https://admin.example.com/v1/admin/auth/callback",
		CookieSecret: "too-short",
	}); err == nil {
		t.Fatal("expected short cookie_secret to be rejected")
	}
	if _, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new("https://id.example.com"),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "https://admin.example.com/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
		HandshakeTtl: durationpb.New(500 * time.Millisecond),
	}); err == nil {
		t.Fatal("expected sub-second handshake_ttl to be rejected")
	}

	var networkCalls atomic.Int32
	failingClient := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		networkCalls.Add(1)
		return nil, errors.New("upstream unavailable")
	})}
	if _, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new("https://id.example.com"),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "https://admin.example.com/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
	}, WithHTTPClient(failingClient)); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("NewRelyingParty(unreachable OP) err = %v, want ErrProviderUnavailable", err)
	}
	if networkCalls.Load() != 1 {
		t.Fatalf("NewRelyingParty() made %d network calls during construction, want 1", networkCalls.Load())
	}

	const httpsIssuer = "https://id.example.com"
	okClient := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(
				`{"issuer":"` + httpsIssuer + `","authorization_endpoint":"` + httpsIssuer + `/authorize","token_endpoint":"` + httpsIssuer + `/oauth/token","jwks_uri":"` + httpsIssuer + `/keys"}`,
			)),
		}, nil
	})}
	relyingParty, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new(httpsIssuer),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "https://admin.example.com/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
	}, WithHTTPClient(okClient))
	if err != nil {
		t.Fatalf("NewRelyingParty() error = %v", err)
	}
	if relyingParty.cookieName != "__Host-admin_oidc_handshake" {
		t.Fatalf("https cookieName = %q, want __Host-admin_oidc_handshake", relyingParty.cookieName)
	}
}

func TestRelyingPartyHandshakePKCENonceAndOpenRedirect(t *testing.T) {
	op := newMockOP(t)
	rpClient, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new(op.server.URL),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "http://localhost:20022/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
		HandshakeTtl: durationpb.New(45 * time.Minute),
	})
	if err != nil {
		t.Fatalf("NewRelyingParty() error = %v", err)
	}

	// Open-redirect attempts must all fall back to defaultReturnTo ("/dashboard").
	for _, unsafeReturnTo := range []string{
		"https://evil.example.com/steal",
		"//evil.example.com/steal",
		`/\evil.example.com`,
		"/valid\r\nSet-Cookie: hacked=1",
		"javascript:alert(1)",
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/login?return_to="+url.QueryEscape(unsafeReturnTo), nil)
		rec := httptest.NewRecorder()
		if err := rpClient.BeginLogin(rec, req, "/dashboard"); err != nil {
			t.Fatalf("BeginLogin(%q) error = %v", unsafeReturnTo, err)
		}
		if rec.Code != http.StatusFound {
			t.Fatalf("BeginLogin status = %d", rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("BeginLogin Cache-Control = %q, want no-store", got)
		}
		cookie := rec.Result().Cookies()[0]
		if cookie.MaxAge != 2700 {
			t.Fatalf("BeginLogin handshake cookie MaxAge = %d, want 2700", cookie.MaxAge)
		}
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		op.lastChallenge = loc.Query().Get("code_challenge")
		op.lastChallengeAlg = loc.Query().Get("code_challenge_method")
		op.lastNonce = loc.Query().Get("nonce")
		if op.lastChallenge == "" || op.lastChallengeAlg != "S256" || op.lastNonce == "" {
			t.Fatalf("missing PKCE S256 or nonce in authorize URL: %s", loc.RawQuery)
		}

		cbReq := httptest.NewRequest(
			http.MethodGet,
			"/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(loc.Query().Get("state"))+"&iss="+url.QueryEscape(op.server.URL),
			nil,
		)
		cbReq.AddCookie(cookie)
		cbRec := httptest.NewRecorder()
		user, returnTo, err := rpClient.CompleteLogin(cbRec, cbReq)
		if got := cbRec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("CompleteLogin Cache-Control = %q, want no-store", got)
		}
		if err != nil {
			t.Fatalf("CompleteLogin() error = %v", err)
		}
		if returnTo != "/dashboard" {
			t.Fatalf("unsafe return_to %q resolved to %q, want /dashboard", unsafeReturnTo, returnTo)
		}
		if user.GetUserId() != "user-123" || user.GetEmail() != "admin@plateau.local" || !user.GetEmailVerified() || user.GetProfile().GetName() != "Platform Admin" {
			t.Fatalf("unexpected user: %+v", user)
		}
		// Handshake cookie must be deleted immediately on callback.
		cleared := cbRec.Result().Cookies()
		if len(cleared) != 1 || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
			t.Fatalf("handshake cookie was not cleared: %+v", cleared)
		}
	}

	// Safe internal relative path with query is preserved, and discovery was cached (only 1 hit across logins).
	loginReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/login?return_to="+url.QueryEscape("/users?page=2"), nil)
	loginRec := httptest.NewRecorder()
	if err := rpClient.BeginLogin(loginRec, loginReq, "/"); err != nil {
		t.Fatal(err)
	}
	if op.discoveryHits.Load() != 1 {
		t.Fatalf("discoveryHits = %d, want 1", op.discoveryHits.Load())
	}
	cookie := loginRec.Result().Cookies()[0]
	loc, _ := url.Parse(loginRec.Header().Get("Location"))
	op.lastChallenge = loc.Query().Get("code_challenge")
	op.lastNonce = loc.Query().Get("nonce")
	state := loc.Query().Get("state")

	// Tampered cookie is rejected.
	issParam := "&iss=" + url.QueryEscape(op.server.URL)

	// Tampered cookie is rejected.
	tamperedReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(state)+issParam, nil)
	tamperedReq.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value + "tamper"})
	if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), tamperedReq); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("tampered cookie err = %v, want ErrHandshakeInvalid", err)
	}

	// Wrong state is rejected.
	badStateReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state=wrong-state"+issParam, nil)
	badStateReq.AddCookie(cookie)
	if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), badStateReq); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("mismatched state err = %v, want ErrHandshakeInvalid", err)
	}

	// Missing, duplicate, and mismatched iss parameters are rejected (RFC 9207).
	for _, tc := range []struct {
		name   string
		suffix string
	}{
		{name: "missing iss", suffix: ""},
		{name: "duplicate iss", suffix: issParam + issParam},
		{name: "mismatched iss", suffix: "&iss=" + url.QueryEscape("https://evil.example.com")},
	} {
		badIssReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(state)+tc.suffix, nil)
		badIssReq.AddCookie(cookie)
		if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), badIssReq); !errors.Is(err, ErrHandshakeInvalid) {
			t.Fatalf("%s err = %v, want ErrHandshakeInvalid", tc.name, err)
		}
	}

	// Forged error=access_denied without cookie, with wrong state, or with wrong iss must return ErrHandshakeInvalid, NOT ErrAccessDenied.
	forgedNoCookie := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?error=access_denied&state="+url.QueryEscape(state)+issParam, nil)
	if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), forgedNoCookie); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("forged access_denied without cookie err = %v, want ErrHandshakeInvalid", err)
	}
	forgedBadState := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?error=access_denied&state=wrong"+issParam, nil)
	forgedBadState.AddCookie(cookie)
	if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), forgedBadState); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("forged access_denied bad state err = %v, want ErrHandshakeInvalid", err)
	}
	forgedBadIss := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?error=access_denied&state="+url.QueryEscape(state)+"&iss=https://evil.example.com", nil)
	forgedBadIss.AddCookie(cookie)
	if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), forgedBadIss); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("forged access_denied bad iss err = %v, want ErrHandshakeInvalid", err)
	}

	// Verified error=access_denied returns ErrAccessDenied and clears handshake cookie.
	cancelRec := httptest.NewRecorder()
	cancelReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?error=access_denied&state="+url.QueryEscape(state)+issParam, nil)
	cancelReq.AddCookie(cookie)
	if _, _, err := rpClient.CompleteLogin(cancelRec, cancelReq); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("verified access_denied err = %v, want ErrAccessDenied", err)
	}
	if cleared := cancelRec.Result().Cookies(); len(cleared) != 1 || cleared[0].MaxAge >= 0 {
		t.Fatalf("access_denied did not clear handshake cookie: %+v", cleared)
	}

	// Wrong nonce in ID token is rejected.
	op.overrideNonce = "wrong-nonce"
	badNonceReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(state)+issParam, nil)
	badNonceReq.AddCookie(cookie)
	if _, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), badNonceReq); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("mismatched nonce err = %v, want ErrHandshakeInvalid", err)
	}
	op.overrideNonce = ""

	// Valid completion preserves safe relative return_to.
	okReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(state)+issParam, nil)
	okReq.AddCookie(cookie)
	_, returnTo, err := rpClient.CompleteLogin(httptest.NewRecorder(), okReq)
	if err != nil || returnTo != "/users?page=2" {
		t.Fatalf("CompleteLogin() returnTo=%q err=%v", returnTo, err)
	}
}

func TestCompleteLoginUserAndProfileExtraction(t *testing.T) {
	op := newMockOP(t)

	// Case 0: openid-only scope with minimal ID token leaves Email and Profile nil without calling /userinfo.
	minimalRP, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new(op.server.URL),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "http://localhost:20022/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
		Scopes:       []string{oidc.ScopeOpenID},
	})
	if err != nil {
		t.Fatalf("NewRelyingParty(minimal) error = %v", err)
	}
	minLoginRec := httptest.NewRecorder()
	if err := minimalRP.BeginLogin(minLoginRec, httptest.NewRequest(http.MethodGet, "/v1/admin/auth/login", nil), "/"); err != nil {
		t.Fatal(err)
	}
	minCookie := minLoginRec.Result().Cookies()[0]
	minLoc, _ := url.Parse(minLoginRec.Header().Get("Location"))
	op.lastChallenge = minLoc.Query().Get("code_challenge")
	op.lastNonce = minLoc.Query().Get("nonce")

	minCbReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(minLoc.Query().Get("state"))+"&iss="+url.QueryEscape(op.server.URL), nil)
	minCbReq.AddCookie(minCookie)
	minimalUser, _, err := minimalRP.CompleteLogin(httptest.NewRecorder(), minCbReq)
	if err != nil {
		t.Fatalf("CompleteLogin(minimal) error = %v", err)
	}
	if op.userinfoHits.Load() != 0 {
		t.Fatalf("minimal openid login hit /userinfo %d times, want 0", op.userinfoHits.Load())
	}
	if minimalUser.GetName() != "users/user-123" || minimalUser.GetUserId() != "user-123" || minimalUser.Email != nil || minimalUser.GetProfile() != nil {
		t.Fatalf("unexpected minimal User: %+v", minimalUser)
	}

	// Case 1: /userinfo fallback populates all 7 UserProfile fields when absent from ID token.
	rpClient, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new(op.server.URL),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "http://localhost:20022/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
	})
	if err != nil {
		t.Fatalf("NewRelyingParty() error = %v", err)
	}

	loginRec := httptest.NewRecorder()
	if err := rpClient.BeginLogin(loginRec, httptest.NewRequest(http.MethodGet, "/v1/admin/auth/login", nil), "/"); err != nil {
		t.Fatal(err)
	}
	cookie := loginRec.Result().Cookies()[0]
	loc, _ := url.Parse(loginRec.Header().Get("Location"))
	op.lastChallenge = loc.Query().Get("code_challenge")
	op.lastNonce = loc.Query().Get("nonce")

	cbReq := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(loc.Query().Get("state"))+"&iss="+url.QueryEscape(op.server.URL), nil)
	cbReq.AddCookie(cookie)
	userFromUserinfo, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), cbReq)
	if err != nil {
		t.Fatalf("CompleteLogin(userinfo fallback) error = %v", err)
	}
	if op.userinfoHits.Load() != 1 {
		t.Fatalf("userinfoHits = %d, want 1", op.userinfoHits.Load())
	}
	wantUser := &identityv1.User{
		Name:          "users/user-123",
		UserId:        "user-123",
		Email:         new("admin@plateau.local"),
		EmailVerified: true,
		Profile: &identityv1.UserProfile{
			Name:              new("Platform Admin"),
			GivenName:         new("Platform"),
			FamilyName:        new("Admin"),
			Nickname:          new("Plat"),
			PreferredUsername: new("padmin"),
			Picture:           new("https://cdn.plateau.local/avatar.png"),
			Locale:            new("zh-CN"),
		},
	}
	if !proto.Equal(userFromUserinfo, wantUser) {
		t.Fatalf("User from userinfo = %+v, want %+v", userFromUserinfo, wantUser)
	}

	// Case 2: All 7 UserProfile fields + email present directly in ID token -> zero /userinfo call needed.
	op.idTokenExtra = map[string]any{
		"email":              "direct@plateau.local",
		"email_verified":     true,
		"name":               "Direct User",
		"given_name":         "Direct",
		"family_name":        "User",
		"nickname":           "Dir",
		"preferred_username": "duser",
		"picture":            "https://cdn.plateau.local/direct.png",
		"locale":             "en-US",
	}
	loginRec2 := httptest.NewRecorder()
	if err := rpClient.BeginLogin(loginRec2, httptest.NewRequest(http.MethodGet, "/v1/admin/auth/login", nil), "/"); err != nil {
		t.Fatal(err)
	}
	cookie2 := loginRec2.Result().Cookies()[0]
	loc2, _ := url.Parse(loginRec2.Header().Get("Location"))
	op.lastChallenge = loc2.Query().Get("code_challenge")
	op.lastNonce = loc2.Query().Get("nonce")

	cbReq2 := httptest.NewRequest(http.MethodGet, "/v1/admin/auth/callback?code=good-code&state="+url.QueryEscape(loc2.Query().Get("state"))+"&iss="+url.QueryEscape(op.server.URL), nil)
	cbReq2.AddCookie(cookie2)
	userFromIDToken, _, err := rpClient.CompleteLogin(httptest.NewRecorder(), cbReq2)
	if err != nil {
		t.Fatalf("CompleteLogin(id_token claims) error = %v", err)
	}
	if op.userinfoHits.Load() != 1 {
		t.Fatalf("expected no extra /userinfo hit when ID token already carries email+profile, got %d", op.userinfoHits.Load())
	}
	wantDirect := &identityv1.User{
		Name:          "users/user-123",
		UserId:        "user-123",
		Email:         new("direct@plateau.local"),
		EmailVerified: true,
		Profile: &identityv1.UserProfile{
			Name:              new("Direct User"),
			GivenName:         new("Direct"),
			FamilyName:        new("User"),
			Nickname:          new("Dir"),
			PreferredUsername: new("duser"),
			Picture:           new("https://cdn.plateau.local/direct.png"),
			Locale:            new("en-US"),
		},
	}
	if !proto.Equal(userFromIDToken, wantDirect) {
		t.Fatalf("User from ID token = %+v, want %+v", userFromIDToken, wantDirect)
	}
}

func TestServiceTokenMiddlewareSingleflightCancelAndSecretRedaction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var exchanges atomic.Int32
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			user, pass, ok := r.BasicAuth()
			pass, _ = url.QueryUnescape(pass)
			if !ok || user != "admin" || pass != testClientSecret {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_client","secret_echo":"` + testClientSecret + `"}`)),
				}, nil
			}
			n := exchanges.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(fmt.Sprintf(`{"access_token":"svc-tok-%d","token_type":"Bearer","expires_in":12}`, n))),
			}, nil
		})}

		mw, cleanup, err := NewServiceTokenMiddleware(&oidcv1.OIDCClient{
			Issuer:       new("https://id.example.com"),
			ClientId:     new("admin"),
			ClientSecret: new(testClientSecret),
			HttpTimeout:  durationpb.New(5 * time.Second),
		}, WithHTTPClient(client))
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()

		call := func(ctx context.Context) (string, error) {
			tr := &fakeClientTransport{header: make(headerMap)}
			ctx = transport.NewClientContext(ctx, tr)
			_, err := mw(func(_ context.Context, _ any) (any, error) {
				return nil, nil
			})(ctx, nil)
			return tr.header.Get("Authorization"), err
		}

		for range 16 {
			hdr, err := call(t.Context())
			if err != nil || hdr != "Bearer svc-tok-1" {
				t.Fatalf("cached call hdr=%q err=%v", hdr, err)
			}
		}
		if exchanges.Load() != 1 {
			t.Fatalf("exchanges = %d, want 1", exchanges.Load())
		}

		// Advance past x/oauth2's 10s expiry delta so concurrent callers renew once.
		time.Sleep(3 * time.Second)
		var wg sync.WaitGroup
		for range 24 {
			wg.Go(func() {
				hdr, err := call(t.Context())
				if err != nil || hdr != "Bearer svc-tok-2" {
					t.Errorf("renewed hdr=%q err=%v", hdr, err)
				}
			})
		}
		wg.Wait()
		if exchanges.Load() != 2 {
			t.Fatalf("concurrent renewal exchanges = %d, want 2", exchanges.Load())
		}
	})

	// Request cancellation must abort immediately even while upstream token endpoint hangs.
	release := make(chan struct{})
	defer close(release)
	hangingClient := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		<-release
		return nil, errors.New("aborted")
	})}
	mwHang, cleanupHang, err := NewServiceTokenMiddleware(&oidcv1.OIDCClient{
		Issuer:       new("https://id.example.com"),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		HttpTimeout:  durationpb.New(5 * time.Second),
	}, WithHTTPClient(hangingClient))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupHang()

	reqCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	tr := &fakeClientTransport{header: make(headerMap)}
	_, err = mwHang(func(context.Context, any) (any, error) { return nil, nil })(transport.NewClientContext(reqCtx, tr), nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("hanging token endpoint err = %v, want context.DeadlineExceeded", err)
	}

	// Bad credentials return ErrTokenSourceUnavailable without leaking secret or raw response body.
	badClient := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"invalid_client","echo":"` + testClientSecret + `"}`)),
		}, nil
	})}
	mwBad, cleanupBad, err := NewServiceTokenMiddleware(&oidcv1.OIDCClient{
		Issuer:       new("https://id.example.com"),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
	}, WithHTTPClient(badClient))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupBad()

	_, err = mwBad(func(context.Context, any) (any, error) { return nil, nil })(transport.NewClientContext(t.Context(), &fakeClientTransport{header: make(headerMap)}), nil)
	if !errors.Is(err, ErrTokenSourceUnavailable) {
		t.Fatalf("bad client secret err = %v, want ErrTokenSourceUnavailable", err)
	}
	if strings.Contains(err.Error(), testClientSecret) || strings.Contains(err.Error(), "invalid_client") {
		t.Fatalf("token error leaked sensitive material: %v", err)
	}
}

func TestNewRelyingPartyDiscoversSubdomainLocalhostWithoutCustomClient(t *testing.T) {
	var issuer string
	var gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/authorize",
			"token_endpoint":                        issuer + "/oauth/token",
			"userinfo_endpoint":                     issuer + "/userinfo",
			"jwks_uri":                              issuer + "/keys",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
		})
	}))
	defer srv.Close()

	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	issuer = "http://id.plateau.localhost:" + port

	rpClient, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new(issuer),
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "http://admin.plateau.localhost:" + port + "/v1/admin/auth/callback",
		CookieSecret: testCookieSecret,
		HttpTimeout:  durationpb.New(2 * time.Second),
	})
	if err != nil {
		t.Fatalf("NewRelyingParty(%s): %v", issuer, err)
	}
	if rpClient == nil {
		t.Fatal("expected non-nil RelyingParty")
	}
	if gotHost != "id.plateau.localhost:"+port {
		t.Fatalf("discovery Host header = %q, want %q", gotHost, "id.plateau.localhost:"+port)
	}
}

func TestInternalURLRoutesBackchannelWhilePreservingPublicIssuer(t *testing.T) {
	const publicIssuer = "https://id.plateau.localhost"

	var tokenHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                                publicIssuer,
				"authorization_endpoint":                publicIssuer + "/authorize",
				"token_endpoint":                        publicIssuer + "/oauth/token",
				"userinfo_endpoint":                     publicIssuer + "/userinfo",
				"jwks_uri":                              publicIssuer + "/keys",
				"response_types_supported":              []string{"code"},
				"subject_types_supported":               []string{"public"},
				"id_token_signing_alg_values_supported": []string{"RS256"},
				"code_challenge_methods_supported":      []string{"S256"},
				"token_endpoint_auth_methods_supported": []string{"client_secret_basic"},
			})
		case "/oauth/token":
			tokenHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "internal-m2m-token",
				"token_type":   "Bearer",
				"expires_in":   300,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rpClient, err := NewRelyingParty(t.Context(), &oidcv1.OIDCClient{
		Issuer:       new(publicIssuer),
		InternalUrl:  srv.URL,
		ClientId:     new("blog"),
		ClientSecret: new(testClientSecret),
		RedirectUri:  "https://blog.plateau.localhost/v1/blog/auth/callback",
		CookieSecret: testCookieSecret,
		HttpTimeout:  durationpb.New(2 * time.Second),
	})
	if err != nil {
		t.Fatalf("NewRelyingParty with internal_url: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://blog.plateau.localhost/v1/blog/auth/login", nil)
	if err := rpClient.BeginLogin(rec, req, "/studio"); err != nil {
		t.Fatalf("BeginLogin: %v", err)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, publicIssuer+"/authorize?") {
		t.Fatalf("browser redirect Location = %q, want prefix %q", loc, publicIssuer+"/authorize?")
	}

	mw, cleanup, err := NewServiceTokenMiddleware(&oidcv1.OIDCClient{
		Issuer:       new(publicIssuer),
		InternalUrl:  srv.URL,
		ClientId:     new("admin"),
		ClientSecret: new(testClientSecret),
		HttpTimeout:  durationpb.New(2 * time.Second),
	})
	if err != nil {
		t.Fatalf("NewServiceTokenMiddleware with internal_url: %v", err)
	}
	defer cleanup()

	tr := &fakeClientTransport{header: make(headerMap)}
	ctx := transport.NewClientContext(t.Context(), tr)
	_, err = mw(func(ctx context.Context, req any) (any, error) { return "ok", nil })(ctx, nil)
	if err != nil {
		t.Fatalf("service token middleware call: %v", err)
	}
	if got := tr.header.Get("Authorization"); got != "Bearer internal-m2m-token" || tokenHits.Load() != 1 {
		t.Fatalf("Authorization = %q, tokenHits = %d", got, tokenHits.Load())
	}
}
