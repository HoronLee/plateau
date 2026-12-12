package biz

import (
	"time"

	corecrud "github.com/Servora-Kit/servora/crud"
)

const (
	MinPasswordBytes = 8
	MaxPasswordBytes = 128
)

// NewUserID returns a time-ordered UUIDv7 identity that callers cannot supply or reuse.
func NewUserID() (string, error) {
	return corecrud.NewUUIDv7()
}

// ValidatePassword enforces the shared 8..128 byte password policy before hashing.
func ValidatePassword(plaintext string) error {
	if len(plaintext) < MinPasswordBytes || len(plaintext) > MaxPasswordBytes {
		return ErrInvalidPassword
	}
	return nil
}

// NormalizeTimestamp truncates timestamps to UTC microsecond precision to match PostgreSQL timestamptz storage.
func NormalizeTimestamp(value time.Time) time.Time {
	return value.UTC().Truncate(time.Microsecond)
}
