package biz

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound               = errors.New("devops resource not found")
	ErrLocationNotFound       = errors.New("devops target location not found")
	ErrEnvNotFound            = errors.New("devops env not found")
	ErrConnNotFound           = errors.New("devops repo connection not found")
	ErrApplicationNotFound    = errors.New("devops application not found")
	ErrAlreadyExists          = errors.New("devops resource already exists")
	ErrEtagMismatch           = errors.New("devops resource etag mismatch")
	ErrConflict               = errors.New("devops resource conflict")
	ErrInUse                  = errors.New("devops resource is still referenced by applications")
	ErrInvalidSpec            = errors.New("invalid devops resource specification")
	ErrClusterUnavailable     = errors.New("devops kubernetes cluster temporarily unavailable")
	ErrGitProviderUnsupported = errors.New("git provider does not support remote directory or API discovery")
	ErrGitAuthFailed          = errors.New("git provider authentication or permission failed")
	ErrGitUpstreamUnavailable = errors.New("git provider upstream unavailable")
	ErrWebhookUnsupported     = errors.New("automatic webhook setup is not supported for this repository")
	ErrResultsUnavailable     = errors.New("tekton results archive is temporarily unavailable")
	ErrInvalidCredentials     = errors.New("invalid credentials")
	ErrIdentityUnavailable    = errors.New("identity token exchange unavailable")
	ErrAuthzUnavailable       = errors.New("authorization service temporarily unavailable")
	ErrRegistryUnavailable    = errors.New("oci registry temporarily unavailable")
)

// InvalidSpecf wraps a descriptive domain validation message around ErrInvalidSpec.
func InvalidSpecf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSpec, fmt.Sprintf(format, args...))
}

// GitUpstreamError records a failed Git provider API call together with the reason reported by the provider,
// so callers can surface actionable details such as missing token scopes.
type GitUpstreamError struct {
	Kind   error
	Status int
	Detail string
}

func (e *GitUpstreamError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("%v: upstream returned HTTP %d", e.Kind, e.Status)
	}
	return fmt.Sprintf("%v: upstream returned HTTP %d: %s", e.Kind, e.Status, e.Detail)
}

func (e *GitUpstreamError) Unwrap() error { return e.Kind }

// GitUpstreamDetail returns the provider-reported reason carried by err, or an empty string.
func GitUpstreamDetail(err error) string {
	if upstream, ok := errors.AsType[*GitUpstreamError](err); ok {
		return upstream.Detail
	}
	return ""
}
