package biz

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound           = errors.New("devops resource not found")
	ErrLocationNotFound   = errors.New("devops target location not found")
	ErrConnectionNotFound = errors.New("devops repo connection not found")
	ErrAlreadyExists      = errors.New("devops resource already exists")
	ErrEtagMismatch       = errors.New("devops resource etag mismatch")
	ErrConflict           = errors.New("devops resource conflict")
	ErrInUse              = errors.New("devops repo connection is still referenced by applications")
	ErrInvalidSpec        = errors.New("invalid devops resource specification")
	ErrClusterUnavailable = errors.New("devops kubernetes cluster temporarily unavailable")
)

// InvalidSpecf wraps a descriptive domain validation message around ErrInvalidSpec.
func InvalidSpecf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSpec, fmt.Sprintf(format, args...))
}
