package service

import (
	"errors"
	"testing"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
)

func TestSessionErrorKeepsSessionFailuresOutOfAuthnContract(t *testing.T) {
	for _, err := range []error{biz.ErrUnauthenticated, biz.ErrSessionRevoked} {
		if mapped := sessionError(err); !identityv1.IsSessionErrorReasonRevoked(mapped) {
			t.Fatalf("sessionError(%v) = %v", err, mapped)
		}
	}
	cause := errors.New("database unavailable")
	mapped := sessionError(cause)
	if identityv1.IsSessionErrorReasonRevoked(mapped) || !errors.Is(mapped, cause) {
		t.Fatalf("dependency failure mapped to %v", mapped)
	}
}
