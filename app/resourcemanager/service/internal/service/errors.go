package service

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	terrors "github.com/Servora-Kit/servora/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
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
	return corecrud.NewUUIDv7()
}

func mapDomainError(ctx context.Context, err error, mapBiz func(error) *kerrors.Error) error {
	return terrors.Map(ctx, err, nil, func(err error, se *kerrors.Error) *kerrors.Error {
		if mapped := mapBiz(err); mapped != nil {
			return mapped
		}
		if errors.Is(err, biz.ErrInvalidArgument) {
			return kerrors.BadRequest("INVALID_ARGUMENT", err.Error())
		}
		if se != nil && (se.Code == http.StatusUnauthorized || se.Code == http.StatusForbidden) {
			return se
		}
		if se != nil && se.Code == http.StatusBadRequest {
			return nil
		}
		return kerrors.InternalServer("INTERNAL", "internal server error")
	})
}
