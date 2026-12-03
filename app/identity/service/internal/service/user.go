package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// UserService exposes administrator-only global user management.
type UserService struct {
	identityv1.UnimplementedUserServiceServer
	usecase *biz.UserUsecase
	plan    *corecrud.ResourcePlan[*identityv1.User]
}

func NewUserService(usecase *biz.UserUsecase) (*UserService, error) {
	if usecase == nil {
		return nil, fmt.Errorf("user service: dependency is missing")
	}
	return &UserService{
		usecase: usecase,
		plan:    corecrud.MustBuildResourcePlan[*identityv1.User](identityv1.UserCRUDDescriptor()),
	}, nil
}

func (s *UserService) CreateUser(ctx context.Context, request *identityv1.CreateUserRequest) (*identityv1.User, error) {
	if request.GetUser() == nil {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "user is required")
	}
	userID := strings.TrimSpace(request.GetUserId())
	if userID == "" {
		var err error
		userID, err = biz.NewUserID()
		if err != nil {
			return nil, kerrors.InternalServer("identity user id generation failed", "user id generation failed").WithCause(err)
		}
	}
	name := identityv1.NewUserName(userID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(request.GetUser())
	if err != nil {
		return nil, err
	}
	requirePasswordChange := request.RequirePasswordChange == nil || request.GetRequirePasswordChange()
	resource, err := s.usecase.CreateUser(ctx, name, prepared, request.GetPassword(), requirePasswordChange)
	if err != nil {
		return nil, userError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *UserService) GetUser(ctx context.Context, request *identityv1.GetUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.GetUser(ctx, name)
	if err != nil {
		return nil, userError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *UserService) ListUsers(ctx context.Context, request *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection: "users", PageSize: request.GetPageSize(), PageToken: request.GetPageToken(),
		Filter: request.GetFilter(), OrderBy: request.GetOrderBy(), IncludeTotal: request.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.usecase.ListUsers(ctx, query, request.GetShowDeleted())
	if err != nil {
		return nil, userError(err)
	}
	resources, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &identityv1.ListUsersResponse{Users: resources, NextPageToken: result.NextPageToken(), TotalSize: result.TotalSizePtr()}, nil
}

func (s *UserService) UpdateUser(ctx context.Context, request *identityv1.UpdateUserRequest) (*identityv1.User, error) {
	if request.GetUser() == nil {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "user is required")
	}
	name, err := identityv1.ParseUserName(request.GetUser().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(request.GetUser(), request.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.UpdateUser(ctx, name, prepared)
	if err != nil {
		return nil, userError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *UserService) DisableUser(ctx context.Context, request *identityv1.DisableUserRequest) (*identityv1.DisableUserResponse, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.DisableUser(ctx, name, request.GetEtag())
	if err != nil {
		return nil, userError(err)
	}
	resource, err = s.plan.ToResponse(resource)
	if err != nil {
		return nil, err
	}
	return &identityv1.DisableUserResponse{User: resource}, nil
}

func (s *UserService) EnableUser(ctx context.Context, request *identityv1.EnableUserRequest) (*identityv1.EnableUserResponse, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.EnableUser(ctx, name, request.GetEtag())
	if err != nil {
		return nil, userError(err)
	}
	resource, err = s.plan.ToResponse(resource)
	if err != nil {
		return nil, err
	}
	return &identityv1.EnableUserResponse{User: resource}, nil
}

func (s *UserService) SendUserVerificationEmail(ctx context.Context, request *identityv1.SendUserVerificationEmailRequest) (*identityv1.SendUserVerificationEmailResponse, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.usecase.SendUserVerificationEmail(ctx, name); err != nil {
		return nil, userError(err)
	}
	return &identityv1.SendUserVerificationEmailResponse{}, nil
}

func (s *UserService) SetUserPassword(ctx context.Context, request *identityv1.SetUserPasswordRequest) (*identityv1.SetUserPasswordResponse, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.usecase.SetUserPassword(ctx, name, request.GetNewPassword()); err != nil {
		return nil, userError(err)
	}
	return &identityv1.SetUserPasswordResponse{}, nil
}

func (s *UserService) RevokeUserSessions(ctx context.Context, request *identityv1.RevokeUserSessionsRequest) (*identityv1.RevokeUserSessionsResponse, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.usecase.RevokeUserSessions(ctx, name); err != nil {
		return nil, userError(err)
	}
	return &identityv1.RevokeUserSessionsResponse{}, nil
}

func (s *UserService) DeleteUser(ctx context.Context, request *identityv1.DeleteUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.DeleteUser(ctx, name)
	if err != nil {
		return nil, userError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *UserService) UndeleteUser(ctx context.Context, request *identityv1.UndeleteUserRequest) (*identityv1.User, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	resource, err := s.usecase.UndeleteUser(ctx, name)
	if err != nil {
		return nil, userError(err)
	}
	return s.plan.ToResponse(resource)
}

func (s *UserService) ExpungeUser(ctx context.Context, request *identityv1.ExpungeUserRequest) (*emptypb.Empty, error) {
	name, err := identityv1.ParseUserName(request.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.usecase.ExpungeUser(ctx, name); err != nil {
		return nil, userError(err)
	}
	return &emptypb.Empty{}, nil
}

func userError(err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return identityv1.ErrorUserErrorReasonNotFound("user not found").WithCause(err)
	case errors.Is(err, biz.ErrEmailAlreadyExists):
		return identityv1.ErrorUserErrorReasonAlreadyExists("email is already registered").WithCause(err)
	case errors.Is(err, biz.ErrAlreadyExists):
		return identityv1.ErrorUserErrorReasonAlreadyExists("user is not deleted").WithCause(err)
	case errors.Is(err, biz.ErrUserInvalidState):
		return identityv1.ErrorUserErrorReasonInvalidState("user lifecycle state is invalid").WithCause(err)
	case errors.Is(err, biz.ErrUserEtagMismatch):
		return identityv1.ErrorUserErrorReasonEtagMismatch("user etag does not match").WithCause(err)
	case errors.Is(err, biz.ErrVerificationEmailFailed):
		return identityv1.ErrorUserErrorReasonVerificationEmailFailed("verification email delivery failed").WithCause(err)
	case errors.Is(err, biz.ErrInvalidPassword):
		return kerrors.New(400, "INVALID_ARGUMENT", "password does not meet policy").WithCause(err)
	}
	if _, ok := errors.AsType[*kerrors.Error](err); ok {
		return err
	}
	return kerrors.InternalServer("identity user operation failed", "user operation failed").WithCause(err)
}
