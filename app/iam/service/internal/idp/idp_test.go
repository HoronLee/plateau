package idp

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	accountpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/account/v1"
	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/conf/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	oidcconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/oidc/conf/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	iamauthn "github.com/Servora-Kit/plateau/app/iam/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/audit"
	httpsession "github.com/Servora-Kit/plateau/security/session"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type mockOIDCProvider struct {
	key           *rsa.PrivateKey
	server        *httptest.Server
	discoveryHits atomic.Int32

	mu            sync.Mutex
	codes         map[string]mockOIDCCode
	overrideNonce string
	omitClaims    bool
	userinfoEmail string
	userinfoName  string
}

type mockOIDCCode struct {
	issuer        string
	clientID      string
	nonce         string
	codeChallenge string
	subject       string
	email         string
	emailVerified bool
	name          string
}

func newMockOIDCProvider(t *testing.T) *mockOIDCProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockOIDCProvider{
		key:   key,
		codes: make(map[string]mockOIDCCode),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		m.discoveryHits.Add(1)
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Mock-Proto") == "https" {
			scheme = "https"
		}
		issuer := scheme + "://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                issuer,
			"authorization_endpoint":                issuer + "/authorize",
			"token_endpoint":                        issuer + "/token",
			"userinfo_endpoint":                     issuer + "/userinfo",
			"jwks_uri":                              issuer + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"code_challenge_methods_supported":      []string{"S256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(m.key.N.Bytes())
		eBytes := big.NewInt(int64(m.key.E)).Bytes()
		e := base64.RawURLEncoding.EncodeToString(eBytes)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"alg": "RS256",
				"use": "sig",
				"kid": "mock-kid-1",
				"n":   n,
				"e":   e,
			}},
		})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		cid, csec, ok := r.BasicAuth()
		if !ok || cid == "" || csec == "" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		code := r.FormValue("code")
		verifier := r.FormValue("code_verifier")

		m.mu.Lock()
		entry, exists := m.codes[code]
		delete(m.codes, code)
		overrideNonce := m.overrideNonce
		omitClaims := m.omitClaims
		m.mu.Unlock()

		if !exists || entry.clientID != cid {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		if oidc.NewSHACodeChallenge(verifier) != entry.codeChallenge {
			http.Error(w, `{"error":"invalid_grant","error_description":"pkce mismatch"}`, http.StatusBadRequest)
			return
		}

		nonce := entry.nonce
		if overrideNonce != "" {
			nonce = overrideNonce
		}
		now := time.Now().UTC()
		claims := jwtlib.MapClaims{
			"iss":   entry.issuer,
			"sub":   entry.subject,
			"aud":   entry.clientID,
			"exp":   now.Add(5 * time.Minute).Unix(),
			"iat":   now.Unix(),
			"nonce": nonce,
		}
		if !omitClaims {
			claims["email"] = entry.email
			claims["email_verified"] = entry.emailVerified
			claims["name"] = entry.name
		}
		tok := jwtlib.NewWithClaims(jwtlib.SigningMethodRS256, claims)
		tok.Header["kid"] = "mock-kid-1"
		signed, err := tok.SignedString(m.key)
		if err != nil {
			http.Error(w, "sign error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "mock-access-" + entry.subject,
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     signed,
		})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		authz := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer mock-access-")
		if authz == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		m.mu.Lock()
		email := m.userinfoEmail
		name := m.userinfoName
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":            authz,
			"email":          email,
			"email_verified": true,
			"name":           name,
		})
	})
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockOIDCProvider) issueCode(code string, entry mockOIDCCode) {
	m.mu.Lock()
	m.codes[code] = entry
	m.mu.Unlock()
}

type mockGitHubServer struct {
	server *httptest.Server

	mu            sync.Mutex
	expectedChall string
	emails        []map[string]any
}

func newMockGitHubServer(t *testing.T) *mockGitHubServer {
	t.Helper()
	g := &mockGitHubServer{
		emails: []map[string]any{
			{"email": "secondary@github.example", "primary": false, "verified": true},
			{"email": "octocat@github.example", "primary": true, "verified": true},
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		verifier := r.FormValue("code_verifier")
		g.mu.Lock()
		wantChall := g.expectedChall
		g.mu.Unlock()
		if wantChall != "" && oidc.NewSHACodeChallenge(verifier) != wantChall {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gho_mock_token_123","token_type":"bearer","scope":"read:user,user:email"}`))
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gho_mock_token_123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         int64(424242),
			"login":      "octocat",
			"name":       "The Octocat",
			"avatar_url": "https://avatars.githubusercontent.com/u/424242",
		})
	})
	mux.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gho_mock_token_123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		g.mu.Lock()
		emails := slices.Clone(g.emails)
		g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(emails)
	})
	g.server = httptest.NewServer(mux)
	t.Cleanup(g.server.Close)
	return g
}

