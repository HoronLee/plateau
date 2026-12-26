package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
)

// OCITokenService serves OCI Distribution GET /v2/token requests for Zot http.auth.bearer.
type OCITokenService struct {
	uc  *biz.OCITokenUsecase
	log *slog.Logger
}

// NewOCITokenService constructs the HTTP protocol adapter for Zot GET /v2/token.
func NewOCITokenService(uc *biz.OCITokenUsecase, logger *slog.Logger) (*OCITokenService, error) {
	if uc == nil {
		return nil, fmt.Errorf("devops oci token service: usecase is nil")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &OCITokenService{
		uc:  uc,
		log: logger.With("scope", "devops/service/oci_token"),
	}, nil
}

type ociTokenResponse struct {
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

// ServeHTTP authenticates Basic credentials, evaluates requested OCI scopes, and responds with a short-lived Bearer JWT.
func (s *OCITokenService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOCIError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "method not allowed")
		return
	}

	username, password, ok := r.BasicAuth()
	username = strings.TrimSpace(username)
	if !ok || username == "" || password == "" {
		s.writeUnauthorized(w, "authentication required")
		return
	}

	result, err := s.uc.ExchangeBearerToken(r.Context(), username, password, r.URL.Query()["scope"])
	if err != nil {
		switch {
		case errors.Is(err, biz.ErrInvalidCredentials):
			s.writeUnauthorized(w, "invalid credentials")
		case errors.Is(err, biz.ErrIdentityUnavailable):
			s.log.Error("identity token exchange failed", "err", err)
			writeOCIError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "identity service temporarily unavailable")
		case errors.Is(err, biz.ErrAuthzUnavailable):
			s.log.Error("authorization check failed", "err", err)
			writeOCIError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "authorization service temporarily unavailable")
		default:
			s.log.Error("issue registry bearer token failed", "err", err)
			writeOCIError(w, http.StatusInternalServerError, "UNKNOWN", "failed to issue registry token")
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(ociTokenResponse{
		Token:       result.Token,
		AccessToken: result.Token,
		ExpiresIn:   result.ExpiresIn,
		IssuedAt:    result.IssuedAt.Format(time.RFC3339),
	})
}

func (s *OCITokenService) writeUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", s.uc.ChallengeHeader())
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
