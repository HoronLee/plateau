package openfga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"

	security "github.com/HoronLee/plateau/security"
	authzpb "github.com/Servora-Kit/servora/api/go/servora/security/authz/v1"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	servoraauthz "github.com/Servora-Kit/servora/security/authz"
	"github.com/Servora-Kit/servora/transport/rules"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
)

// Server constructs OpenFGA-specific route authorization middleware.
func Server(authorizer *Authorizer, opts ...rules.Option[*authzpb.AuthzRule]) middleware.Middleware {
	if !validAuthorizer(authorizer) {
		panic("openfga authz: authorizer is invalid")
	}
	ruleTable := rules.New(opts...)
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			if ctx == nil {
				return nil, apiError(fmt.Errorf("openfga authz: context is nil"))
			}
			serverTransport, ok := transport.FromServerContext(ctx)
			if !ok || serverTransport == nil {
				return nil, apiError(fmt.Errorf("openfga authz: server transport is missing"))
			}
			operation := serverTransport.Operation()
			rule := ruleTable[operation]
			if rule == nil {
				return nil, apiError(fmt.Errorf("openfga authz: no authorization rule for operation %q", operation))
			}
			mode := rule.GetMode()
			switch mode {
			case authzpb.AuthzMode_AUTHZ_MODE_NONE:
				return handler(ctx, request)
			case authzpb.AuthzMode_AUTHZ_MODE_REQUIRED:
			default:
				return nil, apiError(fmt.Errorf("openfga authz: unsupported mode %s", mode))
			}

			actor, ok := security.ActorFrom(ctx)
			if !ok || actor.Type == security.ActorTypeAnonymous {
				return nil, apiError(fmt.Errorf("%w: authenticated actor is missing", ErrUnauthenticated))
			}
			resourceID, err := servoraauthz.ResolveTargetResourceID(rule, request)
			if err != nil {
				if errors.Is(err, servoraauthz.ErrInvalidTarget) {
					return nil, apiError(fmt.Errorf("%w: %w", ErrInvalidInput, err))
				}
				return nil, apiError(err)
			}
			allowed, err := authorizer.Check(ctx, actor, rule.GetAction(), rule.GetResourceType(), resourceID)
			if err != nil {
				return nil, apiError(err)
			}
			if !allowed {
				return nil, securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied")
			}
			return handler(ctx, request)
		}
	}
}

func apiError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required").WithCause(err)
	case errors.Is(err, ErrInvalidInput), errors.Is(err, servoraauthz.ErrInvalidTarget):
		return securityerrorspb.ErrorSecurityErrorReasonInvalidArgument("invalid authorization argument").WithCause(err)
	case errors.Is(err, ErrUnavailable):
		return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}

	var rateLimit fgasdk.FgaApiRateLimitExceededError
	var providerInternal fgasdk.FgaApiInternalError
	if errors.As(err, &rateLimit) || errors.As(err, &providerInternal) {
		return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}

	var required fgaclient.FgaRequiredParamError
	var invalid fgaclient.FgaInvalidError
	var validation fgasdk.FgaApiValidationError
	var unsupportedType *json.UnsupportedTypeError
	var unsupportedValue *json.UnsupportedValueError
	if errors.As(err, &required) || errors.As(err, &invalid) || errors.As(err, &validation) ||
		errors.As(err, &unsupportedType) || errors.As(err, &unsupportedValue) {
		return securityerrorspb.ErrorSecurityErrorReasonInvalidArgument("invalid authorization argument").WithCause(err)
	}

	if _, ok := errors.AsType[net.Error](err); ok {
		return securityerrorspb.ErrorSecurityErrorReasonUnavailable("authorization service unavailable").WithCause(err)
	}
	return securityerrorspb.ErrorSecurityErrorReasonInternal("internal authorization error").WithCause(err)
}