func newUpstreamRoutingClient(oidcOP *mockOIDCProvider, gh *mockGitHubServer) *http.Client {
	oidcURL, _ := url.Parse(oidcOP.server.URL)
	ghURL, _ := url.Parse(gh.server.URL)
	base := http.DefaultTransport
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			switch cloned.URL.Host {
			case "accounts.google.com":
				cloned.Header.Set("X-Mock-Proto", "https")
				cloned.Host = "accounts.google.com"
				cloned.URL.Scheme = oidcURL.Scheme
				cloned.URL.Host = oidcURL.Host
			case "github.com", "api.github.com":
				cloned.URL.Scheme = ghURL.Scheme
				cloned.URL.Host = ghURL.Host
			}
			return base.RoundTrip(cloned)
		}),
	}
}

func newCryptoKeyFile(t *testing.T) string {
	t.Helper()
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "crypto.key")
	if err := os.WriteFile(p, raw[:], 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHandshakeManagerSecureAndUnsecureOneTimeLifecycle(t *testing.T) {
	t.Parallel()

	keyPath := newCryptoKeyFile(t)
	oidcCfg := &oidcconfpb.OIDC{CryptoKeyPath: &keyPath}

	httpsMgr, err := NewHandshakeManager(&iamconfpb.IAM{}, oidcCfg, &corepb.App{ExternalUrl: "https://iam.example.com"})
	if err != nil {
		t.Fatalf("NewHandshakeManager(https) error = %v", err)
	}
	if httpsMgr.CookieName() != "__Host-iam_idp_hs" {
		t.Fatalf("https CookieName = %q, want __Host-iam_idp_hs", httpsMgr.CookieName())
	}

	wIssue := httptest.NewRecorder()
	state, nonce, verifier, err := httpsMgr.Issue(wIssue, HandshakePayload{
		IdpID:     "google",
		Intent:    IntentLogin,
		FlowID:    "flow-123",
		OwnerHash: "owner-hash-123",
	})
	if err != nil || state == "" || nonce == "" || verifier == "" {
		t.Fatalf("Issue() = (%q, %q, %q, %v)", state, nonce, verifier, err)
	}
	issuedCookies := wIssue.Result().Cookies()
	if len(issuedCookies) != 1 || !issuedCookies[0].Secure || !issuedCookies[0].HttpOnly || issuedCookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("issued cookie attributes = %+v", issuedCookies)
	}

	// Consume decodes payload and immediately emits deletion Set-Cookie.
	rCallback := httptest.NewRequest(http.MethodGet, "https://iam.example.com/v1/iam/authn/idp/google/callback", nil)
	rCallback.AddCookie(issuedCookies[0])
	wConsume := httptest.NewRecorder()
	got, err := httpsMgr.Consume(wConsume, rCallback)
	if err != nil || got.IdpID != "google" || got.FlowID != "flow-123" || got.State != state || got.Nonce != nonce || got.CodeVerifier != verifier {
		t.Fatalf("Consume() = (%+v, %v)", got, err)
	}
	delCookies := wConsume.Result().Cookies()
	if len(delCookies) != 1 || delCookies[0].MaxAge >= 0 {
		t.Fatalf("expected deletion cookie, got %+v", delCookies)
	}

	// Tampered cookie is rejected.
	rTamper := httptest.NewRequest(http.MethodGet, "https://iam.example.com/v1/iam/authn/idp/google/callback", nil)
	badCookie := *issuedCookies[0]
	badCookie.Value += "tampered"
	rTamper.AddCookie(&badCookie)
	if _, err := httpsMgr.Consume(httptest.NewRecorder(), rTamper); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("Consume(tampered) = %v, want ErrHandshakeInvalid", err)
	}

	// HTTP loopback uses unprefixed cookie name without Secure flag.
	httpMgr, err := NewHandshakeManager(&iamconfpb.IAM{}, oidcCfg, &corepb.App{ExternalUrl: "http://127.0.0.1:10000"})
	if err != nil || httpMgr.CookieName() != "iam_idp_hs" {
		t.Fatalf("NewHandshakeManager(http) = (%v, %v)", httpMgr, err)
	}
}

type idpTestMemRepo struct {
	mu      sync.RWMutex
	records map[string]*biz.IdentityProviderSecretRecord
}

func newIdpTestMemRepo() *idpTestMemRepo {
	return &idpTestMemRepo{records: make(map[string]*biz.IdentityProviderSecretRecord)}
}

func (r *idpTestMemRepo) Create(_ context.Context, p *iamidpv1.IdentityProvider, ct []byte, prefix string, now time.Time) (*iamidpv1.IdentityProvider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.records[p.GetIdpId()]; exists {
		return nil, biz.ErrAlreadyExists
	}
	c := proto.CloneOf(p)
	c.ClientSecret = nil
	c.ClientSecretPrefix = prefix
	c.CreateTime = timestamppb.New(now)
	c.UpdateTime = timestamppb.New(now)
	c.Etag = "etag-1"
	r.records[c.GetIdpId()] = &biz.IdentityProviderSecretRecord{Provider: proto.CloneOf(c), ClientSecretCiphertext: slices.Clone(ct)}
	return c, nil
}

func (r *idpTestMemRepo) Get(_ context.Context, id string) (*iamidpv1.IdentityProvider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return proto.CloneOf(rec.Provider), nil
}

