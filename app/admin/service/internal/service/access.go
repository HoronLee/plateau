package service

import (
	"context"
	"errors"
	"fmt"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	terrors "github.com/Servora-Kit/plateau/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// AccessService implements plateau.admin.v1.AccessServiceServer.
type AccessService struct {
	adminv1.UnimplementedAccessServiceServer
	uc *biz.AccessUsecase
}

// NewAccessService constructs AccessService for stateless admin access inspection.
func NewAccessService(uc *biz.AccessUsecase) (*AccessService, error) {
	if uc == nil {
		return nil, fmt.Errorf("admin access service: usecase is nil")
	}
	return &AccessService{uc: uc}, nil
}

func (s *AccessService) GetAccess(ctx context.Context, _ *adminv1.GetAccessRequest) (*adminv1.GetAccessResponse, error) {
	actor, ok := security.ActorFrom(ctx)
	if !ok || actor.Type != security.ActorTypeHuman || !actor.Valid() {
		return nil, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}

	resp, err := s.uc.GetAccess(ctx, actor)
	if err != nil {
		return nil, accessError(ctx, err)
	}
	return resp, nil
}

func accessError(ctx context.Context, err error) error {
	return terrors.Map(
		ctx,
		err,
		securityerrorspb.ErrorSecurityErrorReasonUnavailable("downstream identity or authorization service is temporarily unavailable"),
		func(err error, _ *kerrors.Error) *kerrors.Error {
			switch {
			case errors.Is(err, biz.ErrUnauthenticated):
				return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
			case errors.Is(err, biz.ErrAccessDenied):
				return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("admin access denied")
			default:
				return nil
			}
		},
	)
}
