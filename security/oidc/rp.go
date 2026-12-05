package oidc

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	oidcv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/zitadel/oidc/v3/pkg/client/rp"
	httphelper "github.com/zitadel/oidc/v3/pkg/http"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/proto"
)

const (
	minCookieSecretBytes = 32
	hkdfHashInfo         = "plateau/security/oidc/cookie-hash-v1"
	hkdfEncryptInfo      = "plateau/security/oidc/cookie-encrypt-v1"
)

type nonceContextKey struct{}

func withNonce(ctx context.Context, nonce string) context.Context {
	return context.WithValue(ctx, nonceContextKey{}, nonce)
}

func nonceFromContext(ctx context.Context) string {
	val, _ := ctx.Value(nonceContextKey{}).(string)
	return val
}

type handshakeState struct {
	State        string `json:"s"`
	Nonce        string `json:"n"`
	CodeVerifier string `json:"v"`
	ReturnTo     string `json:"r"`
}

// RelyingParty manages browser OAuth 2.1 / OIDC Authorization Code + PKCE S256
// login handshakes using short-lived HKDF-encrypted cookies and fail-fast OIDC discovery.
type RelyingParty struct {
	issuer     string
	scopes     []string
	cookieName string
	cookies    *httphelper.CookieHandler
	rp         rp.RelyingParty
}

// NewRelyingParty validates OIDC RP configuration, derives independent HMAC and AES-256
// cookie keys via HKDF, and performs eager OIDC discovery against the configured issuer.
func NewRelyingParty(ctx context.Context, config *oidcv1.OIDCClient, opts ...Option) (*RelyingParty, error) {
	if config == nil {
		return nil, fmt.Errorf("oidc: config is nil")
	}
	cfg := proto.Clone(config).(*oidcv1.OIDCClient)
	if err := cfg.Apply(); err != nil {
		return nil, fmt.Errorf("oidc: config: %w", err)
	}

	issuerURL, err := parseEndpointURL(cfg.GetIssuer())
	if err != nil {
		return nil, fmt.Errorf("oidc: invalid issuer: %w", err)
	}
	internalURL, err := parseOptionalEndpointURL(cfg.GetInternalUrl())
	if err != nil {
		return nil, fmt.Errorf("oidc: %w", err)
	}
	redirectURL, err := parseEndpointURL(cfg.GetRedirectUri())
	if err != nil {
		return nil, fmt.Errorf("oidc: invalid redirect_uri: %w", err)
	}
	if len(cfg.GetCookieSecret()) < minCookieSecretBytes {
		return nil, fmt.Errorf("oidc: cookie_secret must be at least %d bytes", minCookieSecretBytes)
	}
	if err := cfg.GetHttpTimeout().CheckValid(); err != nil || cfg.GetHttpTimeout().AsDuration() <= 0 {
		return nil, fmt.Errorf("oidc: http_timeout must be a positive duration")
	}
	if err := cfg.GetHandshakeTtl().CheckValid(); err != nil || cfg.GetHandshakeTtl().AsDuration() < time.Second {
		return nil, fmt.Errorf("oidc: handshake_ttl must be at least 1s")
	}
	handshakeMaxAge := int(cfg.GetHandshakeTtl().AsDuration() / time.Second)

	hashKey, err := hkdf.Key(sha256.New, []byte(cfg.GetCookieSecret()), nil, hkdfHashInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("oidc: derive cookie hash key: %w", err)
	}
	encryptKey, err := hkdf.Key(sha256.New, []byte(cfg.GetCookieSecret()), nil, hkdfEncryptInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("oidc: derive cookie encrypt key: %w", err)
	}

	cookieOpts := []httphelper.CookieHandlerOpt{
		httphelper.WithMaxAge(handshakeMaxAge),
		httphelper.WithPath("/"),
		httphelper.WithSameSite(http.SameSiteLaxMode),
	}
	baseName := sanitizeCookieToken(cfg.GetClientId()) + "_oidc_handshake"
	cookieName := "__Host-" + baseName
	if strings.EqualFold(redirectURL.Scheme, "http") {
		cookieOpts = append(cookieOpts, httphelper.WithUnsecure())
		cookieName = baseName
	}

	scopes := slices.Clone(cfg.GetScopes())
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeEmail}
	} else if !slices.Contains(scopes, oidc.ScopeOpenID) {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}

	var o options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	timeout := cfg.GetHttpTimeout().AsDuration()
	httpClient := resolveHTTPClient(o.httpClient, timeout, issuerURL, internalURL)

	issuer := strings.TrimRight(issuerURL.String(), "/")
	discCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	discovered, err := rp.NewRelyingPartyOIDC(
		discCtx,
		issuer,
		cfg.GetClientId(),
		cfg.GetClientSecret(),
		redirectURL.String(),
		scopes,
		rp.WithHTTPClient(httpClient),
		rp.WithAuthStyle(oauth2.AuthStyleInHeader),
		rp.WithSigningAlgsFromDiscovery(),
		rp.WithVerifierOpts(rp.WithNonce(nonceFromContext)),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: discovery failed: %w", ErrProviderUnavailable, err)
	}

	return &RelyingParty{
		issuer:     issuer,
		scopes:     scopes,
		cookieName: cookieName,
		cookies:    httphelper.NewCookieHandler(hashKey, encryptKey, cookieOpts...),
		rp:         discovered,
	}, nil
}