func (r *idpTestMemRepo) GetWithCiphertext(_ context.Context, id string) (*biz.IdentityProviderSecretRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &biz.IdentityProviderSecretRecord{Provider: proto.CloneOf(rec.Provider), ClientSecretCiphertext: slices.Clone(rec.ClientSecretCiphertext)}, nil
}

func (r *idpTestMemRepo) List(_ context.Context, q corecrud.ListQuery) (corecrud.ListResult[*iamidpv1.IdentityProvider], error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var items []*iamidpv1.IdentityProvider
	for _, rec := range r.records {
		items = append(items, proto.CloneOf(rec.Provider))
	}
	total := int64(len(items))
	return corecrud.NewListResult(q, items, "", &total)
}

func (r *idpTestMemRepo) ListPublicActive(_ context.Context) ([]*authnpb.ExternalIdentityProvider, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*authnpb.ExternalIdentityProvider
	for _, rec := range r.records {
		if rec.Provider.GetStatus() == iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE {
			out = append(out, &authnpb.ExternalIdentityProvider{
				IdpId:       rec.Provider.GetIdpId(),
				DisplayName: rec.Provider.GetDisplayName(),
				Template:    rec.Provider.GetTemplate(),
				LogoUri:     rec.Provider.GetLogoUri(),
			})
		}
	}
	return out, nil
}

func (r *idpTestMemRepo) Update(_ context.Context, id string, patch *iamidpv1.IdentityProvider, _ *fieldmaskpb.FieldMask, ct []byte, prefix, etag string, now time.Time) (*iamidpv1.IdentityProvider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if rec.Provider.GetEtag() != etag {
		return nil, biz.ErrMutationMiss
	}
	c := proto.CloneOf(patch)
	c.ClientSecret = nil
	c.CreateTime = rec.Provider.GetCreateTime()
	c.UpdateTime = timestamppb.New(now)
	c.Etag = rec.Provider.GetEtag() + "-r"
	if len(ct) > 0 {
		c.ClientSecretPrefix = prefix
		rec.ClientSecretCiphertext = slices.Clone(ct)
	} else {
		c.ClientSecretPrefix = rec.Provider.GetClientSecretPrefix()
	}
	rec.Provider = proto.CloneOf(c)
	return c, nil
}

