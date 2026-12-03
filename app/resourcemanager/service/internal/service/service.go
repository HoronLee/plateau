// Package service implements gRPC and HTTP RPC handlers for plateau.resourcemanager.v1.
package service

import (
	"context"
	"errors"
	"strings"

	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/wire"
)

// ProviderSet wires all ResourceManager RPC service handlers.
var ProviderSet = wire.NewSet(
	NewOrganizationService,
	NewProjectService,
	NewMembershipService,
)

func requireActor(ctx context.Context) (security.Actor, error) {
	actor, ok := security.ActorFrom(ctx)
	if !ok || actor.Type == security.ActorTypeAnonymous || !actor.Valid() {
		return security.Actor{}, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}
	return actor, nil
}

func resolveResourceID(requested string) (string, error) {
	if trimmed := strings.TrimSpace(requested); trimmed != "" {
		return trimmed, nil
	}
	return biz.NewID()
}

func passThroughError(err error) error {
	var ke *kerrors.Error
	if errors.As(err, &ke) {
		return ke
	}
	if errors.Is(err, biz.ErrInvalidArgument) {
		return kerrors.BadRequest("INVALID_ARGUMENT", err.Error())
	}
	return nil
}
