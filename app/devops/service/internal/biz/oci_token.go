package biz

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	security "github.com/HoronLee/plateau/security"
	plateaujwt "github.com/HoronLee/plateau/security/authn/jwt"
	corecrud "github.com/Servora-Kit/servora/crud"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
	"github.com/golang-jwt/jwt/v5"
)

const (
	minOCIRSAKeyBits     = 2048
	serviceAccountPrefix = "sa_"
	actionViewDevOps     = "can_view_devops"
	actionManageDevOps   = "can_manage_devops"
	internalReadSubject  = "service:devops"
	internalReadTokenTTL = 60 * time.Second
)

// OCIAccessEntry encodes one OCI Distribution v2 Bearer token authorization scope.
type OCIAccessEntry struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	Actions []string `json:"actions"`
}

// OCITokenClaims represents the RS256 Bearer JWT payload consumed by Zot http.auth.bearer.
type OCITokenClaims struct {
	jwt.RegisteredClaims
	Access []OCIAccessEntry `json:"access"`
}

// OCITokenSigner signs short-lived OCI Distribution v2 Bearer JWTs backed by Servora's shared RSA JWT Signer.
type OCITokenSigner struct {
	jwtSigner *securityjwt.Signer
	issuer    string
	service   string
	ttl       time.Duration
	now       func() time.Time
}

// NewOCITokenSigner loads the dedicated Zot token RSA keypair configured in Devops config.
func NewOCITokenSigner(cfg *conf.Devops) (*OCITokenSigner, error) {
	normCfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	zotCfg := normCfg.GetZotToken()
	return LoadOCITokenSignerFromFiles(
		zotCfg.GetSigningKeyPath(),
		zotCfg.GetCertPath(),
		normCfg.GetRegistryPublicUrl(),
		zotCfg.GetService(),
		time.Duration(zotCfg.GetTtlSeconds())*time.Second,
	)
}

// NewOCITokenSignerFromPEM constructs an OCITokenSigner from an RSA (>=2048-bit) PKCS#1 or PKCS#8 private key PEM.
func NewOCITokenSignerFromPEM(keyPEM []byte, issuer, service string, ttl time.Duration) (*OCITokenSigner, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	service = strings.TrimSpace(service)
	if issuer == "" || service == "" {
		return nil, fmt.Errorf("oci token signer: issuer and service are required")
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	jwtSigner, err := securityjwt.NewSigner(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("oci token signer: load rsa signing key: %w", err)
	}
	pub := jwtSigner.PublicKey()
	if pub == nil || pub.N.BitLen() < minOCIRSAKeyBits {
		return nil, fmt.Errorf("oci token signer: RSA signing key must be at least %d bits", minOCIRSAKeyBits)
	}
	return &OCITokenSigner{
		jwtSigner: jwtSigner,
		issuer:    issuer,
		service:   service,
		ttl:       ttl,
		now:       func() time.Time { return time.Now().UTC() },
	}, nil
}

// LoadOCITokenSignerFromFiles loads an RSA (>=2048-bit) private key PEM and verifies it matches the paired X.509 certificate PEM when certPath is provided.
func LoadOCITokenSignerFromFiles(keyPath, certPath, issuer, service string, ttl time.Duration) (*OCITokenSigner, error) {
	keyBytes, err := os.ReadFile(strings.TrimSpace(keyPath))
	if err != nil {
		return nil, fmt.Errorf("oci token signer: read signing key %q: %w", keyPath, err)
	}
	signer, err := NewOCITokenSignerFromPEM(keyBytes, issuer, service, ttl)
	if err != nil {
		return nil, err
	}

	if certPath = strings.TrimSpace(certPath); certPath != "" {
		certBytes, readErr := os.ReadFile(certPath)
		if readErr != nil {
			return nil, fmt.Errorf("oci token signer: read certificate %q: %w", certPath, readErr)
		}
		block, _ := pem.Decode(certBytes)
		if block == nil {
			return nil, fmt.Errorf("oci token signer: certificate %q is not valid PEM", certPath)
		}
		cert, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			return nil, fmt.Errorf("oci token signer: parse certificate %q: %w", certPath, parseErr)
		}
		certPub, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok || !signer.jwtSigner.PublicKey().Equal(certPub) {
			return nil, fmt.Errorf("oci token signer: certificate %q public key does not match signing key %q", certPath, keyPath)
		}
	}

	return signer, nil
}

// KID returns the stable public-key-derived key identifier from Servora's JWT signer.
func (s *OCITokenSigner) KID() string { return s.jwtSigner.KID() }

// Issuer returns the normalized token issuer URL.
func (s *OCITokenSigner) Issuer() string { return s.issuer }

// Service returns the Zot Bearer service audience string.
func (s *OCITokenSigner) Service() string { return s.service }

