package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/Servora-Kit/plateau/security/audit"
	terrors "github.com/Servora-Kit/plateau/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// UserService implements plateau.admin.v1.UserServiceServer.
type UserService struct {
	adminv1.UnimplementedUserServiceServer
	uc *biz.UserUsecase
}

// NewUserService constructs UserService with resource name parsing and domain error mapping.
func NewUserService(uc *biz.UserUsecase) (*UserService, error) {
	if uc == nil {
		return nil, fmt.Errorf("admin user service: usecase is nil")
	}
	return &UserService{uc: uc}, nil
}

func (s *UserService) ListUsers(ctx context.Context, req *adminv1.ListUsersRequest) (*adminv1.ListUsersResponse, error) {
	resp, err := s.uc.ListUsers(ctx, req)
	if err != nil {
		return nil, userError(ctx, err)
	}
	return resp, nil
}

func (s *UserService) GetUser(ctx context.Context, req *adminv1.GetUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	user, err := s.uc.GetUser(ctx, name)
	if err != nil {
		return nil, userError(ctx, err)
	}
	return user, nil
}

func (s *UserService) CreateUser(ctx context.Context, req *adminv1.CreateUserRequest) (*adminv1.CreateUserResponse, error) {
	if req.GetUser() == nil || strings.TrimSpace(req.GetUser().GetEmail()) == "" {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "user.email is required")
	}
	if candidateID := strings.TrimSpace(req.GetUserId()); candidateID != "" {
		if candidateName, err := identityv1.NewUserName(candidateID).Format(); err == nil {
			audit.SetResource(ctx, identityv1.UserResourceType, candidateName)
		}
	}
	user, sent, err := s.uc.CreateUser(ctx, req)
	if err != nil {
		return nil, userError(ctx, err)
	}
	return &adminv1.CreateUserResponse{
		User:                  user,
		VerificationEmailSent: sent,
	}, nil
}

func (s *UserService) SendUserVerificationEmail(ctx context.Context, req *adminv1.SendUserVerificationEmailRequest) (*adminv1.SendUserVerificationEmailResponse, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.SendUserVerificationEmail(ctx, name); err != nil {
		return nil, userError(ctx, err)
	}
	return &adminv1.SendUserVerificationEmailResponse{}, nil
}

func (s *UserService) UpdateUser(ctx context.Context, req *adminv1.UpdateUserRequest) (*identityv1.User, error) {
	if req.GetUser() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "user is required")
	}
	name, err := identityv1.ParseUserName(req.GetUser().GetName())
	if err != nil {
		return nil, err
	}
	user, err := s.uc.UpdateUser(ctx, name, req.GetUser(), req.GetUpdateMask())
	if err != nil {
		return nil, userError(ctx, err)
	}
	return user, nil
}

func (s *UserService) SetUserPassword(ctx context.Context, req *adminv1.SetUserPasswordRequest) (*adminv1.SetUserPasswordResponse, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.SetUserPassword(ctx, name, req.GetNewPassword()); err != nil {
		return nil, userError(ctx, err)
	}
	return &adminv1.SetUserPasswordResponse{}, nil
}

func (s *UserService) RevokeUserSessions(ctx context.Context, req *adminv1.RevokeUserSessionsRequest) (*adminv1.RevokeUserSessionsResponse, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.RevokeUserSessions(ctx, name); err != nil {
		return nil, userError(ctx, err)
	}
	return &adminv1.RevokeUserSessionsResponse{}, nil
}

func (s *UserService) DisableUser(ctx context.Context, req *adminv1.DisableUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	user, err := s.uc.DisableUser(ctx, name, req.GetReason(), req.GetEtag())
	if err != nil {
		return nil, userError(ctx, err)
	}
	return user, nil
}

func (s *UserService) EnableUser(ctx context.Context, req *adminv1.EnableUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	user, err := s.uc.EnableUser(ctx, name, req.GetEtag())
	if err != nil {
		return nil, userError(ctx, err)
	}
	return user, nil
}

func (s *UserService) DeleteUser(ctx context.Context, req *adminv1.DeleteUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	user, err := s.uc.DeleteUser(ctx, name)
	if err != nil {
		return nil, userError(ctx, err)
	}
	return user, nil
}

func (s *UserService) UndeleteUser(ctx context.Context, req *adminv1.UndeleteUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	user, err := s.uc.UndeleteUser(ctx, name)
	if err != nil {
		return nil, userError(ctx, err)
	}
	return user, nil
}

func (s *UserService) ExpungeUser(ctx context.Context, req *adminv1.ExpungeUserRequest) (*emptypb.Empty, error) {
	name, err := identityv1.ParseUserName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.ExpungeUser(ctx, name); err != nil {
		return nil, userError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func userError(ctx context.Context, err error) error {
	return terrors.Map(
		ctx,
		err,
		adminv1.ErrorAdminUserErrorReasonDownstreamUnavailable("downstream identity service is temporarily unavailable"),
		func(err error, _ *kerrors.Error) *kerrors.Error {
			switch {
			case errors.Is(err, biz.ErrUnauthenticated):
				return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
			case errors.Is(err, biz.ErrSelfActionForbidden):
				return adminv1.ErrorAdminUserErrorReasonSelfActionForbidden("cannot disable or delete your own account")
			case errors.Is(err, biz.ErrTargetIsAdmin):
				return adminv1.ErrorAdminUserErrorReasonTargetIsAdmin("cannot disable or delete an administrator account")
			case errors.Is(err, biz.ErrInvalidUpdateMask):
				return kerrors.BadRequest("INVALID_ARGUMENT", "update_mask must be non-empty and contain only editable profile fields")
			case identityv1.IsUserErrorReasonNotFound(err):
				return adminv1.ErrorAdminUserErrorReasonUserNotFound("user not found")
			case identityv1.IsUserErrorReasonAlreadyExists(err):
				return adminv1.ErrorAdminUserErrorReasonUserAlreadyExists("user already exists or email is already registered")
			case identityv1.IsUserErrorReasonInvalidState(err):
				return adminv1.ErrorAdminUserErrorReasonInvalidState("user lifecycle state does not allow this operation")
			case identityv1.IsUserErrorReasonEtagMismatch(err):
				return adminv1.ErrorAdminUserErrorReasonEtagMismatch("user etag does not match")
			case identityv1.IsUserErrorReasonVerificationEmailFailed(err):
				return adminv1.ErrorAdminUserErrorReasonVerificationEmailFailed("verification email delivery failed")
			default:
				return nil
			}
		},
	)
}
