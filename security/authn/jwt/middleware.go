package jwt

import (
	"context"
	"errors"
	"fmt"
	"github.com/Servora-Kit/servora/transport/rules"

	security "github.com/HoronLee/plateau/security"
	authnpb "github.com/Servora-Kit/servora/api/go/servora/security/authn/v1"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	jwtlib "github.com/golang-jwt/jwt/v5"
)

// ServerFor constructs JWT-specific route authentication middleware for a self-mapping ActorClaims struct type T.
func ServerFor[T any, P ActorClaims[T]](authenticator *Authenticator, opts ...rules.Option[*authnpb.AuthnRule]) middleware.Middleware {
	return Server(authenticator, func() P { return P(new(T)) }, P.Actor, opts...)
}

// Server constructs JWT-specific route authentication middleware.
func Server[T jwtlib.Claims](authenticator *Authenticator, newClaims func() T, mapActor func(T) (security.Actor, error), opts ...rules.Option[*authnpb.AuthnRule]) middleware.Middleware {
	if !validAuthenticator(authenticator) {
		panic("jwt authn: authenticator is invalid")
	}
	if newClaims == nil {
		panic("jwt authn: claims factory is nil")
	}
	if mapActor == nil {
		panic("jwt authn: actor mapper is nil")
	}
	ruleTable := rules.New(opts...)
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, request any) (any, error) {
			if ctx == nil {
				return nil, apiError(fmt.Errorf("jwt authn: context is nil"))
			}
			serverTransport, ok := transport.FromServerContext(ctx)
			if !ok || serverTransport == nil {
				return nil, apiError(fmt.Errorf("jwt authn: server transport is missing"))
			}
			operation := serverTransport.Operation()
			rule := ruleTable[operation]
			if rule == nil {
				return nil, apiError(fmt.Errorf("jwt authn: no authentication rule for operation %q", operation))
			}
			switch rule.GetMode() {
			case authnpb.AuthnMode_AUTHN_MODE_PUBLIC:
				return handler(security.WithActor(ctx, security.Actor{Type: security.ActorTypeAnonymous}), request)
			case authnpb.AuthnMode_AUTHN_MODE_REQUIRED:
			default:
				return nil, apiError(fmt.Errorf("jwt authn: unsupported mode %s", rule.GetMode()))
			}
			header := serverTransport.RequestHeader()
			if header == nil {
				return nil, apiError(fmt.Errorf("jwt authn: request header is missing"))
			}
			claims, actor, err := AuthenticateClaims(ctx, authenticator, header.Get("Authorization"), newClaims, mapActor)
			if err != nil {
				return nil, apiError(err)
			}
			nextCtx := security.WithActor(ctx, actor)
			if carrier, ok := any(claims).(interface{ GetClientID() string }); ok {
				nextCtx = security.WithClientID(nextCtx, carrier.GetClientID())
			}
			return handler(nextCtx, request)
		}
	}
}

func apiError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case errors.Is(err, ErrMissingCredentials), errors.Is(err, ErrMalformedCredentials), errors.Is(err, ErrInvalidToken), errors.Is(err, ErrActorMapping):
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication failed").WithCause(err)
	default:
		return securityerrorspb.ErrorSecurityErrorReasonInternal("internal authentication error").WithCause(err)
	}
}