func (r *idpTestMemRepo) UpdateStatus(_ context.Context, id, etag string, st iamidpv1.IdentityProviderStatus, now time.Time) (*iamidpv1.IdentityProvider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.records[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if rec.Provider.GetEtag() != etag {
		return nil, biz.ErrMutationMiss
	}
	rec.Provider.Status = st
	rec.Provider.Etag = rec.Provider.GetEtag() + "-s"
	rec.Provider.UpdateTime = timestamppb.New(now)
	return proto.CloneOf(rec.Provider), nil
}

func (r *idpTestMemRepo) Delete(_ context.Context, id, etag string, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.records[id]
	if !ok {
		return biz.ErrNotFound
	}
	if rec.Provider.GetEtag() != etag {
		return biz.ErrMutationMiss
	}
	delete(r.records, id)
	return nil
}

func TestOIDCGoogleGitHubAdaptersAndRegistryCacheEviction(t *testing.T) {
	t.Parallel()

	mockOP := newMockOIDCProvider(t)
	mockGH := newMockGitHubServer(t)
	httpClient := newUpstreamRoutingClient(mockOP, mockGH)

	keyPath := newCryptoKeyFile(t)
	oidcCfg := &oidcconfpb.OIDC{CryptoKeyPath: &keyPath}
	aead, err := biz.NewSecretAEAD(oidcCfg)
	if err != nil {
		t.Fatal(err)
	}
	repo := newIdpTestMemRepo()
	app := &corepb.App{ExternalUrl: "http://127.0.0.1:10000"}
	idpUC, err := biz.NewIdentityProviderUsecase(repo, aead, app)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := NewRegistry(idpUC, WithHTTPClient(httpClient))
	if err != nil {
		t.Fatal(err)
	}
	plan := corecrud.MustBuildResourcePlan[*iamidpv1.IdentityProvider](iamidpv1.IdentityProviderCRUDDescriptor())
	ctx := t.Context()

	// 1. GENERIC_OIDC over loopback HTTP + singleflight discovery caching + PKCE S256 + Userinfo fallback + Nonce verification.
	oidcPrep, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC.Enum(),
		DisplayName:  new("Mock OIDC"),
		Issuer:       new(mockOP.server.URL),
		ClientId:     new("oidc-client"),
		ClientSecret: new("oidc-secret-123456"),
	})
	if err != nil {
		t.Fatal(err)
	}
	createdOIDC, err := idpUC.CreateIdentityProvider(ctx, "mock-oidc", oidcPrep)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := reg.Resolve(ctx, "mock-oidc"); err != nil {
				t.Errorf("concurrent Resolve(mock-oidc) error = %v", err)
			}
		})
	}
	wg.Wait()
	if hits := mockOP.discoveryHits.Load(); hits != 1 {
		t.Fatalf("discoveryHits = %d, want 1 cached discovery", hits)
	}

	oidcAdapter, err := reg.Resolve(ctx, "mock-oidc")
	if err != nil {
		t.Fatal(err)
	}
	verifier := "pkce-verifier-0123456789abcdefghijklmnopqrstuvwxyzABCDEF"
	authURLStr := oidcAdapter.AuthURL("state-1", "nonce-1", verifier)
	parsedAuthURL, err := url.Parse(authURLStr)
	if err != nil {
		t.Fatal(err)
	}
	if parsedAuthURL.Query().Get("code_challenge_method") != "S256" || parsedAuthURL.Query().Get("nonce") != "nonce-1" {
		t.Fatalf("AuthURL missing PKCE S256 or nonce: %s", authURLStr)
	}

	// Test Userinfo fallback when ID token omits email/profile claims.
	mockOP.mu.Lock()
	mockOP.omitClaims = true
	mockOP.userinfoEmail = "userinfo@example.com"
	mockOP.userinfoName = "Userinfo Name"
	mockOP.mu.Unlock()
	mockOP.issueCode("code-oidc-1", mockOIDCCode{
		issuer:        mockOP.server.URL,
		clientID:      "oidc-client",
		nonce:         "nonce-1",
		codeChallenge: parsedAuthURL.Query().Get("code_challenge"),
		subject:       "sub-oidc-1",
	})
	extOIDC, err := oidcAdapter.Exchange(ctx, "code-oidc-1", "nonce-1", verifier)
	if err != nil {
		t.Fatalf("Exchange(GENERIC_OIDC + userinfo) error = %v", err)
	}
	if extOIDC.Subject != "sub-oidc-1" || extOIDC.Email != "userinfo@example.com" || !extOIDC.EmailVerified || extOIDC.Name != "Userinfo Name" {
		t.Fatalf("extOIDC = %+v", extOIDC)
	}

	// Nonce mismatch must be rejected!
	mockOP.mu.Lock()
	mockOP.omitClaims = false
	mockOP.overrideNonce = "forged-nonce"
	mockOP.mu.Unlock()
	mockOP.issueCode("code-bad-nonce", mockOIDCCode{
		issuer:        mockOP.server.URL,
		clientID:      "oidc-client",
		nonce:         "nonce-1",
		codeChallenge: parsedAuthURL.Query().Get("code_challenge"),
		subject:       "sub-oidc-1",
		email:         "u@example.com",
		emailVerified: true,
	})
	if _, err := oidcAdapter.Exchange(ctx, "code-bad-nonce", "nonce-1", verifier); err == nil {
		t.Fatal("Exchange() accepted mismatched OIDC nonce")
	}
	mockOP.mu.Lock()
	mockOP.overrideNonce = ""
	mockOP.mu.Unlock()

	// 2. GOOGLE template resolves fixed https://accounts.google.com issuer via custom RoundTripper.
	googlePrep, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GOOGLE.Enum(),
		DisplayName:  new("Google"),
		ClientId:     new("google-cid"),
		ClientSecret: new("google-secret-123456"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idpUC.CreateIdentityProvider(ctx, "google", googlePrep); err != nil {
		t.Fatal(err)
	}
	googleAdapter, err := reg.Resolve(ctx, "google")
	if err != nil {
		t.Fatalf("Resolve(google) error = %v", err)
	}
	gAuthURL, _ := url.Parse(googleAdapter.AuthURL("st-g", "nn-g", verifier))
	mockOP.issueCode("code-google-1", mockOIDCCode{
		issuer:        "https://accounts.google.com",
		clientID:      "google-cid",
		nonce:         "nn-g",
		codeChallenge: gAuthURL.Query().Get("code_challenge"),
		subject:       "google-sub-99",
		email:         "guser@gmail.com",
		emailVerified: true,
		name:          "Google User",
	})
	extGoogle, err := googleAdapter.Exchange(ctx, "code-google-1", "nn-g", verifier)
	if err != nil || extGoogle.Subject != "google-sub-99" || extGoogle.Email != "guser@gmail.com" {
		t.Fatalf("Exchange(GOOGLE) = (%+v, %v)", extGoogle, err)
	}

	// 3. GITHUB template exchanges OAuth2 code with PKCE and resolves Users.Get + Users.ListEmails.
	ghPrep, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
		DisplayName:  new("GitHub"),
		ClientId:     new("gh-cid"),
		ClientSecret: new("gho_client_secret_123"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idpUC.CreateIdentityProvider(ctx, "github", ghPrep); err != nil {
		t.Fatal(err)
	}
	ghAdapter, err := reg.Resolve(ctx, "github")
	if err != nil {
		t.Fatalf("Resolve(github) error = %v", err)
	}
	ghAuthURL, _ := url.Parse(ghAdapter.AuthURL("st-gh", "unused-nonce", verifier))
	mockGH.mu.Lock()
	mockGH.expectedChall = ghAuthURL.Query().Get("code_challenge")
	mockGH.mu.Unlock()

	extGH, err := ghAdapter.Exchange(ctx, "code-gh-1", "", verifier)
	if err != nil {
		t.Fatalf("Exchange(GITHUB) error = %v", err)
	}
	if extGH.Subject != "424242" || extGH.Email != "octocat@github.example" || !extGH.EmailVerified || extGH.Nickname != "octocat" || extGH.Name != "The Octocat" {
		t.Fatalf("extGH = %+v", extGH)
	}

	// Fallback to non-primary verified email; unverified email sets EmailVerified=false.
	mockGH.mu.Lock()
	mockGH.emails = []map[string]any{
		{"email": "unverified-primary@github.example", "primary": true, "verified": false},
		{"email": "verified-secondary@github.example", "primary": false, "verified": true},
	}
	mockGH.mu.Unlock()
	extGHFallback, err := ghAdapter.Exchange(ctx, "code-gh-2", "", verifier)
	if err != nil || extGHFallback.Email != "verified-secondary@github.example" || !extGHFallback.EmailVerified {
		t.Fatalf("extGHFallback = (%+v, %v)", extGHFallback, err)
	}

	mockGH.mu.Lock()
	mockGH.emails = []map[string]any{
		{"email": "only-unverified@github.example", "primary": true, "verified": false},
	}
	mockGH.mu.Unlock()
	extGHUnverified, err := ghAdapter.Exchange(ctx, "code-gh-3", "", verifier)
	if err != nil || extGHUnverified.Email != "only-unverified@github.example" || extGHUnverified.EmailVerified {
		t.Fatalf("extGHUnverified = (%+v, %v)", extGHUnverified, err)
	}

	// 4. Etag change triggers fresh Discovery; Disable evicts cached adapter and returns ErrIdpUnavailable.
	hitsBeforeUpdate := mockOP.discoveryHits.Load()
	updPrep, err := plan.PrepareUpdate(
		&iamidpv1.IdentityProvider{Name: "identityProviders/mock-oidc", DisplayName: new("Mock OIDC v2"), Etag: createdOIDC.GetEtag()},
		&fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
		corecrud.UpdateOptions{Etag: createdOIDC.GetEtag()},
	)
	if err != nil {
		t.Fatal(err)
	}
	updatedOIDC, err := idpUC.UpdateIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("mock-oidc"), updPrep)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Resolve(ctx, "mock-oidc"); err != nil {
		t.Fatal(err)
	}
	if mockOP.discoveryHits.Load() != hitsBeforeUpdate+1 {
		t.Fatalf("expected re-discovery after etag change, hits=%d", mockOP.discoveryHits.Load())
	}

	if _, err := idpUC.DisableIdentityProvider(ctx, iamidpv1.NewIdentityProviderName("mock-oidc"), updatedOIDC.GetEtag()); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Resolve(ctx, "mock-oidc"); !errors.Is(err, biz.ErrIdpUnavailable) {
		t.Fatalf("Resolve(disabled) = %v, want ErrIdpUnavailable", err)
	}
}

