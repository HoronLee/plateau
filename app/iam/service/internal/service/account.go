package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	accountpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/account/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	sessions "github.com/Servora-Kit/plateau/security/session"
	"github.com/alexedwards/scs/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

// AccountService exposes public registration, profile and recovery flows.
type AccountService struct {
	accountpb.UnimplementedAccountServiceServer
	account *biz.AccountUsecase
	manager *scs.SessionManager
}

func NewAccountService(account *biz.AccountUsecase, manager *scs.SessionManager) (*AccountService, error) {
	if account == nil || manager == nil {
		return nil, fmt.Errorf("account service: usecase is nil")
	}
	return &AccountService{account: account, manager: manager}, nil
}

func (s *AccountService) Register(ctx context.Context, request *accountpb.RegisterRequest) (*accountpb.RegisterResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	user, err := s.account.Register(ctx, request.GetEmail(), request.GetPassword(), request.GetCapToken(), request.GetProfile())
	if err != nil {
		return nil, accountError(err)
	}
	return &accountpb.RegisterResponse{User: user}, nil
}

func (s *AccountService) VerifyEmail(ctx context.Context, request *accountpb.VerifyEmailRequest) (*accountpb.VerifyEmailResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	user, err := s.account.VerifyEmail(ctx, request.GetToken())
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: user.GetUserId()})
	return &accountpb.VerifyEmailResponse{User: user}, nil
}

func (s *AccountService) ResendVerificationEmail(ctx context.Context, request *accountpb.ResendVerificationEmailRequest) (*accountpb.ResendVerificationEmailResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	if err := s.account.ResendVerification(ctx, request.GetEmail(), request.GetCapToken()); err != nil {
		return nil, accountError(err)
	}
	return &accountpb.ResendVerificationEmailResponse{}, nil
}

func (s *AccountService) RequestPasswordReset(ctx context.Context, request *accountpb.RequestPasswordResetRequest) (*accountpb.RequestPasswordResetResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	if err := s.account.RequestPasswordReset(ctx, request.GetEmail(), request.GetCapToken()); err != nil {
		return nil, accountError(err)
	}
	return &accountpb.RequestPasswordResetResponse{}, nil
}

func (s *AccountService) ConfirmPasswordReset(ctx context.Context, request *accountpb.ConfirmPasswordResetRequest) (*accountpb.ConfirmPasswordResetResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	userID, err := s.account.ConfirmPasswordReset(ctx, request.GetToken(), request.GetNewPassword())
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: userID})
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(userID).MustFormat())
	return &accountpb.ConfirmPasswordResetResponse{}, nil
}

func (s *AccountService) GetProfile(ctx context.Context, _ *accountpb.GetProfileRequest) (*accountpb.GetProfileResponse, error) {
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	hasPassword, err := s.account.HasPassword(ctx, user.GetUserId())
	if err != nil {
		return nil, accountError(err)
	}
	return &accountpb.GetProfileResponse{User: user, HasPassword: hasPassword}, nil
}

func (s *AccountService) UpdateProfile(ctx context.Context, request *accountpb.UpdateProfileRequest) (*accountpb.UpdateProfileResponse, error) {
	if request.GetProfile() == nil {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "profile is required")
	}
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(user.GetUserId()).MustFormat())
	profile, err := mergeProfile(user.GetProfile(), request.GetProfile(), request.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.account.UpdateProfile(ctx, user.GetUserId(), user.GetEtag(), profile)
	if err != nil {
		return nil, accountError(err)
	}
	return &accountpb.UpdateProfileResponse{User: updated}, nil
}

func (s *AccountService) ChangePassword(ctx context.Context, request *accountpb.ChangePasswordRequest) (*accountpb.ChangePasswordResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidCredentials)
	}
	user, loginSession, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.ChangePassword(ctx, user.GetUserId(), loginSession.ID, request.GetCurrentPassword(), request.GetNewPassword()); err != nil {
		return nil, accountError(err)
	}
	deadline := s.manager.Deadline(ctx)
	if err := s.manager.RenewToken(ctx); err != nil {
		return nil, accountError(err)
	}
	s.manager.SetDeadline(ctx, deadline)
	return &accountpb.ChangePasswordResponse{}, nil
}

func (s *AccountService) SetPassword(ctx context.Context, request *accountpb.SetPasswordRequest) (*accountpb.SetPasswordResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, accountError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, loginSession, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.SetPassword(ctx, user.GetUserId(), loginSession.ID, request.GetNewPassword()); err != nil {
		return nil, accountError(err)
	}
	deadline := s.manager.Deadline(ctx)
	if err := s.manager.RenewToken(ctx); err != nil {
		return nil, accountError(err)
	}
	s.manager.SetDeadline(ctx, deadline)
	return &accountpb.SetPasswordResponse{}, nil
}

func (s *AccountService) DeleteAccount(ctx context.Context, request *accountpb.DeleteAccountRequest) (*accountpb.DeleteAccountResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, accountError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, loginSession, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.DeleteAccount(ctx, user.GetUserId(), loginSession, request.GetCurrentPassword(), request.GetConfirmEmail()); err != nil {
		return nil, accountError(err)
	}
	if err := s.manager.Destroy(ctx); err != nil {
		return nil, accountError(err)
	}
	return &accountpb.DeleteAccountResponse{}, nil
}

func (s *AccountService) ListAuthorizedApps(
	ctx context.Context,
	_ *accountpb.ListAuthorizedAppsRequest,
) (*accountpb.ListAuthorizedAppsResponse, error) {
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	apps, err := s.account.ListAuthorizedApps(ctx, user.GetUserId())
	if err != nil {
		return nil, accountError(err)
	}
	return &accountpb.ListAuthorizedAppsResponse{Applications: apps}, nil
}

