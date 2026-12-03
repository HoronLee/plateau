package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	sessions "github.com/Servora-Kit/plateau/security/session"
	"github.com/alexedwards/scs/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

// AccountService exposes public registration, profile and recovery flows.
type AccountService struct {
	identityv1.UnimplementedAccountServiceServer
	account *biz.AccountUsecase
	manager *scs.SessionManager
}

func NewAccountService(account *biz.AccountUsecase, manager *scs.SessionManager) (*AccountService, error) {
	if account == nil || manager == nil {
		return nil, fmt.Errorf("account service: usecase is nil")
	}
	return &AccountService{account: account, manager: manager}, nil
}

func (s *AccountService) Register(ctx context.Context, request *identityv1.RegisterRequest) (*identityv1.RegisterResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	user, err := s.account.Register(ctx, request.GetEmail(), request.GetPassword(), request.GetCapToken(), request.GetProfile())
	if err != nil {
		return nil, accountError(err)
	}
	return &identityv1.RegisterResponse{User: user}, nil
}

func (s *AccountService) VerifyEmail(ctx context.Context, request *identityv1.VerifyEmailRequest) (*identityv1.VerifyEmailResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	user, err := s.account.VerifyEmail(ctx, request.GetToken())
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: user.GetUserId()})
	return &identityv1.VerifyEmailResponse{User: user}, nil
}

func (s *AccountService) ResendVerificationEmail(ctx context.Context, request *identityv1.ResendVerificationEmailRequest) (*identityv1.ResendVerificationEmailResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	if err := s.account.ResendVerification(ctx, request.GetEmail(), request.GetCapToken()); err != nil {
		return nil, accountError(err)
	}
	return &identityv1.ResendVerificationEmailResponse{}, nil
}

func (s *AccountService) RequestPasswordReset(ctx context.Context, request *identityv1.RequestPasswordResetRequest) (*identityv1.RequestPasswordResetResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	if err := s.account.RequestPasswordReset(ctx, request.GetEmail(), request.GetCapToken()); err != nil {
		return nil, accountError(err)
	}
	return &identityv1.RequestPasswordResetResponse{}, nil
}

func (s *AccountService) ConfirmPasswordReset(ctx context.Context, request *identityv1.ConfirmPasswordResetRequest) (*identityv1.ConfirmPasswordResetResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidToken)
	}
	userID, err := s.account.ConfirmPasswordReset(ctx, request.GetToken(), request.GetNewPassword())
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: userID})
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(userID).MustFormat())
	return &identityv1.ConfirmPasswordResetResponse{}, nil
}

func (s *AccountService) GetProfile(ctx context.Context, _ *identityv1.GetProfileRequest) (*identityv1.GetProfileResponse, error) {
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	hasPassword, err := s.account.HasPassword(ctx, user.GetUserId())
	if err != nil {
		return nil, accountError(err)
	}
	return &identityv1.GetProfileResponse{User: user, HasPassword: hasPassword}, nil
}

func (s *AccountService) UpdateProfile(ctx context.Context, request *identityv1.UpdateProfileRequest) (*identityv1.UpdateProfileResponse, error) {
	if request.GetProfile() == nil {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "profile is required")
	}
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	profile, err := mergeProfile(user.GetProfile(), request.GetProfile(), request.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.account.UpdateProfile(ctx, user.GetUserId(), user.GetEtag(), profile)
	if err != nil {
		return nil, accountError(err)
	}
	return &identityv1.UpdateProfileResponse{User: updated}, nil
}

func (s *AccountService) ChangePassword(ctx context.Context, request *identityv1.ChangePasswordRequest) (*identityv1.ChangePasswordResponse, error) {
	if request == nil {
		return nil, accountError(biz.ErrInvalidCredentials)
	}
	user, loginSession, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.ChangePassword(ctx, user.GetUserId(), loginSession.ID, request.GetCurrentPassword(), request.GetNewPassword()); err != nil {
		return nil, accountError(err)
	}
	deadline := s.manager.Deadline(ctx)
	if err := s.manager.RenewToken(ctx); err != nil {
		return nil, accountError(err)
	}
	s.manager.SetDeadline(ctx, deadline)
	return &identityv1.ChangePasswordResponse{}, nil
}

func (s *AccountService) SetPassword(ctx context.Context, request *identityv1.SetPasswordRequest) (*identityv1.SetPasswordResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, accountError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, loginSession, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.SetPassword(ctx, user.GetUserId(), loginSession.ID, request.GetNewPassword()); err != nil {
		return nil, accountError(err)
	}
	deadline := s.manager.Deadline(ctx)
	if err := s.manager.RenewToken(ctx); err != nil {
		return nil, accountError(err)
	}
	s.manager.SetDeadline(ctx, deadline)
	return &identityv1.SetPasswordResponse{}, nil
}

func (s *AccountService) DeleteAccount(ctx context.Context, request *identityv1.DeleteAccountRequest) (*identityv1.DeleteAccountResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, accountError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, loginSession, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.DeleteAccount(ctx, user.GetUserId(), loginSession, request.GetCurrentPassword(), request.GetConfirmEmail()); err != nil {
		return nil, accountError(err)
	}
	if err := s.manager.Destroy(ctx); err != nil {
		return nil, accountError(err)
	}
	return &identityv1.DeleteAccountResponse{}, nil
}

func (s *AccountService) ListAuthorizedApps(
	ctx context.Context,
	_ *identityv1.ListAuthorizedAppsRequest,
) (*identityv1.ListAuthorizedAppsResponse, error) {
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	apps, err := s.account.ListAuthorizedApps(ctx, user.GetUserId())
	if err != nil {
		return nil, accountError(err)
	}
	return &identityv1.ListAuthorizedAppsResponse{Applications: apps}, nil
}