// TTL returns the configured token lifetime.
func (s *OCITokenSigner) TTL() time.Duration { return s.ttl }

// Issue signs a new RS256 Bearer JWT with the given subject and OCI access scopes.
func (s *OCITokenSigner) Issue(subject string, access []OCIAccessEntry) (string, time.Time, error) {
	return s.issueWithTTL(subject, access, s.ttl)
}

// IssueInternalReadToken signs a 60-second read-only Bearer JWT for devops-service internal queries to Zot.
// It strictly restricts repository actions to "pull" and registry catalog action to "*", never granting push or delete.
func (s *OCITokenSigner) IssueInternalReadToken(access []OCIAccessEntry) (string, error) {
	sanitized := make([]OCIAccessEntry, 0, len(access))
	for _, entry := range access {
		var allowed []string
		switch entry.Type {
		case "repository":
			if slices.Contains(entry.Actions, "pull") {
				allowed = []string{"pull"}
			}
		case "registry":
			if entry.Name == "catalog" && slices.Contains(entry.Actions, "*") {
				allowed = []string{"*"}
			}
		}
		if len(allowed) > 0 {
			sanitized = append(sanitized, OCIAccessEntry{
				Type:    entry.Type,
				Name:    entry.Name,
				Actions: allowed,
			})
		}
	}
	token, _, err := s.issueWithTTL(internalReadSubject, sanitized, internalReadTokenTTL)
	return token, err
}

func (s *OCITokenSigner) issueWithTTL(subject string, access []OCIAccessEntry, ttl time.Duration) (string, time.Time, error) {
	now := s.now().UTC()
	jti, err := corecrud.NewUUIDv7()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("oci token signer: generate jti: %w", err)
	}
	if access == nil {
		access = []OCIAccessEntry{}
	}
	claims := OCITokenClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			Subject:   subject,
			Audience:  jwt.ClaimStrings{s.service},
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			NotBefore: jwt.NewNumericDate(now),
			IssuedAt:  jwt.NewNumericDate(now),
			ID:        jti,
		},
		Access: access,
	}
	signed, err := s.jwtSigner.Sign(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("oci token signer: sign bearer jwt: %w", err)
	}
	return signed, now, nil
}

// PermissionChecker evaluates real-time OpenFGA authorization checks for an authenticated Actor.
type PermissionChecker interface {
	Check(ctx context.Context, actor security.Actor, action, resourceType, resourceID string) (bool, error)
}

// IdentityTokenExchanger exchanges service account client_credentials against Identity /oauth/token.
type IdentityTokenExchanger interface {
	ExchangeServiceAccountToken(ctx context.Context, clientID, clientSecret string) (string, error)
}

// OCITokenResult holds a freshly issued OCI Distribution v2 Bearer token.
type OCITokenResult struct {
	Token     string
	ExpiresIn int
	IssuedAt  time.Time
}

// OCITokenUsecase authenticates Basic registry credentials, evaluates OpenFGA scopes, and signs short-lived Bearer JWTs.
type OCITokenUsecase struct {
	signer    *OCITokenSigner
	jwtAuthn  *plateaujwt.Authenticator
	authz     PermissionChecker
	exchanger IdentityTokenExchanger
	log       *slog.Logger
}

// NewOCITokenUsecase constructs OCITokenUsecase.
func NewOCITokenUsecase(
	signer *OCITokenSigner,
	jwtAuthn *plateaujwt.Authenticator,
	authz PermissionChecker,
	exchanger IdentityTokenExchanger,
	logger *slog.Logger,
) (*OCITokenUsecase, error) {
	if signer == nil {
		return nil, fmt.Errorf("devops oci token usecase: signer is nil")
	}
	if jwtAuthn == nil {
		return nil, fmt.Errorf("devops oci token usecase: jwt authenticator is nil")
	}
	if authz == nil {
		return nil, fmt.Errorf("devops oci token usecase: permission checker is nil")
	}
	if exchanger == nil {
		return nil, fmt.Errorf("devops oci token usecase: identity token exchanger is nil")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &OCITokenUsecase{
		signer:    signer,
		jwtAuthn:  jwtAuthn,
		authz:     authz,
		exchanger: exchanger,
		log:       logger.With("scope", "devops/biz/oci_token"),
	}, nil
}

// ChallengeHeader returns the WWW-Authenticate Bearer challenge header for unauthenticated /v2/token requests.
func (uc *OCITokenUsecase) ChallengeHeader() string {
	return fmt.Sprintf(`Bearer realm="%s/v2/token",service="%s"`, uc.signer.Issuer(), uc.signer.Service())
}

// ExchangeBearerToken authenticates Basic credentials and signs an OCI Bearer JWT scoped by live OpenFGA checks.
func (uc *OCITokenUsecase) ExchangeBearerToken(
	ctx context.Context,
	username, password string,
	rawScopes []string,
) (*OCITokenResult, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}

	actor, err := uc.authenticate(ctx, username, password)
	if err != nil {
		return nil, err
	}

	access, err := uc.authorizeScopes(ctx, actor, rawScopes)
	if err != nil {
		uc.log.Error("openfga scope check failed", "actor_type", actor.Type, "actor_id", actor.ID, "err", err)
		return nil, fmt.Errorf("%w: %v", ErrAuthzUnavailable, err)
	}

	subject := formatActorSubject(actor)
	signed, issuedAt, err := uc.signer.Issue(subject, access)
	if err != nil {
		uc.log.Error("sign zot bearer token failed", "subject", subject, "err", err)
		return nil, err
	}

	return &OCITokenResult{
		Token:     signed,
		ExpiresIn: int(uc.signer.TTL().Seconds()),
		IssuedAt:  issuedAt,
	}, nil
}