type handlerStubUsers struct{ user *userpb.User }

func (s *handlerStubUsers) Create(context.Context, *userpb.User, string, string) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) FindByEmail(context.Context, string) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) FindByEmailIncludingDeleted(context.Context, string) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) Get(context.Context, string) (*userpb.User, error) { return s.user, nil }
func (s *handlerStubUsers) UpdateProfile(context.Context, string, string, *userpb.UserProfile) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) UpdateStatus(context.Context, string, string, userpb.UserStatus, time.Time) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) GetUser(context.Context, userpb.UserName) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) ListUsers(_ context.Context, q corecrud.ListQuery, _ bool) (corecrud.ListResult[*userpb.User], error) {
	return corecrud.NewListResult[*userpb.User](q, nil, "", nil)
}
func (s *handlerStubUsers) UpdateUser(context.Context, userpb.UserName, *userpb.User, *fieldmaskpb.FieldMask, string) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) SoftDelete(context.Context, string, *biz.DeleteAccountProof, time.Time) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) Undelete(context.Context, string, time.Time) (*userpb.User, error) {
	return s.user, nil
}
func (s *handlerStubUsers) Expunge(context.Context, string) error { return nil }

type handlerStubCreds struct{}

func (handlerStubCreds) FindActivePassword(context.Context, string) (*biz.PasswordCredential, error) {
	return nil, biz.ErrNotFound
}
func (handlerStubCreds) CreateInitialPassword(context.Context, string, string, string, time.Time) error {
	return nil
}
func (handlerStubCreds) ReplacePassword(context.Context, string, string, string, string, string, time.Time) error {
	return nil
}
func (handlerStubCreds) SetPasswordAndRevokeSessions(context.Context, string, string, time.Time) error {
	return nil
}

type handlerStubSessions struct{ session *biz.LoginSession }

func (s *handlerStubSessions) Find(_ context.Context, id string) (*biz.LoginSession, error) {
	if s.session == nil || s.session.ID != id {
		return nil, biz.ErrNotFound
	}
	return s.session, nil
}
func (s *handlerStubSessions) Revoke(context.Context, string, time.Time) error    { return nil }
func (s *handlerStubSessions) RevokeAll(context.Context, string, time.Time) error { return nil }

type handlerStubFlows struct {
	flows map[string]*biz.AuthFlowSnapshot
}

