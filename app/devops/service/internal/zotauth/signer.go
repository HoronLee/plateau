package zotauth

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"strings"
	"time"

	corecrud "github.com/Servora-Kit/servora/crud"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
	"github.com/golang-jwt/jwt/v5"
)

const minRSABits = 2048

// AccessEntry encodes one OCI Distribution v2 Bearer token authorization scope.
type AccessEntry struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	Actions []string `json:"actions"`
}

// Claims represents the RS256 Bearer JWT payload consumed by Zot http.auth.bearer.
type Claims struct {
	jwt.RegisteredClaims
	Access []AccessEntry `json:"access"`
}

// Signer signs short-lived OCI Distribution v2 Bearer JWTs backed by Servora's shared RSA JWT Signer.
type Signer struct {
	jwtSigner *securityjwt.Signer
	issuer    string
	service   string
	ttl       time.Duration
	now       func() time.Time
}

// NewSignerFromPEM constructs a Signer from an RSA (>=2048-bit) PKCS#1 or PKCS#8 private key PEM.
func NewSignerFromPEM(keyPEM []byte, issuer, service string, ttl time.Duration) (*Signer, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	service = strings.TrimSpace(service)
	if issuer == "" || service == "" {
		return nil, fmt.Errorf("zotauth: issuer and service are required")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	jwtSigner, err := securityjwt.NewSigner(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("zotauth: load rsa signing key: %w", err)
	}
	pub := jwtSigner.PublicKey()
	if pub == nil || pub.N.BitLen() < minRSABits {
		return nil, fmt.Errorf("zotauth: RSA signing key must be at least %d bits", minRSABits)
	}
	return &Signer{
		jwtSigner: jwtSigner,
		issuer:    issuer,
		service:   service,
		ttl:       ttl,
		now:       func() time.Time { return time.Now().UTC() },
	}, nil
}

// LoadSignerFromFiles loads an RSA (>=2048-bit) private key PEM and verifies it matches the paired X.509 certificate PEM when certPath is provided.
func LoadSignerFromFiles(keyPath, certPath, issuer, service string, ttl time.Duration) (*Signer, error) {
	keyBytes, err := os.ReadFile(strings.TrimSpace(keyPath))
	if err != nil {
		return nil, fmt.Errorf("zotauth: read signing key %q: %w", keyPath, err)
	}
	signer, err := NewSignerFromPEM(keyBytes, issuer, service, ttl)
	if err != nil {
		return nil, err
	}

	if certPath = strings.TrimSpace(certPath); certPath != "" {
		certBytes, readErr := os.ReadFile(certPath)
		if readErr != nil {
			return nil, fmt.Errorf("zotauth: read certificate %q: %w", certPath, readErr)
		}
		block, _ := pem.Decode(certBytes)
		if block == nil {
			return nil, fmt.Errorf("zotauth: certificate %q is not valid PEM", certPath)
		}
		cert, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			return nil, fmt.Errorf("zotauth: parse certificate %q: %w", certPath, parseErr)
		}
		certPub, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok || !signer.jwtSigner.PublicKey().Equal(certPub) {
			return nil, fmt.Errorf("zotauth: certificate %q public key does not match signing key %q", certPath, keyPath)
		}
	}

	return signer, nil
}

// KID returns the stable public-key-derived key identifier from Servora's JWT signer.
func (s *Signer) KID() string { return s.jwtSigner.KID() }

// Issuer returns the normalized token issuer URL.
func (s *Signer) Issuer() string { return s.issuer }

// Service returns the Zot Bearer service audience string.
func (s *Signer) Service() string { return s.service }

// TTL returns the configured token lifetime.
func (s *Signer) TTL() time.Duration { return s.ttl }

// Issue signs a new RS256 Bearer JWT with the given subject and OCI access scopes.
func (s *Signer) Issue(subject string, access []AccessEntry) (string, time.Time, error) {
	now := s.now().UTC()
	jti, err := corecrud.NewUUIDv7()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("zotauth: generate jti: %w", err)
	}
	if access == nil {
		access = []AccessEntry{}
	}
	claims := Claims{
		Issuer:    s.issuer,
		Subject:   subject,
		Audience:  jwt.ClaimStrings{s.service},
		ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)),
		NotBefore: jwt.NewNumericDate(now),
		IssuedAt:  jwt.NewNumericDate(now),
		ID:        jti,
		Access:    access,
	}
	signed, err := s.jwtSigner.Sign(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("zotauth: sign bearer jwt: %w", err)
	}
	return signed, now, nil
}
