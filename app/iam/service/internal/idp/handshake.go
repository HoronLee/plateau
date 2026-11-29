package idp

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	iamconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/conf/v1"
	oidcconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/oidc/conf/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	httphelper "github.com/zitadel/oidc/v3/pkg/http"
	"golang.org/x/oauth2"
)

const (
	IntentLogin = "login"
	IntentLink  = "link"

	cookieHashHKDFInfo         = "plateau/iam/idp/cookie-hash-v1"
	cookieEncryptHKDFInfo      = "plateau/iam/idp/cookie-encrypt-v1"
	secureHandshakeCookieName  = "__Host-iam_idp_hs"
	unsecureHandshakeCookieKey = "iam_idp_hs"
)

// HandshakePayload binds an external OAuth/OIDC redirect to the originating browser session, flow, or signed-in user.
type HandshakePayload struct {
	IdpID          string `json:"i"`
	Intent         string `json:"t"`
	FlowID         string `json:"f,omitempty"`
	UserID         string `json:"u,omitempty"`
	LoginSessionID string `json:"l,omitempty"`
	OwnerHash      string `json:"o,omitempty"`
	State          string `json:"s"`
	Nonce          string `json:"n"`
	CodeVerifier   string `json:"v"`
}

// HandshakeManager issues and consumes short-lived HKDF-encrypted handshake cookies.
type HandshakeManager struct {
	cookieName string
	cookies    *httphelper.CookieHandler
}

// NewHandshakeManager derives HKDF cookie keys from the IAM symmetric master key and configures SameSite=Lax encrypted cookies.
func NewHandshakeManager(
	config *iamconfpb.IAM,
	oidcConfig *oidcconfpb.OIDC,
	app *corepb.App,
) (*HandshakeManager, error) {
	if config == nil || oidcConfig == nil {
		return nil, fmt.Errorf("idp handshake: config is nil")
	}
	_, stepTTL, err := biz.ResolveAuthFlowTTLs(config)
	if err != nil {
		return nil, fmt.Errorf("idp handshake: %w", err)
	}
	masterKey, _, err := biz.LoadSymmetricKey(oidcConfig.GetCryptoKeyPath())
	if err != nil {
		return nil, fmt.Errorf("idp handshake: %w", err)
	}
	hashKey, err := hkdf.Key(sha256.New, masterKey[:], nil, cookieHashHKDFInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("idp handshake: derive cookie hash key: %w", err)
	}
	encryptKey, err := hkdf.Key(sha256.New, masterKey[:], nil, cookieEncryptHKDFInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("idp handshake: derive cookie encrypt key: %w", err)
	}

	externalURL := strings.TrimSpace(app.GetExternalUrl())
	parsedOrigin, err := url.Parse(externalURL)
	if err != nil || (parsedOrigin.Scheme != "http" && parsedOrigin.Scheme != "https") || parsedOrigin.Host == "" {
		return nil, fmt.Errorf("idp handshake: invalid external_url %q", externalURL)
	}

	maxAge := max(1, int(stepTTL/time.Second))
	cookieOpts := []httphelper.CookieHandlerOpt{
		httphelper.WithMaxAge(maxAge),
		httphelper.WithPath("/"),
		httphelper.WithSameSite(http.SameSiteLaxMode),
	}
	cookieName := secureHandshakeCookieName
	if strings.EqualFold(parsedOrigin.Scheme, "http") {
		cookieOpts = append(cookieOpts, httphelper.WithUnsecure())
		cookieName = unsecureHandshakeCookieKey
	}

	return &HandshakeManager{
		cookieName: cookieName,
		cookies:    httphelper.NewCookieHandler(hashKey, encryptKey, cookieOpts...),
	}, nil
}

// CookieName returns the configured handshake cookie name.
func (m *HandshakeManager) CookieName() string {
	return m.cookieName
}

// Issue populates fresh CSPRNG state, nonce, and PKCE S256 verifier into payload and writes the encrypted cookie.
func (m *HandshakeManager) Issue(w http.ResponseWriter, payload HandshakePayload) (state, nonce, codeVerifier string, err error) {
	state, _, err = biz.NewOpaqueSecret()
	if err != nil {
		return "", "", "", fmt.Errorf("idp handshake: generate state: %w", err)
	}
	nonce, _, err = biz.NewOpaqueSecret()
	if err != nil {
		return "", "", "", fmt.Errorf("idp handshake: generate nonce: %w", err)
	}
	codeVerifier = oauth2.GenerateVerifier()

	payload.State = state
	payload.Nonce = nonce
	payload.CodeVerifier = codeVerifier

	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", "", "", fmt.Errorf("idp handshake: marshal payload: %w", err)
	}
	if err := m.cookies.SetCookie(w, m.cookieName, string(encoded)); err != nil {
		return "", "", "", fmt.Errorf("idp handshake: set cookie: %w", err)
	}
	return state, nonce, codeVerifier, nil
}

// Consume verifies, decodes, and immediately deletes the one-time handshake cookie.
func (m *HandshakeManager) Consume(w http.ResponseWriter, r *http.Request) (*HandshakePayload, error) {
	raw, err := m.cookies.CheckCookie(r, m.cookieName)
	m.cookies.DeleteCookie(w, m.cookieName)
	if err != nil {
		return nil, fmt.Errorf("%w: missing, expired, or invalid handshake cookie", ErrHandshakeInvalid)
	}
	var payload HandshakePayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return nil, fmt.Errorf("%w: malformed handshake payload", ErrHandshakeInvalid)
	}
	if payload.IdpID == "" || payload.State == "" || payload.Nonce == "" || payload.CodeVerifier == "" {
		return nil, fmt.Errorf("%w: incomplete handshake payload", ErrHandshakeInvalid)
	}
	switch payload.Intent {
	case IntentLogin:
		if payload.FlowID == "" || payload.OwnerHash == "" {
			return nil, fmt.Errorf("%w: missing login flow binding in handshake", ErrHandshakeInvalid)
		}
	case IntentLink:
		if payload.UserID == "" || payload.LoginSessionID == "" {
			return nil, fmt.Errorf("%w: missing session binding in handshake", ErrHandshakeInvalid)
		}
	default:
		return nil, fmt.Errorf("%w: unsupported handshake intent", ErrHandshakeInvalid)
	}
	return &payload, nil
}