func (f *handlerStubFlows) FindPendingOIDCRequest(context.Context, string, time.Time) (*authnpb.AuthFlowOidcContext, time.Time, error) {
	return nil, time.Time{}, biz.ErrNotFound
}
func (f *handlerStubFlows) Create(_ context.Context, seed *authnpb.AuthFlow, ownerHash, oidcID string, _ time.Time) (*authnpb.AuthFlow, error) {
	c := proto.CloneOf(seed)
	f.flows[c.GetFlowId()] = &biz.AuthFlowSnapshot{Flow: proto.CloneOf(c), OwnerHash: ownerHash, Status: biz.AuthFlowStatusActive, OIDCRequestID: oidcID}
	return c, nil
}
func (f *handlerStubFlows) Get(_ context.Context, id string) (*biz.AuthFlowSnapshot, error) {
	s, ok := f.flows[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	cp := *s
	cp.Flow = proto.CloneOf(s.Flow)
	return &cp, nil
}
func (f *handlerStubFlows) Invalidate(context.Context, string, time.Time) error { return nil }
func (f *handlerStubFlows) AdvanceAfterPassword(context.Context, string, string, biz.PasswordCredential, string, []string, time.Duration, time.Time) (*authnpb.AuthFlow, *biz.LoginSession, error) {
	return nil, nil, biz.ErrAuthFlowInvalidated
}
func (f *handlerStubFlows) CompleteUpdatePassword(context.Context, string, string, string, time.Duration, time.Time) (*authnpb.AuthFlow, *biz.LoginSession, error) {
	return nil, nil, biz.ErrAuthFlowInvalidated
}
func (f *handlerStubFlows) Reset(context.Context, string, string, string, time.Time) (*authnpb.AuthFlow, string, error) {
	return nil, "", biz.ErrAuthFlowNotFound
}
func (f *handlerStubFlows) Cancel(context.Context, string, string, time.Time) (string, string, string, error) {
	return "", "", "", biz.ErrAuthFlowNotFound
}

type handlerStubConsents struct{}

func (handlerStubConsents) GetConsentView(context.Context, string, string, string, time.Time) (*authnpb.ConsentView, error) {
	return nil, biz.ErrOIDCRequestInvalid
}
func (handlerStubConsents) ApproveConsent(context.Context, string, string, string, time.Time) (string, error) {
	return "", biz.ErrOIDCRequestInvalid
}
func (handlerStubConsents) DenyConsent(context.Context, string, string, time.Time) (string, string, string, error) {
	return "", "", "", biz.ErrOIDCRequestInvalid
}
func (handlerStubConsents) ListAuthorizedApps(context.Context, string) ([]*accountpb.AuthorizedApp, error) {
	return nil, nil
}
func (handlerStubConsents) RevokeAuthorizedApp(context.Context, string, string, time.Time) error {
	return nil
}

type handlerStubVerify struct{}

func (handlerStubVerify) Create(context.Context, string, string, string, time.Time) error { return nil }
func (handlerStubVerify) ConsumeAndActivate(context.Context, string, time.Time) (string, error) {
	return "", nil
}

type handlerStubReset struct{}

func (handlerStubReset) Create(context.Context, string, string, time.Time) error { return nil }
func (handlerStubReset) Peek(context.Context, string, time.Time) (*biz.PasswordResetProof, error) {
	return nil, biz.ErrInvalidToken
}
func (handlerStubReset) ConsumeAndReplacePassword(context.Context, biz.PasswordResetProof, string, time.Time) (string, error) {
	return "", nil
}

type handlerStubCAP struct{}

func (handlerStubCAP) ValidateToken(context.Context, string) (bool, error) { return true, nil }

type handlerStubMailer struct{}

func (handlerStubMailer) SendVerification(context.Context, string, string, int) error  { return nil }
func (handlerStubMailer) SendPasswordReset(context.Context, string, string, int) error { return nil }

type handlerStubFederation struct {
	sessions *handlerStubSessions
	user     *userpb.User
	linked   int
	linkErr  error
}

func (f *handlerStubFederation) CompleteLoginCallback(_ context.Context, flowID, _, _ string, claims biz.ExternalIdentity, _ time.Duration, now time.Time) (*authnpb.AuthFlow, *biz.LoginSession, string, error) {
	login := &biz.LoginSession{ID: "fed-sess-1", UserID: f.user.GetUserId(), AMR: []string{biz.AMRFederated}, AuthTime: now}
	f.sessions.session = login
	return &authnpb.AuthFlow{
		FlowId:       flowID,
		State:        authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED,
		CompletedAmr: []string{biz.AMRFederated},
		Email:        claims.Email,
		ContinueUrl:  "/account/",
		User:         f.user,
	}, login, f.user.GetUserId(), nil
}
func (f *handlerStubFederation) ConfirmIdpLink(context.Context, string, string, biz.PasswordCredential, time.Duration, time.Time) (*authnpb.AuthFlow, *biz.LoginSession, error) {
	return nil, nil, biz.ErrAuthFlowInvalidated
}
func (f *handlerStubFederation) CanStartLink(context.Context, string, string) error { return f.linkErr }
func (f *handlerStubFederation) LinkUserIdentity(context.Context, string, string, string, biz.ExternalIdentity, time.Time) error {
	if f.linkErr != nil {
		return f.linkErr
	}
	f.linked++
	return nil
}
func (f *handlerStubFederation) ListUserIdentities(context.Context, string) ([]*accountpb.ExternalIdentity, []*authnpb.ExternalIdentityProvider, error) {
	return nil, nil, nil
}
func (f *handlerStubFederation) UnlinkUserIdentity(context.Context, string, string, time.Time) error {
	return nil
}

type captureAuditor struct {
	mu     sync.Mutex
	events []cloudevents.Event
}

func (c *captureAuditor) Emit(_ context.Context, ev cloudevents.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, ev.Clone())
	return nil
}

