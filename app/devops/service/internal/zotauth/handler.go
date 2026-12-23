// Package zotauth implements Zot OCI Distribution v2 Bearer token exchange backed by Identity and OpenFGA.
package zotauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	security "github.com/HoronLee/plateau/security"
	plateaujwt "github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/Servora-Kit/servora/security/loopback"
)

const (
	serviceAccountPrefix = "sa_"
	actionViewDevOps     = "can_view_devops"
	actionManageDevOps   = "can_manage_devops"
	maxTokenResponseSize = 1 << 20
)

// PermissionChecker evaluates real-time OpenFGA authorization checks for an authenticated Actor.
type PermissionChecker interface {
	Check(ctx context.Context, actor security.Actor, action, resourceType, resourceID string) (bool, error)
}

// Config configures the Zot /v2/token HTTP handler.
type Config struct {
	IdentityInternalURL string
	CloudAPIAudience    string
	HTTPClient          *http.Client
}

// Handler serves OCI Distribution GET /v2/token requests for Zot http.auth.bearer.
type Handler struct {
	signer              *Signer
	jwtAuthn            *plateaujwt.Authenticator
	authz               PermissionChecker
	identityInternalURL string
	cloudAPIAudience    string
	httpClient          *http.Client
	log                 *slog.Logger
}

// NewHandler constructs a Zot /v2/token HTTP handler.
func NewHandler(
	signer *Signer,
	jwtAuthn *plateaujwt.Authenticator,
	authz PermissionChecker,
	cfg Config,
	logger *slog.Logger,
) (*Handler, error) {
	if signer == nil {
		return nil, fmt.Errorf("zotauth: signer is nil")
	}
	if jwtAuthn == nil {
		return nil, fmt.Errorf("zotauth: jwt authenticator is nil")
	}
	if authz == nil {
		return nil, fmt.Errorf("zotauth: permission checker is nil")
	}
	identityURL := strings.TrimRight(strings.TrimSpace(cfg.IdentityInternalURL), "/")
	if identityURL == "" {
		return nil, fmt.Errorf("zotauth: identity internal URL is required")
	}
	audience := strings.TrimSpace(cfg.CloudAPIAudience)
	if audience == "" {
		return nil, fmt.Errorf("zotauth: cloud API audience is required")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = loopback.NewHTTPClient(5 * time.Second)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		signer:              signer,
		jwtAuthn:            jwtAuthn,
		authz:               authz,
		identityInternalURL: identityURL,
		cloudAPIAudience:    audience,
		httpClient:          client,
		log:                 logger.With("scope", "devops/zotauth"),
	}, nil
}

type tokenResponse struct {
	Token       string `json:"token"`
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	IssuedAt    string `json:"issued_at"`
}

type ociErrorResponse struct {
	Errors []ociErrorItem `json:"errors"`
}

type ociErrorItem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type oauthTokenReply struct {
	AccessToken string `json:"access_token"`
}

var (
	errInvalidCredentials = errors.New("zotauth: invalid credentials")
	errIdentityUpstream   = errors.New("zotauth: identity token exchange unavailable")
)

// ServeHTTP authenticates Basic credentials, evaluates requested OCI scopes against OpenFGA, and issues a short-lived Bearer JWT.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOCIError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "method not allowed")
		return
	}

	username, password, ok := r.BasicAuth()
	username = strings.TrimSpace(username)
	if !ok || username == "" || password == "" {
		h.writeUnauthorized(w, "authentication required")
		return
	}

	actor, err := h.authenticate(r.Context(), username, password)
	if err != nil {
		if errors.Is(err, errIdentityUpstream) {
			h.log.Error("identity token exchange failed", "err", err)
			writeOCIError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "identity service temporarily unavailable")
			return
		}
		h.writeUnauthorized(w, "invalid credentials")
		return
	}

	access, err := h.authorizeScopes(r.Context(), actor, r.URL.Query()["scope"])
	if err != nil {
		h.log.Error("openfga scope check failed", "actor_type", actor.Type, "actor_id", actor.ID, "err", err)
		writeOCIError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "authorization service temporarily unavailable")
		return
	}

	subject := formatActorSubject(actor)
	signed, issuedAt, err := h.signer.Issue(subject, access)
	if err != nil {
		h.log.Error("sign zot bearer token failed", "subject", subject, "err", err)
		writeOCIError(w, http.StatusInternalServerError, "UNKNOWN", "failed to issue registry token")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(tokenResponse{
		Token:       signed,
		AccessToken: signed,
		ExpiresIn:   int(h.signer.TTL().Seconds()),
		IssuedAt:    issuedAt.Format(time.RFC3339),
	})
}

func (h *Handler) authenticate(ctx context.Context, username, password string) (security.Actor, error) {
	accessToken := password
	if strings.HasPrefix(username, serviceAccountPrefix) {
		exchanged, err := h.exchangeServiceAccountToken(ctx, username, password)
		if err != nil {
			return security.Actor{}, err
		}
		accessToken = exchanged
	}

	actor, err := plateaujwt.AuthenticateFor[plateaujwt.TenantClaims](ctx, h.jwtAuthn, "Bearer "+accessToken)
	if err != nil {
		return security.Actor{}, fmt.Errorf("%w: %v", errInvalidCredentials, err)
	}
	return actor, nil
}

func (h *Handler) exchangeServiceAccountToken(ctx context.Context, clientID, clientSecret string) (string, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("resource", h.cloudAPIAudience)

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		h.identityInternalURL+"/oauth/token",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errIdentityUpstream, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(clientID, clientSecret)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errIdentityUpstream, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseSize))
	if err != nil {
		return "", fmt.Errorf("%w: %v", errIdentityUpstream, err)
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", errInvalidCredentials
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: identity returned status %d", errIdentityUpstream, resp.StatusCode)
	}

	var parsed oauthTokenReply
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.AccessToken) == "" {
		return "", fmt.Errorf("%w: malformed oauth token payload", errIdentityUpstream)
	}
	return parsed.AccessToken, nil
}

func (h *Handler) authorizeScopes(ctx context.Context, actor security.Actor, rawScopes []string) ([]AccessEntry, error) {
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
		allowed, err := h.authz.Check(ctx, actor, action, "project", projectID)
		if err != nil {
			return false, err
		}
		cache[key] = allowed
		return allowed, nil
	}

	entries := make([]AccessEntry, 0, len(rawScopes))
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
				entries = append(entries, AccessEntry{
					Type:    scopeType,
					Name:    repoName,
					Actions: []string{},
				})
				continue
			}

			projectID, valid := extractProjectIDFromRepo(repoName)
			if !valid {
				entries = append(entries, AccessEntry{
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

			entries = append(entries, AccessEntry{
				Type:    scopeType,
				Name:    repoName,
				Actions: granted,
			})
		}
	}
	return entries, nil
}

func (h *Handler) writeUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/v2/token",service="%s"`, h.signer.Issuer(), h.signer.Service()))
	writeOCIError(w, http.StatusUnauthorized, "UNAUTHORIZED", msg)
}

func writeOCIError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ociErrorResponse{
		Errors: []ociErrorItem{{Code: code, Message: message}},
	})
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