func (s *AccountService) RevokeAuthorizedApp(
	ctx context.Context,
	request *accountpb.RevokeAuthorizedAppRequest,
) (*accountpb.RevokeAuthorizedAppResponse, error) {
	clientID := strings.TrimSpace(request.GetClientId())
	if clientID == "" {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "client_id is required")
	}
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.RevokeAuthorizedApp(ctx, user.GetUserId(), clientID); err != nil {
		return nil, accountError(err)
	}
	return &accountpb.RevokeAuthorizedAppResponse{}, nil
}

func (s *AccountService) ListExternalIdentities(
	ctx context.Context,
	_ *accountpb.ListExternalIdentitiesRequest,
) (*accountpb.ListExternalIdentitiesResponse, error) {
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	identities, available, err := s.account.ListExternalIdentities(ctx, user.GetUserId())
	if err != nil {
		return nil, accountError(err)
	}
	return &accountpb.ListExternalIdentitiesResponse{
		Identities:         identities,
		AvailableProviders: available,
	}, nil
}

func (s *AccountService) UnlinkExternalIdentity(
	ctx context.Context,
	request *accountpb.UnlinkExternalIdentityRequest,
) (*accountpb.UnlinkExternalIdentityResponse, error) {
	idpID := strings.TrimSpace(request.GetIdpId())
	if idpID == "" {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "idp_id is required")
	}
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.UnlinkExternalIdentity(ctx, user.GetUserId(), idpID); err != nil {
		return nil, accountError(err)
	}
	return &accountpb.UnlinkExternalIdentityResponse{}, nil
}

func mergeProfile(current, requested *userpb.UserProfile, mask *fieldmaskpb.FieldMask) (*userpb.UserProfile, error) {
	if requested == nil {
		return nil, fmt.Errorf("profile is required")
	}
	if mask == nil || len(mask.Paths) == 0 {
		return requested, nil
	}
	merged := current
	if merged == nil {
		merged = new(userpb.UserProfile)
	}
	for _, path := range mask.Paths {
		switch userpb.UserUpdateFields.Profile.String() + "." + path {
		case userpb.UserUpdateFields.ProfileName.String():
			merged.Name = requested.Name
		case userpb.UserUpdateFields.ProfileGivenName.String():
			merged.GivenName = requested.GivenName
		case userpb.UserUpdateFields.ProfileFamilyName.String():
			merged.FamilyName = requested.FamilyName
		case userpb.UserUpdateFields.ProfileNickname.String():
			merged.Nickname = requested.Nickname
		case userpb.UserUpdateFields.ProfilePreferredUsername.String():
			merged.PreferredUsername = requested.PreferredUsername
		case userpb.UserUpdateFields.ProfilePicture.String():
			merged.Picture = requested.Picture
		case userpb.UserUpdateFields.ProfileLocale.String():
			merged.Locale = requested.Locale
		default:
			return nil, fmt.Errorf("unsupported profile field %q", path)
		}
	}
	return merged, nil
}

func accountError(err error) error {
	switch {
	case errors.Is(err, biz.ErrInvalidToken):
		return accountpb.ErrorAccountErrorReasonInvalidToken("token is invalid").WithCause(err)
	case errors.Is(err, biz.ErrTokenExpired):
		return accountpb.ErrorAccountErrorReasonTokenExpired("token is expired").WithCause(err)
	case errors.Is(err, biz.ErrInvalidCredentials):
		return accountpb.ErrorAccountErrorReasonInvalidPassword("password verification failed").WithCause(err)
	case errors.Is(err, biz.ErrInvalidPassword):
		return accountpb.ErrorAccountErrorReasonInvalidPassword("password does not meet policy").WithCause(err)
	case errors.Is(err, biz.ErrEmailAlreadyExists):
		return accountpb.ErrorAccountErrorReasonEmailAlreadyRegistered("email is already registered").WithCause(err)
	case errors.Is(err, biz.ErrAccountInvalidState), errors.Is(err, biz.ErrUserInvalidState):
		return accountpb.ErrorAccountErrorReasonInvalidState("account state has changed").WithCause(err)
	case errors.Is(err, biz.ErrLastLoginMethod):
		return accountpb.ErrorAccountErrorReasonLastLoginMethod("cannot unlink the sole login method").WithCause(err)
	case errors.Is(err, biz.ErrIdentityAlreadyLinked):
		return accountpb.ErrorAccountErrorReasonIdentityAlreadyLinked("external identity is already linked").WithCause(err)
	case errors.Is(err, biz.ErrReauthRequired):
		return accountpb.ErrorAccountErrorReasonReauthRequired("recent authentication is required").WithCause(err)
	case errors.Is(err, biz.ErrInvalidConfirmEmail):
		return accountpb.ErrorAccountErrorReasonInvalidConfirmEmail("confirmation email does not match primary email").WithCause(err)
	case errors.Is(err, biz.ErrProfileEtagMismatch):
		return kerrors.New(409, "ETAG_MISMATCH", "profile was modified by another request").WithCause(err)
	case errors.Is(err, biz.ErrUnauthenticated),
		errors.Is(err, biz.ErrNotFound),
		errors.Is(err, biz.ErrSessionRevoked),
		errors.Is(err, biz.ErrUserDisabled),
		errors.Is(err, biz.ErrUserNotActive),
		errors.Is(err, biz.ErrRequiredActionPending):
		return accountpb.ErrorAccountErrorReasonUnauthenticated("authentication required").WithCause(err)
	default:
		return kerrors.InternalServer("IAM account operation failed", "account operation failed").WithCause(err)
	}
}
