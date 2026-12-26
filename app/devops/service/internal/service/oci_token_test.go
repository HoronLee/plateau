package service_test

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
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/data"
	"github.com/HoronLee/plateau/app/devops/service/internal/service"
	security "github.com/HoronLee/plateau/security"
	plateaujwt "github.com/HoronLee/plateau/security/authn/jwt"
	jwtkeypb "github.com/Servora-Kit/servora/api/go/servora/security/jwt/v1"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type stubPermissionChecker struct {
	allow map[string]bool
	err   error
}

func (s *stubPermissionChecker) Check(_ context.Context, actor security.Actor, action, resourceType, resourceID string) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	return s.allow[string(actor.Type)+":"+actor.ID+"|"+action+"|"+resourceType+":"+resourceID], nil
}

func TestOCITokenService_HTTPProtocol(t *testing.T) {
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
	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(certDER)
	require.NoError(t, err)

	dir := t.TempDir()
	keyPath := filepath.Join(dir, "zot-token.key")
	certPath := filepath.Join(dir, "zot-token.crt")
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600))
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0o644))

	signer, err := biz.LoadOCITokenSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	require.NoError(t, err)

	idPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pubDER, err := x509.MarshalPKIXPublicKey(&idPriv.PublicKey)
	require.NoError(t, err)
	verifier, err := securityjwt.NewFromConfig([]*jwtkeypb.VerificationKey{{
		Kid:    "id-kid",
		Source: &jwtkeypb.VerificationKey_PublicKeyPem{PublicKeyPem: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))},
	}})
	require.NoError(t, err)

	jwtAuthn, cleanup, err := plateaujwt.New(
		t.Context(),
		&jwtconfpb.JwtAuthnConfig{Issuer: "https://id.plateau.localhost", Audience: "https://api.plateau.localhost"},
		plateaujwt.WithVerifier(verifier),
	)
	require.NoError(t, err)
	t.Cleanup(cleanup)

	now := time.Now().UTC()
	saTok := jwt.NewWithClaims(jwt.SigningMethodRS256, plateaujwt.TenantClaims{
		AccessClaims: plateaujwt.AccessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    "https://id.plateau.localhost",
				Subject:   "sa-1",
				Audience:  jwt.ClaimStrings{"https://api.plateau.localhost"},
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
				ID:        "tok-sa-1",
			},
			ClientID:  "sa_proj1",
			TokenUse:  "access",
			ActorType: security.ActorTypeServiceAccount,
		},
	})
	saTok.Header["kid"] = "id-kid"
	signedSA, err := saTok.SignedString(idPriv)
	require.NoError(t, err)

	idServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/oauth/token", r.URL.Path)
		u, p, ok := r.BasicAuth()
		if !ok || u != "sa_proj1" || p != "valid-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": signedSA})
	}))
	t.Cleanup(idServer.Close)

	exchanger, err := data.NewIdentityTokenExchanger(
		&conf.Devops{IdentityInternalUrl: proto.String(idServer.URL)},
		&jwtconfpb.JwtAuthnConfig{Audience: "https://api.plateau.localhost"},
	)
	require.NoError(t, err)

	authz := &stubPermissionChecker{
		allow: map[string]bool{
			"service_account:sa-1|can_view_devops|project:proj-1":   true,
			"service_account:sa-1|can_manage_devops|project:proj-1": true,
		},
	}
	uc, err := biz.NewOCITokenUsecase(signer, jwtAuthn, authz, exchanger, nil)
	require.NoError(t, err)
	svc, err := service.NewOCITokenService(uc, nil)
	require.NoError(t, err)

	t.Run("post returns 405", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v2/token", nil)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		require.Equal(t, http.MethodGet, rec.Header().Get("Allow"))
	})

	t.Run("missing auth returns 401 with challenge", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v2/token?service=zot&scope=repository:proj-1/app:pull", nil)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
		require.Contains(t, rec.Header().Get("WWW-Authenticate"), `Bearer realm="https://registry.plateau.localhost/v2/token",service="zot"`)
	})

	t.Run("valid service account gets signed token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v2/token?service=zot&scope=repository:proj-1/app:pull,push", nil)
		req.SetBasicAuth("sa_proj1", "valid-secret")
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

		var body map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		tokenStr, ok := body["token"].(string)
		require.True(t, ok)
		require.Equal(t, tokenStr, body["access_token"])

		claims := &biz.OCITokenClaims{}
		parsed, parseErr := jwt.ParseWithClaims(tokenStr, claims, func(_ *jwt.Token) (any, error) {
			return cert.PublicKey, nil
		})
		require.NoError(t, parseErr)
		require.True(t, parsed.Valid)
		require.Equal(t, "service_account:sa-1", claims.Subject)
		require.Equal(t, []string{"pull", "push"}, claims.Access[0].Actions)
	})

	t.Run("bad secret returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v2/token?service=zot&scope=repository:proj-1/app:pull", nil)
		req.SetBasicAuth("sa_proj1", "bad-secret")
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}
