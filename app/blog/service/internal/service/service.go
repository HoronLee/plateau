// Package service implements the generated gRPC/HTTP service interfaces for app/blog.
package service

import (
	"context"
	"errors"
	"strings"

	"github.com/HoronLee/plateau/app/blog/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/wire"
)

// ProviderSet wires all blog service adapters.
var ProviderSet = wire.NewSet(
	NewAuthService,
	NewProfileService,
	NewSiteService,
	NewCategoryService,
	NewTagService,
	NewPostService,
	NewAttachmentService,
	NewPageService,
	NewLinkService,
	NewCommentService,
)

func resolveResourceID(explicit string) (string, error) {
	if id := strings.TrimSpace(explicit); id != "" {
		return id, nil
	}
	id, err := corecrud.NewUUIDv7()
	if err != nil {
		return "", kerrors.InternalServer("ID_GENERATION_FAILED", "failed to generate resource ID").WithCause(err)
	}
	return id, nil
}

func requireHumanActor(ctx context.Context) (security.Actor, error) {
	actor, ok := security.ActorFrom(ctx)
	if !ok || !actor.Valid() || actor.Type != security.ActorTypeHuman {
		return security.Actor{}, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}
	return actor, nil
}

func localServiceError(ctx context.Context, err error) error {
	switch {
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return kerrors.ClientClosed("CLIENT_CLOSED", "client closed request").WithCause(err)
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return kerrors.GatewayTimeout("GATEWAY_TIMEOUT", "request deadline exceeded").WithCause(err)
	case errors.Is(err, biz.ErrInvalidArgument):
		return kerrors.BadRequest("INVALID_ARGUMENT", err.Error()).WithCause(err)
	}
	if se, ok := errors.AsType[*kerrors.Error](err); ok {
		if securityerrorspb.IsSecurityErrorReasonPermissionDenied(err) ||
			securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) ||
			(se.Code >= 400 && se.Code < 500) {
			return se
		}
	}
	return kerrors.InternalServer("INTERNAL_ERROR", "internal server error").WithCause(err)
}