func (s *AccountService) RevokeAuthorizedApp(
	ctx context.Context,
	request *identityv1.RevokeAuthorizedAppRequest,
) (*identityv1.RevokeAuthorizedAppResponse, error) {
	clientID := strings.TrimSpace(request.GetClientId())
	if clientID == "" {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "client_id is required")
	}
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.RevokeAuthorizedApp(ctx, user.GetUserId(), clientID); err != nil {
		return nil, accountError(err)
	}
	return &identityv1.RevokeAuthorizedAppResponse{}, nil
}

func (s *AccountService) ListExternalIdentities(
	ctx context.Context,
	_ *identityv1.ListExternalIdentitiesRequest,
) (*identityv1.ListExternalIdentitiesResponse, error) {
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	identities, available, err := s.account.ListExternalIdentities(ctx, user.GetUserId())
	if err != nil {
		return nil, accountError(err)
	}
	return &identityv1.ListExternalIdentitiesResponse{
		Identities:         identities,
		AvailableProviders: available,
	}, nil
}

func (s *AccountService) UnlinkExternalIdentity(
	ctx context.Context,
	request *identityv1.UnlinkExternalIdentityRequest,
) (*identityv1.UnlinkExternalIdentityResponse, error) {
	idpID := strings.TrimSpace(request.GetIdpId())
	if idpID == "" {
		return nil, kerrors.New(400, "INVALID_ARGUMENT", "idp_id is required")
	}
	user, _, err := authn.From(ctx)
	if err != nil {
		return nil, accountError(err)
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	if err := s.account.UnlinkExternalIdentity(ctx, user.GetUserId(), idpID); err != nil {
		return nil, accountError(err)
	}
	return &identityv1.UnlinkExternalIdentityResponse{}, nil
}

func mergeProfile(current, requested *identityv1.UserProfile, mask *fieldmaskpb.FieldMask) (*identityv1.UserProfile, error) {
	if requested == nil {
		return nil, fmt.Errorf("profile is required")
	}
	if mask == nil || len(mask.Paths) == 0 {
		return requested, nil
	}
	merged := current
	if merged == nil {
		merged = new(identityv1.UserProfile)
	}
	for _, path := range mask.Paths {
		switch identityv1.UserUpdateFields.Profile.String() + "." + path {
		case identityv1.UserUpdateFields.ProfileName.String():
			merged.Name = requested.Name
		case identityv1.UserUpdateFields.ProfileGivenName.String():
			merged.GivenName = requested.GivenName
		case identityv1.UserUpdateFields.ProfileFamilyName.String():
			merged.FamilyName = requested.FamilyName
		case identityv1.UserUpdateFields.ProfileNickname.String():
			merged.Nickname = requested.Nickname
		case identityv1.UserUpdateFields.ProfilePreferredUsername.String():
			merged.PreferredUsername = requested.PreferredUsername
		case identityv1.UserUpdateFields.ProfilePicture.String():
			merged.Picture = requested.Picture
		case identityv1.UserUpdateFields.ProfileLocale.String():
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
		return identityv1.ErrorAccountErrorReasonInvalidToken("token is invalid").WithCause(err)
	case errors.Is(err, biz.ErrTokenExpired):
		return identityv1.ErrorAccountErrorReasonTokenExpired("token is expired").WithCause(err)
	case errors.Is(err, biz.ErrInvalidCredentials):
		return identityv1.ErrorAccountErrorReasonInvalidPassword("password verification failed").WithCause(err)
	case errors.Is(err, biz.ErrInvalidPassword):
		return identityv1.ErrorAccountErrorReasonInvalidPassword("password does not meet policy").WithCause(err)
	case errors.Is(err, biz.ErrEmailAlreadyExists):
		return identityv1.ErrorAccountErrorReasonEmailAlreadyRegistered("email is already registered").WithCause(err)
	case errors.Is(err, biz.ErrAccountInvalidState), errors.Is(err, biz.ErrUserInvalidState):
		return identityv1.ErrorAccountErrorReasonInvalidState("account state has changed").WithCause(err)
	case errors.Is(err, biz.ErrLastLoginMethod):
		return identityv1.ErrorAccountErrorReasonLastLoginMethod("cannot unlink the sole login method").WithCause(err)
	case errors.Is(err, biz.ErrIdentityAlreadyLinked):
		return identityv1.ErrorAccountErrorReasonIdentityAlreadyLinked("external identity is already linked").WithCause(err)
	case errors.Is(err, biz.ErrReauthRequired):
		return identityv1.ErrorAccountErrorReasonReauthRequired("recent authentication is required").WithCause(err)
	case errors.Is(err, biz.ErrInvalidConfirmEmail):
		return identityv1.ErrorAccountErrorReasonInvalidConfirmEmail("confirmation email does not match primary email").WithCause(err)
	case errors.Is(err, biz.ErrProfileEtagMismatch):
		return kerrors.New(409, "ETAG_MISMATCH", "profile was modified by another request").WithCause(err)
	case errors.Is(err, biz.ErrUnauthenticated),
		errors.Is(err, biz.ErrNotFound),
		errors.Is(err, biz.ErrSessionRevoked),
		errors.Is(err, biz.ErrUserDisabled),
		errors.Is(err, biz.ErrUserNotActive),
		errors.Is(err, biz.ErrRequiredActionPending):
		return identityv1.ErrorAccountErrorReasonUnauthenticated("authentication required").WithCause(err)
	default:
		return kerrors.InternalServer("identity account operation failed", "account operation failed").WithCause(err)
	}
}
