package biz_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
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

type fakeIdentityExchanger struct {
	tokens map[string]string
	err    error
}

func (f *fakeIdentityExchanger) ExchangeServiceAccountToken(_ context.Context, clientID, clientSecret string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	tok, ok := f.tokens[clientID+":"+clientSecret]
	if !ok {
		return "", biz.ErrInvalidCredentials
	}
	return tok, nil
}

func generateTestRSAKeyAndCert(t *testing.T) (*x509.Certificate, string, string) {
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
	return cert, keyPath, certPath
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

func parseSignedOCIToken(t *testing.T, tokenStr string, cert *x509.Certificate) *biz.OCITokenClaims {
	t.Helper()
	claims := &biz.OCITokenClaims{}
	parsed, err := jwt.ParseWithClaims(tokenStr, claims, func(_ *jwt.Token) (any, error) {
		return cert.PublicKey, nil
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithAudience("zot"), jwt.WithIssuer("https://registry.plateau.localhost"))
	require.NoError(t, err)
	require.True(t, parsed.Valid)
	return claims
}

func TestOCITokenSigner_IssueInternalReadToken(t *testing.T) {
	cert, keyPath, certPath := generateTestRSAKeyAndCert(t)
	signer, err := biz.LoadOCITokenSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	require.NoError(t, err)

	tok, err := signer.IssueInternalReadToken([]biz.OCIAccessEntry{
		{Type: "repository", Name: "", Actions: []string{"pull"}},
		{Type: "repository", Name: "proj-1/app", Actions: []string{"pull", "push", "delete"}},
		{Type: "registry", Name: "catalog", Actions: []string{"*"}},
		{Type: "repository", Name: "proj-1/write-only", Actions: []string{"push"}},
	})
	require.NoError(t, err)

	claims := parseSignedOCIToken(t, tok, cert)
	require.Equal(t, "service:devops", claims.Subject)
	require.Equal(t, 60*time.Second, claims.ExpiresAt.Sub(claims.IssuedAt.Time))
	require.Equal(t, []biz.OCIAccessEntry{
		{Type: "repository", Name: "", Actions: []string{"pull"}},
		{Type: "repository", Name: "proj-1/app", Actions: []string{"pull"}},
		{Type: "registry", Name: "catalog", Actions: []string{"*"}},
	}, claims.Access)
}

func TestOCITokenUsecase_ExchangeBearerToken(t *testing.T) {
	cert, keyPath, certPath := generateTestRSAKeyAndCert(t)
	signer, err := biz.LoadOCITokenSignerFromFiles(keyPath, certPath, "https://registry.plateau.localhost", "zot", 5*time.Minute)
	require.NoError(t, err)

	jwtAuthn, mintIdentityToken := newTestIdentityJWTAuthn(t)
	saToken := mintIdentityToken(security.ActorTypeServiceAccount, "sa-id-1")
	viewerToken := mintIdentityToken(security.ActorTypeHuman, "user-viewer-1")

	exchanger := &fakeIdentityExchanger{
		tokens: map[string]string{
			"sa_proj1:valid-sa-secret": saToken,
		},
	}
	authz := &fakeAuthz{
		allow: map[string]bool{
			"service_account:sa-id-1|can_view_devops|project:proj-1":   true,
			"service_account:sa-id-1|can_manage_devops|project:proj-1": true,
			"human:user-viewer-1|can_view_devops|project:proj-1":       true,
			"human:user-viewer-1|can_manage_devops|project:proj-1":     false,
		},
	}

	uc, err := biz.NewOCITokenUsecase(signer, jwtAuthn, authz, exchanger, nil)
	require.NoError(t, err)

	t.Run("service account editor gets pull+push on own project and empty on other project", func(t *testing.T) {
		authz.calls = 0
		res, err := uc.ExchangeBearerToken(t.Context(), "sa_proj1", "valid-sa-secret", []string{
			"repository:proj-1/sample-app:pull,push",
			"repository:proj-1/buildcache/sample-app:pull,push",
			"repository:proj-2/secret:pull,push",
		})
		require.NoError(t, err)
		require.Equal(t, 300, res.ExpiresIn)

		claims := parseSignedOCIToken(t, res.Token, cert)
		require.Equal(t, "service_account:sa-id-1", claims.Subject)
		require.Len(t, claims.Access, 3)
		require.Equal(t, []string{"pull", "push"}, claims.Access[0].Actions)
		require.Equal(t, []string{"pull", "push"}, claims.Access[1].Actions)
		require.Empty(t, claims.Access[2].Actions)
		require.Equal(t, 4, authz.calls)
	})

	t.Run("human viewer is downgraded from pull,push to pull only", func(t *testing.T) {
		res, err := uc.ExchangeBearerToken(t.Context(), "token", viewerToken, []string{
			"repository:proj-1/sample-app:pull,push",
			"repository:invalidroot:pull",
		})
		require.NoError(t, err)

		claims := parseSignedOCIToken(t, res.Token, cert)
		require.Equal(t, "user:user-viewer-1", claims.Subject)
		require.Len(t, claims.Access, 2)
		require.Equal(t, []string{"pull"}, claims.Access[0].Actions)
		require.Empty(t, claims.Access[1].Actions)
	})

	t.Run("bad service account secret returns ErrInvalidCredentials", func(t *testing.T) {
		_, err := uc.ExchangeBearerToken(t.Context(), "sa_proj1", "wrong-secret", []string{"repository:proj-1/app:pull"})
		require.ErrorIs(t, err, biz.ErrInvalidCredentials)
	})
}
