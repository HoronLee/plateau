package service

import (
	"context"
	"errors"
	"strings"

	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

func commonPrecheckError(ctx context.Context, err error) error {
	ctxErr := ctx.Err()
	switch {
	case errors.Is(ctxErr, context.Canceled):
		return kerrors.ClientClosed("CLIENT_CLOSED", "client closed request").WithCause(err)
	case errors.Is(ctxErr, context.DeadlineExceeded):
		return kerrors.GatewayTimeout("GATEWAY_TIMEOUT", "request deadline exceeded").WithCause(err)
	case errors.Is(err, biz.ErrUnauthenticated):
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required").WithCause(err)
	default:
		return nil
	}
}

func commonBadRequestError(se *kerrors.Error, err error) error {
	if se == nil || se.Code != 400 {
		return nil
	}
	if strings.HasPrefix(se.Reason, "CRUD_ERROR_REASON_") {
		return kerrors.BadRequest(se.Reason, downstreamMessage(se, "invalid request parameters")).WithCause(err)
	}
	return kerrors.BadRequest("INVALID_ARGUMENT", "invalid request argument").WithCause(err)
}

func downstreamMessage(se *kerrors.Error, fallback string) string {
	if se != nil && strings.TrimSpace(se.Message) != "" {
		return se.Message
	}
	return fallback
}
