package idp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"golang.org/x/oauth2"
)

// ErrHandshakeInvalid indicates a malformed, mismatched, or rejected upstream authorization handshake.
var ErrHandshakeInvalid = errors.New("external identity provider handshake is invalid")

// Adapter defines the non-generic runtime contract for heterogeneous external identity providers.
type Adapter interface {
	AuthURL(state, nonce, codeVerifier string) string
	Exchange(ctx context.Context, code, nonce, codeVerifier string) (*biz.ExternalIdentity, error)
}

func classifyUpstreamError(err error) error {
	if retrieveErr, ok := errors.AsType[*oauth2.RetrieveError](err); ok && retrieveErr != nil && retrieveErr.Response != nil && retrieveErr.Response.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("%w: upstream token endpoint returned %d", biz.ErrIdpUnavailable, retrieveErr.Response.StatusCode)
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return fmt.Errorf("%w: upstream provider request failed", biz.ErrIdpUnavailable)
	}
	return fmt.Errorf("%w: %w", ErrHandshakeInvalid, err)
}