func (uc *OCITokenUsecase) authenticate(ctx context.Context, username, password string) (security.Actor, error) {
	accessToken := password
	if strings.HasPrefix(username, serviceAccountPrefix) {
		exchanged, err := uc.exchanger.ExchangeServiceAccountToken(ctx, username, password)
		if err != nil {
			return security.Actor{}, err
		}
		accessToken = exchanged
	}

	actor, err := plateaujwt.AuthenticateFor[plateaujwt.TenantClaims](ctx, uc.jwtAuthn, "Bearer "+accessToken)
	if err != nil {
		return security.Actor{}, fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}
	return actor, nil
}

func (uc *OCITokenUsecase) authorizeScopes(ctx context.Context, actor security.Actor, rawScopes []string) ([]OCIAccessEntry, error) {
	type checkKey struct {
		projectID string
		action    string
	}
	cache := make(map[checkKey]bool)
	checkProject := func(projectID, action string) (bool, error) {
		key := checkKey{projectID: projectID, action: action}
		if allowed, ok := cache[key]; ok {
			return allowed, nil
		}
		allowed, err := uc.authz.Check(ctx, actor, action, "project", projectID)
		if err != nil {
			return false, err
		}
		cache[key] = allowed
		return allowed, nil
	}

	entries := make([]OCIAccessEntry, 0, len(rawScopes))
	for _, rawParam := range rawScopes {
		for token := range strings.FieldsSeq(rawParam) {
			parts := strings.Split(token, ":")
			if len(parts) != 3 {
				continue
			}
			scopeType := strings.TrimSpace(parts[0])
			repoName := strings.TrimSpace(parts[1])
			requestedActions := parseRequestedActions(parts[2])

			if scopeType != "repository" {
				entries = append(entries, OCIAccessEntry{
					Type:    scopeType,
					Name:    repoName,
					Actions: []string{},
				})
				continue
			}

			projectID, valid := extractProjectIDFromRepo(repoName)
			if !valid {
				entries = append(entries, OCIAccessEntry{
					Type:    scopeType,
					Name:    repoName,
					Actions: []string{},
				})
				continue
			}

			granted := make([]string, 0, len(requestedActions))
			addAction := func(a string) {
				if !slices.Contains(granted, a) {
					granted = append(granted, a)
				}
			}

			for _, act := range requestedActions {
				switch act {
				case "pull":
					allowed, err := checkProject(projectID, actionViewDevOps)
					if err != nil {
						return nil, err
					}
					if allowed {
						addAction("pull")
					}
				case "push", "delete":
					allowed, err := checkProject(projectID, actionManageDevOps)
					if err != nil {
						return nil, err
					}
					if allowed {
						addAction(act)
					}
				case "*":
					manageAllowed, err := checkProject(projectID, actionManageDevOps)
					if err != nil {
						return nil, err
					}
					if manageAllowed {
						addAction("pull")
						addAction("push")
						addAction("delete")
						continue
					}
					viewAllowed, err := checkProject(projectID, actionViewDevOps)
					if err != nil {
						return nil, err
					}
					if viewAllowed {
						addAction("pull")
					}
				}
			}

			entries = append(entries, OCIAccessEntry{
				Type:    scopeType,
				Name:    repoName,
				Actions: granted,
			})
		}
	}
	return entries, nil
}

func parseRequestedActions(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func extractProjectIDFromRepo(repoName string) (string, bool) {
	if repoName == "" || strings.HasPrefix(repoName, "/") || strings.HasSuffix(repoName, "/") {
		return "", false
	}
	segments := strings.Split(repoName, "/")
	if len(segments) < 2 {
		return "", false
	}
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	projectID := segments[0]
	if strings.ContainsAny(projectID, ":# \t\r\n") {
		return "", false
	}
	return projectID, true
}

func formatActorSubject(actor security.Actor) string {
	switch actor.Type {
	case security.ActorTypeServiceAccount:
		return "service_account:" + actor.ID
	default:
		return "user:" + actor.ID
	}
}