// BeginLogin writes an encrypted handshake cookie containing
// {state, nonce, code_verifier, return_to} and issues a 302 redirect to the OP.
func (p *RelyingParty) BeginLogin(w http.ResponseWriter, r *http.Request, defaultReturnTo string) error {
	if r == nil || w == nil {
		return fmt.Errorf("oidc: request and response writer are required")
	}
	w.Header().Set("Cache-Control", "no-store")

	fallback := sanitizeReturnTo(defaultReturnTo, "/")
	returnTo := sanitizeReturnTo(r.URL.Query().Get("return_to"), fallback)

	state, err := randomURLToken(32)
	if err != nil {
		return fmt.Errorf("oidc: generate state: %w", err)
	}
	nonce, err := randomURLToken(32)
	if err != nil {
		return fmt.Errorf("oidc: generate nonce: %w", err)
	}
	codeVerifier, err := randomURLToken(32)
	if err != nil {
		return fmt.Errorf("oidc: generate code_verifier: %w", err)
	}

	encoded, err := json.Marshal(handshakeState{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: codeVerifier,
		ReturnTo:     returnTo,
	})
	if err != nil {
		return fmt.Errorf("oidc: marshal handshake state: %w", err)
	}
	if err := p.cookies.SetCookie(w, p.cookieName, string(encoded)); err != nil {
		return fmt.Errorf("oidc: set handshake cookie: %w", err)
	}

	authURL := rp.AuthURL(
		state,
		p.rp,
		rp.WithCodeChallenge(oidc.NewSHACodeChallenge(codeVerifier)),
		func() []oauth2.AuthCodeOption {
			return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("nonce", nonce)}
		},
	)
	http.Redirect(w, r, authURL, http.StatusFound)
	return nil
}

