package biz

import (
	"context"
	"fmt"
	"log/slog"

	adminuserpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/user/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

var allowedProfileMaskPaths = map[string]struct{}{
	identityv1.UserUpdateFields.ProfileName.String():              {},
	identityv1.UserUpdateFields.ProfileGivenName.String():         {},
	identityv1.UserUpdateFields.ProfileFamilyName.String():        {},
	identityv1.UserUpdateFields.ProfileNickname.String():          {},
	identityv1.UserUpdateFields.ProfilePreferredUsername.String(): {},
	identityv1.UserUpdateFields.ProfilePicture.String():           {},
	identityv1.UserUpdateFields.ProfileLocale.String():            {},
}

// IdentityUserRepo abstracts downstream Identity UserService gRPC operations.
type IdentityUserRepo interface {
	ListUsers(ctx context.Context, req *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error)
	GetUser(ctx context.Context, req *identityv1.GetUserRequest) (*identityv1.User, error)
	CreateUser(ctx context.Context, req *identityv1.CreateUserRequest) (*identityv1.User, error)
	SendUserVerificationEmail(ctx context.Context, req *identityv1.SendUserVerificationEmailRequest) error
	UpdateUser(ctx context.Context, req *identityv1.UpdateUserRequest) (*identityv1.User, error)
	SetUserPassword(ctx context.Context, req *identityv1.SetUserPasswordRequest) error
	RevokeUserSessions(ctx context.Context, req *identityv1.RevokeUserSessionsRequest) error
	DisableUser(ctx context.Context, req *identityv1.DisableUserRequest) (*identityv1.User, error)
	EnableUser(ctx context.Context, req *identityv1.EnableUserRequest) (*identityv1.User, error)
	DeleteUser(ctx context.Context, req *identityv1.DeleteUserRequest) (*identityv1.User, error)
	UndeleteUser(ctx context.Context, req *identityv1.UndeleteUserRequest) (*identityv1.User, error)
	ExpungeUser(ctx context.Context, req *identityv1.ExpungeUserRequest) error
}

// UserUsecase orchestrates Identity user management with Admin self-protection and fellow-admin guards.
type UserUsecase struct {
	repo       IdentityUserRepo
	authorizer *openfga.Authorizer
	log        *slog.Logger
}

// NewUserUsecase constructs UserUsecase with Identity gRPC repository and OpenFGA authorizer.
func NewUserUsecase(repo IdentityUserRepo, authorizer *openfga.Authorizer, l *slog.Logger) (*UserUsecase, error) {
	if repo == nil || authorizer == nil {
		return nil, fmt.Errorf("admin user usecase: dependency is nil")
	}
	if l == nil {
		l = slog.Default()
	}
	return &UserUsecase{
		repo:       repo,
		authorizer: authorizer,
		log:        l.With("scope", "admin/biz/user"),
	}, nil
}

func (uc *UserUsecase) ListUsers(ctx context.Context, req *adminuserpb.ListUsersRequest) (*adminuserpb.ListUsersResponse, error) {
	resp, err := uc.repo.ListUsers(ctx, &identityv1.ListUsersRequest{
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		ShowDeleted:  req.GetShowDeleted(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	return &adminuserpb.ListUsersResponse{
		Users:         resp.GetUsers(),
		NextPageToken: resp.GetNextPageToken(),
		TotalSize:     resp.TotalSize,
	}, nil
}

func (uc *UserUsecase) GetUser(ctx context.Context, name identityv1.UserName) (*identityv1.User, error) {
	return uc.repo.GetUser(ctx, &identityv1.GetUserRequest{Name: name.MustFormat()})
}

func (uc *UserUsecase) CreateUser(ctx context.Context, req *adminuserpb.CreateUserRequest) (*identityv1.User, bool, error) {
	created, err := uc.repo.CreateUser(ctx, &identityv1.CreateUserRequest{
		UserId:                req.GetUserId(),
		User:                  req.GetUser(),
		Password:              req.GetPassword(),
		RequirePasswordChange: req.RequirePasswordChange,
	})
	if err != nil {
		return nil, false, err
	}

	if err := uc.repo.SendUserVerificationEmail(ctx, &identityv1.SendUserVerificationEmailRequest{
		Name: created.GetName(),
	}); err != nil {
		reason := adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String()
		if identityv1.IsUserErrorReasonVerificationEmailFailed(err) {
			reason = identityv1.UserErrorReason_USER_ERROR_REASON_VERIFICATION_EMAIL_FAILED.String()
		}
		uc.log.WarnContext(ctx, "verification email delivery failed after user creation", "user_name", created.GetName(), "reason", reason)
		return created, false, nil
	}

	return created, true, nil
}

func (uc *UserUsecase) SendUserVerificationEmail(ctx context.Context, name identityv1.UserName) error {
	return uc.repo.SendUserVerificationEmail(ctx, &identityv1.SendUserVerificationEmailRequest{Name: name.MustFormat()})
}

func (uc *UserUsecase) UpdateUser(ctx context.Context, name identityv1.UserName, user *identityv1.User, mask *fieldmaskpb.FieldMask) (*identityv1.User, error) {
	paths := mask.GetPaths()
	if len(paths) == 0 {
		return nil, ErrInvalidUpdateMask
	}
	normalized := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if _, ok := allowedProfileMaskPaths[path]; !ok {
			return nil, ErrInvalidUpdateMask
		}
		if _, dup := seen[path]; !dup {
			seen[path] = struct{}{}
			normalized = append(normalized, path)
		}
	}

	sanitized := proto.CloneOf(user)
	sanitized.Name = name.MustFormat()
	sanitized.Email = nil

	return uc.repo.UpdateUser(ctx, &identityv1.UpdateUserRequest{
		User:       sanitized,
		UpdateMask: &fieldmaskpb.FieldMask{Paths: normalized},
	})
}

func (uc *UserUsecase) SetUserPassword(ctx context.Context, name identityv1.UserName, newPassword string) error {
	return uc.repo.SetUserPassword(ctx, &identityv1.SetUserPasswordRequest{
		Name:        name.MustFormat(),
		NewPassword: newPassword,
	})
}

func (uc *UserUsecase) RevokeUserSessions(ctx context.Context, name identityv1.UserName) error {
	return uc.repo.RevokeUserSessions(ctx, &identityv1.RevokeUserSessionsRequest{Name: name.MustFormat()})
}

func (uc *UserUsecase) DisableUser(ctx context.Context, name identityv1.UserName, reason, etag string) (*identityv1.User, error) {
	if err := uc.ensureTargetNotProtected(ctx, name.User); err != nil {
		return nil, err
	}
	return uc.repo.DisableUser(ctx, &identityv1.DisableUserRequest{
		Name:   name.MustFormat(),
		Reason: reason,
		Etag:   etag,
	})
}

func (uc *UserUsecase) EnableUser(ctx context.Context, name identityv1.UserName, etag string) (*identityv1.User, error) {
	return uc.repo.EnableUser(ctx, &identityv1.EnableUserRequest{
		Name: name.MustFormat(),
		Etag: etag,
	})
}

func (uc *UserUsecase) DeleteUser(ctx context.Context, name identityv1.UserName) (*identityv1.User, error) {
	if err := uc.ensureTargetNotProtected(ctx, name.User); err != nil {
		return nil, err
	}
	return uc.repo.DeleteUser(ctx, &identityv1.DeleteUserRequest{Name: name.MustFormat()})
}

func (uc *UserUsecase) UndeleteUser(ctx context.Context, name identityv1.UserName) (*identityv1.User, error) {
	return uc.repo.UndeleteUser(ctx, &identityv1.UndeleteUserRequest{Name: name.MustFormat()})
}

func (uc *UserUsecase) ExpungeUser(ctx context.Context, name identityv1.UserName) error {
	if err := uc.ensureTargetNotProtected(ctx, name.User); err != nil {
		return err
	}
	return uc.repo.ExpungeUser(ctx, &identityv1.ExpungeUserRequest{Name: name.MustFormat()})
}

func (uc *UserUsecase) ensureTargetNotProtected(ctx context.Context, targetUserID string) error {
	actor, ok := security.ActorFrom(ctx)
	if !ok || actor.Type != security.ActorTypeHuman {
		return ErrUnauthenticated
	}
	if actor.ID == targetUserID {
		return ErrSelfActionForbidden
	}
	isOperator, err := uc.authorizer.Check(
		ctx,
		security.Actor{Type: security.ActorTypeHuman, ID: targetUserID},
		RelationOperator,
		PlatformResourceType,
		PlatformResourceID,
	)
	if err != nil {
		return err
	}
	if isOperator {
		return ErrTargetIsAdmin
	}
	return nil
}
