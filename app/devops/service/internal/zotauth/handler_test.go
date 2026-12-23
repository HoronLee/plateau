package zotauth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/zotauth"
	security "github.com/HoronLee/plateau/security"
	plateaujwt "github.com/HoronLee/plateau/security/authn/jwt"
	jwtkeypb "github.com/Servora-Kit/servora/api/go/servora/security/jwt/v1"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

type fakeAuthz struct {
	allow map[string]bool
	calls int
}

func (f *fakeAuthz) Check(_ context.Context, actor security.Actor, action, resourceType, resourceID string) (bool, error) {
	f.calls++
	key := string(actor.Type) + ":" + actor.ID + "|" + action + "|" + resourceType + ":" + resourceID
	return f.allow[key], nil
}

func generateTestRSAKeyAndCert(t *testing.T) (*rsa.PrivateKey, *x509.Certificate, string, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-zot-signer"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "zot-token.key")
	certPath := filepath.Join(dir, "zot-token.crt")

	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600))
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644))
	return priv, cert, keyPath, certPath
}

func newTestIdentityJWTAuthn(t *testing.T) (*plateaujwt.Authenticator, func(actorType security.ActorType, subject string) string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	require.NoError(t, err)
	pubPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))

	verifier, err := securityjwt.NewFromConfig([]*jwtkeypb.VerificationKey{
		{
			Kid:    "test-id-kid",
			Source: &jwtkeypb.VerificationKey_PublicKeyPem{PublicKeyPem: pubPEM},
		},
	})
	require.NoError(t, err)

	authn, cleanup, err := plateaujwt.New(
		t.Context(),
		&jwtconfpb.JwtAuthnConfig{
			Issuer:   "https://id.plateau.localhost",
			Audience: "https://api.plateau.localhost",
		},
		plateaujwt.WithVerifier(verifier),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	mint := func(actorType security.ActorType, subject string) string {
		now := time.Now().UTC()
		claims := plateaujwt.TenantClaims{
			AccessClaims: plateaujwt.AccessClaims{
				RegisteredClaims: jwt.RegisteredClaims{
					Issuer:    "https://id.plateau.localhost",
					Subject:   subject,
					Audience:  jwt.ClaimStrings{"https://api.plateau.localhost"},
					IssuedAt:  jwt.NewNumericDate(now),
					ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
					ID:        "tok-" + subject,
				},
				ClientID:  "console",
				TokenUse:  "access",
				ActorType: actorType,
			},
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = "test-id-kid"
		signed, signErr := tok.SignedString(priv)
		require.NoError(t, signErr)
		return signed
	}
	return authn, mint
}

func parseSignedZotToken(t *testing.T, tokenStr string, cert *x509.Certificate) *zotauth.Claims {
	t.Helper()
	claims := &zotauth.Claims{}
	parsed, err := jwt.ParseWithClaims(tokenStr, claims, func(_ *jwt.Token) (any, error) {
		return cert.PublicKey, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithAudience("zot"), jwt.WithIssuer("https://registry.plateau.localhost"))
	require.NoError(t, err)
	require.True(t, parsed.Valid)
	return claims
}

func TestZotTokenHandler_ServiceAccountAndHumanScopes(t *testing.T) {
	_, cert, keyPath, certPath := generateTestRSAKeyAndCert(t)
	signer, err := zotauth.LoadSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	require.NoError(t, err)

	jwtAuthn, mintIdentityToken := newTestIdentityJWTAuthn(t)
	saToken := mintIdentityToken(security.ActorTypeServiceAccount, "sa-id-1")
	viewerToken := mintIdentityToken(security.ActorTypeHuman, "user-viewer-1")

	idServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/oauth/token", r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, r.ParseForm())
		require.Equal(t, "client_credentials", r.PostForm.Get("grant_type"))
		require.Equal(t, "https://api.plateau.localhost", r.PostForm.Get("resource"))
		u, p, ok := r.BasicAuth()
		if !ok || u != "sa_proj1" || p != "valid-sa-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": saToken})
	}))
	t.Cleanup(idServer.Close)

	authz := &fakeAuthz{
		allow: map[string]bool{
			"service_account:sa-id-1|can_view_devops|project:proj-1":   true,
			"service_account:sa-id-1|can_manage_devops|project:proj-1": true,
			"human:user-viewer-1|can_view_devops|project:proj-1":       true,
			"human:user-viewer-1|can_manage_devops|project:proj-1":     false,
		},
	}

	handler, err := zotauth.NewHandler(signer, jwtAuthn, authz, zotauth.Config{
		IdentityInternalURL: idServer.URL,
		CloudAPIAudience:    "https://api.plateau.localhost",
		HTTPClient:          idServer.Client(),
	}, nil)
	require.NoError(t, err)

	t.Run("missing credentials returns 401 with Bearer challenge", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v2/token?service=zot&scope=repository:proj-1/app:pull", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Contains(t, rec.Header().Get("WWW-Authenticate"), `Bearer realm="https://registry.plateau.localhost/v2/token",service="zot"`)
	})

	t.Run("service account editor gets pull+push on own project and empty on other project", func(t *testing.T) {
		authz.calls = 0
		req := httptest.NewRequest(
			http.MethodGet,
			"/v2/token?service=zot&scope=repository:proj-1/sample-app:pull,push&scope=repository:proj-1/buildcache/sample-app:pull,push&scope=repository:proj-2/secret:pull,push",
			nil,
		)
		req.SetBasicAuth("sa_proj1", "valid-sa-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		tokenStr, ok := body["token"].(string)
		require.True(t, ok)
		require.Equal(t, tokenStr, body["access_token"])

		claims := parseSignedZotToken(t, tokenStr, cert)
		require.Equal(t, "service_account:sa-id-1", claims.Subject)
		require.Len(t, claims.Access, 3)
		require.Equal(t, []string{"pull", "push"}, claims.Access[0].Actions)
		require.Equal(t, []string{"pull", "push"}, claims.Access[1].Actions)
		require.Empty(t, claims.Access[2].Actions)
		// Per-request cache should deduplicate proj-1 view/manage checks across the two proj-1 scopes.
		require.Equal(t, 4, authz.calls)
	})

	t.Run("human viewer is downgraded from pull,push to pull only", func(t *testing.T) {
		req := httptest.NewRequest(
			http.MethodGet,
			"/v2/token?service=zot&scope=repository:proj-1/sample-app:pull,push&scope=repository:invalidroot:pull",
			nil,
		)
		req.SetBasicAuth("token", viewerToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)

		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		claims := parseSignedZotToken(t, body["token"].(string), cert)
		require.Equal(t, "user:user-viewer-1", claims.Subject)
		require.Len(t, claims.Access, 2)
		require.Equal(t, []string{"pull"}, claims.Access[0].Actions)
		require.Empty(t, claims.Access[1].Actions)
	})

	t.Run("bad service account secret returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v2/token?service=zot&scope=repository:proj-1/app:pull", nil)
		req.SetBasicAuth("sa_proj1", "wrong-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}