// CompleteLogin consumes and deletes the one-time handshake cookie, validates
// state and RFC 9207 iss, maps verified access_denied responses, exchanges the
// authorization code with PKCE S256, verifies ID token claims, and returns the
// verified Identity User snapshot.
func (p *RelyingParty) CompleteLogin(w http.ResponseWriter, r *http.Request) (*identityv1.User, string, error) {
	if r == nil || w == nil {
		return nil, "", fmt.Errorf("oidc: request and response writer are required")
	}
	w.Header().Set("Cache-Control", "no-store")

	rawCookie, cookieErr := p.cookies.CheckCookie(r, p.cookieName)
	p.cookies.DeleteCookie(w, p.cookieName)
	if cookieErr != nil {
		return nil, "", fmt.Errorf("%w: missing, expired, or invalid handshake cookie", ErrHandshakeInvalid)
	}

	var hs handshakeState
	if err := json.Unmarshal([]byte(rawCookie), &hs); err != nil || hs.State == "" || hs.Nonce == "" || hs.CodeVerifier == "" {
		return nil, "", fmt.Errorf("%w: malformed handshake payload", ErrHandshakeInvalid)
	}

	query := r.URL.Query()
	stateValues := query["state"]
	if len(stateValues) != 1 || subtle.ConstantTimeCompare([]byte(stateValues[0]), []byte(hs.State)) != 1 {
		return nil, "", fmt.Errorf("%w: state mismatch", ErrHandshakeInvalid)
	}
	issValues := query["iss"]
	if len(issValues) != 1 || subtle.ConstantTimeCompare([]byte(issValues[0]), []byte(p.issuer)) != 1 {
		return nil, "", fmt.Errorf("%w: missing or mismatched authorization response iss", ErrHandshakeInvalid)
	}
	if errParam := query.Get("error"); errParam != "" {
		if errParam == string(oidc.AccessDenied) {
			return nil, "", fmt.Errorf("%w: upstream authorization cancelled", ErrAccessDenied)
		}
		return nil, "", fmt.Errorf("%w: upstream returned authorization error", ErrHandshakeInvalid)
	}

	codeValues := query["code"]
	if len(codeValues) != 1 || codeValues[0] == "" {
		return nil, "", fmt.Errorf("%w: missing authorization code", ErrHandshakeInvalid)
	}
	code := codeValues[0]

	ctx := withNonce(r.Context(), hs.Nonce)
	tokens, err := rp.CodeExchange[*oidc.IDTokenClaims](ctx, code, p.rp, rp.WithCodeVerifier(hs.CodeVerifier))
	if err != nil {
		if ctxErr := r.Context().Err(); ctxErr != nil {
			return nil, "", ctxErr
		}
		return nil, "", classifyExchangeError(err)
	}
	if tokens == nil || tokens.IDTokenClaims == nil {
		return nil, "", fmt.Errorf("%w: missing verified id_token claims", ErrHandshakeInvalid)
	}

	idClaims := tokens.IDTokenClaims
	subject := idClaims.GetSubject()
	if subject == "" || subtle.ConstantTimeCompare([]byte(idClaims.GetNonce()), []byte(hs.Nonce)) != 1 {
		return nil, "", fmt.Errorf("%w: invalid subject or nonce claim", ErrHandshakeInvalid)
	}

	email := idClaims.Email
	emailVerified := bool(idClaims.EmailVerified)
	name := idClaims.Name
	givenName := idClaims.GivenName
	familyName := idClaims.FamilyName
	nickname := idClaims.Nickname
	preferredUsername := idClaims.PreferredUsername
	picture := idClaims.Picture
	var locale string
	if idClaims.Locale != nil && !idClaims.Locale.Tag().IsRoot() {
		locale = idClaims.Locale.String()
	}

	needsUserinfo := (slices.Contains(p.scopes, oidc.ScopeEmail) && email == "") ||
		(slices.Contains(p.scopes, oidc.ScopeProfile) &&
			name == "" &&
			givenName == "" &&
			familyName == "" &&
			nickname == "" &&
			preferredUsername == "" &&
			picture == "" &&
			locale == "")
	if needsUserinfo && p.rp.UserinfoEndpoint() != "" && tokens.AccessToken != "" {
		tokenType := tokens.TokenType
		if tokenType == "" {
			tokenType = oidc.BearerToken
		}
		info, err := rp.Userinfo[*oidc.UserInfo](r.Context(), tokens.AccessToken, tokenType, subject, p.rp)
		if err != nil {
			if ctxErr := r.Context().Err(); ctxErr != nil {
				return nil, "", ctxErr
			}
			if errors.Is(err, rp.ErrUserInfoSubNotMatching) {
				return nil, "", fmt.Errorf("%w: userinfo subject mismatch", ErrHandshakeInvalid)
			}
			return nil, "", classifyExchangeError(err)
		}
		if info != nil {
			if email == "" {
				email = info.Email
				emailVerified = bool(info.EmailVerified)
			}
			if name == "" {
				name = info.Name
			}
			if givenName == "" {
				givenName = info.GivenName
			}
			if familyName == "" {
				familyName = info.FamilyName
			}
			if nickname == "" {
				nickname = info.Nickname
			}
			if preferredUsername == "" {
				preferredUsername = info.PreferredUsername
			}
			if picture == "" {
				picture = info.Picture
			}
			if locale == "" && info.Locale != nil && !info.Locale.Tag().IsRoot() {
				locale = info.Locale.String()
			}
		}
	}

	u := &identityv1.User{
		Name:          "users/" + subject,
		UserId:        subject,
		EmailVerified: emailVerified,
	}
	if email != "" {
		u.Email = new(email)
	}
	var profile identityv1.UserProfile
	hasProfile := false
	if name != "" {
		profile.Name = new(name)
		hasProfile = true
	}
	if givenName != "" {
		profile.GivenName = new(givenName)
		hasProfile = true
	}
	if familyName != "" {
		profile.FamilyName = new(familyName)
		hasProfile = true
	}
	if nickname != "" {
		profile.Nickname = new(nickname)
		hasProfile = true
	}
	if preferredUsername != "" {
		profile.PreferredUsername = new(preferredUsername)
		hasProfile = true
	}
	if picture != "" {
		profile.Picture = new(picture)
		hasProfile = true
	}
	if locale != "" {
		profile.Locale = new(locale)
		hasProfile = true
	}
	if hasProfile {
		u.Profile = &profile
	}

	return u, sanitizeReturnTo(hs.ReturnTo, "/"), nil
}

func classifyExchangeError(err error) error {
	if retrieveErr, ok := errors.AsType[*oauth2.RetrieveError](err); ok && retrieveErr != nil && retrieveErr.Response != nil && retrieveErr.Response.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("%w: upstream token endpoint returned %d", ErrProviderUnavailable, retrieveErr.Response.StatusCode)
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("%w: upstream provider request failed", ErrProviderUnavailable)
	}
	return fmt.Errorf("%w: code exchange or token verification failed", ErrHandshakeInvalid)
}

func parseEndpointURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("empty URL")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("scheme must be http or https")
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("URL must not contain userinfo, query, or fragment")
	}
	return u, nil
}

func sanitizeReturnTo(candidate, fallback string) string {
	if isSafeRelativePath(candidate) {
		return candidate
	}
	if isSafeRelativePath(fallback) {
		return fallback
	}
	return "/"
}

func isSafeRelativePath(value string) bool {
	if value == "" || value[0] != '/' {
		return false
	}
	if strings.HasPrefix(value, "//") || strings.HasPrefix(value, `/\`) {
		return false
	}
	for i := range len(value) {
		ch := value[i]
		if ch < 0x20 || ch == 0x7f || ch == '\\' {
			return false
		}
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return false
	}
	return true
}

func sanitizeCookieToken(raw string) string {
	var b strings.Builder
	for i := range len(raw) {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
