package biz

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound           = errors.New("cloudrun service not found")
	ErrLocationNotFound   = errors.New("cloudrun location not found")
	ErrRevisionNotFound   = errors.New("cloudrun revision not found")
	ErrAlreadyExists      = errors.New("cloudrun service already exists")
	ErrEtagMismatch       = errors.New("cloudrun service etag mismatch")
	ErrConflict           = errors.New("cloudrun resource conflict")
	ErrInvalidSpec        = errors.New("invalid cloudrun service specification")
	ErrQuotaExceeded      = errors.New("cloudrun cluster resource quota exceeded")
	ErrClusterUnavailable = errors.New("regional kubernetes cluster temporarily unavailable")
	ErrLogUnavailable     = errors.New("application log storage temporarily unavailable")
)

// InvalidSpecf wraps a descriptive domain specification validation error around ErrInvalidSpec.
func InvalidSpecf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSpec, fmt.Sprintf(format, args...))
}