func TestHTTPHandlerSecurityBindingsCancellationAndAudit(t *testing.T) {
	t.Parallel()

	mockOP := newMockOIDCProvider(t)
	mockGH := newMockGitHubServer(t)
	httpClient := newUpstreamRoutingClient(mockOP, mockGH)

	keyPath := newCryptoKeyFile(t)
	iamCfg := &iamconfpb.IAM{}
	oidcCfg := &oidcconfpb.OIDC{
		Issuer:        proto.String("http://127.0.0.1:10000"),
		CryptoKeyPath: &keyPath,
	}
	app := &corepb.App{ExternalUrl: "http://127.0.0.1:10000"}
	aead, err := biz.NewSecretAEAD(oidcCfg)
	if err != nil {
		t.Fatal(err)
	}
	idpRepo := newIdpTestMemRepo()
	idpUC, err := biz.NewIdentityProviderUsecase(idpRepo, aead, app)
	if err != nil {
		t.Fatal(err)
	}
	plan := corecrud.MustBuildResourcePlan[*iamidpv1.IdentityProvider](iamidpv1.IdentityProviderCRUDDescriptor())
	ghPrep, err := plan.PrepareCreate(&iamidpv1.IdentityProvider{
		Template:     iamidpv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GITHUB.Enum(),
		DisplayName:  new("GitHub"),
		ClientId:     new("gh-cid"),
		ClientSecret: new("gho_secret_123456"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idpUC.CreateIdentityProvider(t.Context(), "github", ghPrep); err != nil {
		t.Fatal(err)
	}

	u := &userpb.User{UserId: "user-fed-1", Email: new("octocat@github.example"), Status: userpb.UserStatus_USER_STATUS_ACTIVE, EmailVerified: true}
	users := &handlerStubUsers{user: u}
	sessRepo := &handlerStubSessions{}
	sessUC, err := biz.NewSessionUsecase(users, sessRepo)
	if err != nil {
		t.Fatal(err)
	}
	flowRepo := &handlerStubFlows{flows: make(map[string]*biz.AuthFlowSnapshot)}
	fedRepo := &handlerStubFederation{sessions: sessRepo, user: u}
	authnUC, err := biz.NewAuthenticationUsecase(iamCfg, oidcCfg, users, handlerStubCreds{}, sessUC, flowRepo, handlerStubConsents{}, idpRepo, fedRepo)
	if err != nil {
		t.Fatal(err)
	}
	accUC, err := biz.NewAccountUsecase(iamCfg, users, handlerStubCreds{}, handlerStubVerify{}, handlerStubReset{}, handlerStubConsents{}, fedRepo, handlerStubCAP{}, handlerStubMailer{}, app)
	if err != nil {
		t.Fatal(err)
	}

	manager := scs.New()
	manager.Store = memstore.New()
	manager.Cookie.Name = "iam_session"
	manager.Cookie.Secure = false

	reg, err := NewRegistry(idpUC, WithHTTPClient(httpClient))
	if err != nil {
		t.Fatal(err)
	}
	hsMgr, err := NewHandshakeManager(iamCfg, oidcCfg, app)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(reg, hsMgr, authnUC, accUC, sessUC, manager)
	if err != nil {
		t.Fatal(err)
	}
	auditor := &captureAuditor{}
	srv := khttp.NewServer(khttp.Filter(httpsession.LoadAndSave(manager)))
	RegisterHTTPServer(srv, h, auditor)

	// Seed browser A with an owned AUTHENTICATE flow.
	var scsCookie *http.Cookie
	var flowID string
	seedRec := httptest.NewRecorder()
	httpsession.LoadAndSave(manager)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		f, ownerTok, createErr := authnUC.CreateAuthFlow(r.Context(), "", "", "")
		if createErr != nil {
			t.Fatal(createErr)
		}
		flowID = f.GetFlowId()
		manager.Put(r.Context(), iamauthn.AuthFlowOwnerKey, ownerTok)
	})).ServeHTTP(seedRec, httptest.NewRequest(http.MethodPost, "/seed", nil))
	scsCookie = seedRec.Result().Cookies()[0]

	doStart := func(query string, ck *http.Cookie) (*httptest.ResponseRecorder, *http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:10000/v1/iam/authn/idp/github/start?"+query, nil)
		if ck != nil {
			req.AddCookie(ck)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var hsCk *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == hsMgr.CookieName() {
				hsCk = c
			}
		}
		return rec, hsCk
	}

	// 1. Upstream cancellation redirects cleanly to idp_error=cancelled.
	startCancelRec, hsCancelCk := doStart("flow="+flowID, scsCookie)
	if startCancelRec.Code != http.StatusFound || hsCancelCk == nil {
		t.Fatalf("Start(cancel) status=%d hs=%v", startCancelRec.Code, hsCancelCk)
	}
	upCancelURL, _ := url.Parse(startCancelRec.Header().Get("Location"))
	cancelState := upCancelURL.Query().Get("state")

	cbCancelReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:10000/v1/iam/authn/idp/github/callback?error=access_denied&state="+url.QueryEscape(cancelState), nil)
	cbCancelReq.AddCookie(scsCookie)
	cbCancelReq.AddCookie(hsCancelCk)
	cbCancelRec := httptest.NewRecorder()
	srv.ServeHTTP(cbCancelRec, cbCancelReq)
	if cbCancelRec.Code != http.StatusFound || !strings.Contains(cbCancelRec.Header().Get("Location"), "idp_error=cancelled") {
		t.Fatalf("Callback(cancelled) = (%d, %q)", cbCancelRec.Code, cbCancelRec.Header().Get("Location"))
	}

	// 2. Cross-browser theft (valid handshake cookie without matching SCS AuthFlowOwnerKey) -> rejected!
	startTheftRec, hsTheftCk := doStart("flow="+flowID, scsCookie)
	upTheftURL, _ := url.Parse(startTheftRec.Header().Get("Location"))
	cbTheftReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:10000/v1/iam/authn/idp/github/callback?code=code-1&state="+url.QueryEscape(upTheftURL.Query().Get("state")), nil)
	cbTheftReq.AddCookie(hsTheftCk) // attacker lacks Browser A's scsCookie
	cbTheftRec := httptest.NewRecorder()
	srv.ServeHTTP(cbTheftRec, cbTheftReq)
	if cbTheftRec.Code != http.StatusFound || !strings.Contains(cbTheftRec.Header().Get("Location"), "idp_error=handshake_expired") {
		t.Fatalf("Callback(cross-browser) = (%d, %q)", cbTheftRec.Code, cbTheftRec.Header().Get("Location"))
	}

	// 3. Valid login callback exchanges GitHub code, rotates SCS cookie, redirects to /account/, and emits CloudEvent!
	startOKRec, hsOKCk := doStart("flow="+flowID, scsCookie)
	upOKURL, _ := url.Parse(startOKRec.Header().Get("Location"))
	mockGH.mu.Lock()
	mockGH.expectedChall = upOKURL.Query().Get("code_challenge")
	mockGH.mu.Unlock()

	cbOKReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:10000/v1/iam/authn/idp/github/callback?code=valid-gh-code&state="+url.QueryEscape(upOKURL.Query().Get("state")), nil)
	cbOKReq.AddCookie(scsCookie)
	cbOKReq.AddCookie(hsOKCk)
	cbOKRec := httptest.NewRecorder()
	srv.ServeHTTP(cbOKRec, cbOKReq)
	if cbOKRec.Code != http.StatusFound || cbOKRec.Header().Get("Location") != "/account/" {
		t.Fatalf("Callback(login success) = (%d, %q)", cbOKRec.Code, cbOKRec.Header().Get("Location"))
	}
	var loggedInCookie *http.Cookie
	for _, c := range cbOKRec.Result().Cookies() {
		if c.Name == manager.Cookie.Name && c.Value != "" && c.Value != scsCookie.Value {
			loggedInCookie = c
		}
	}
	if loggedInCookie == nil {
		t.Fatal("Callback(login success) did not rotate SCS session cookie")
	}

	// 4. Personal center intent=link binds identity and redirects to /account/security/?linked=github.
	startLinkRec, hsLinkCk := doStart("intent=link", loggedInCookie)
	if startLinkRec.Code != http.StatusFound || hsLinkCk == nil {
		t.Fatalf("Start(intent=link) = (%d, %v)", startLinkRec.Code, hsLinkCk)
	}
	upLinkURL, _ := url.Parse(startLinkRec.Header().Get("Location"))
	mockGH.mu.Lock()
	mockGH.expectedChall = upLinkURL.Query().Get("code_challenge")
	mockGH.mu.Unlock()

	cbLinkReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:10000/v1/iam/authn/idp/github/callback?code=valid-link-code&state="+url.QueryEscape(upLinkURL.Query().Get("state")), nil)
	cbLinkReq.AddCookie(loggedInCookie)
	cbLinkReq.AddCookie(hsLinkCk)
	cbLinkRec := httptest.NewRecorder()
	srv.ServeHTTP(cbLinkRec, cbLinkReq)
	if cbLinkRec.Code != http.StatusFound || cbLinkRec.Header().Get("Location") != "/account/security/?linked=github" || fedRepo.linked != 1 {
		t.Fatalf("Callback(link success) = (%d, %q, linked=%d)", cbLinkRec.Code, cbLinkRec.Header().Get("Location"), fedRepo.linked)
	}

	auditor.mu.Lock()
	evCount := len(auditor.events)
	auditor.mu.Unlock()
	if evCount != 4 {
		t.Fatalf("expected 4 audited callback events, got %d", evCount)
	}
	_ = audit.CategoryAuthn
}
