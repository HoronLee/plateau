package biz

import (
	"context"
	"errors"
	"fmt"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security/password"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

var (
	ErrUserInvalidState = errors.New("user lifecycle state is invalid")
	ErrUserEtagMismatch = errors.New("user etag does not match")
)

// DeleteAccountProof binds self-service soft deletion to a verified credential or recent federated session.
type DeleteAccountProof struct {
	LoginID        string
	PasswordHash   string
	Passwordless   bool
	MaxAuthAge     time.Duration
	CanonicalEmail string
}

// UserRepo is the user persistence port shared by account, authentication and admin CRUD.
type UserRepo interface {
	Create(context.Context, *identityv1.User, string, string) (*identityv1.User, error)
	FindByEmail(context.Context, string) (*identityv1.User, error)
	FindByEmailIncludingDeleted(context.Context, string) (*identityv1.User, error)
	Get(context.Context, string) (*identityv1.User, error)
	UpdateProfile(context.Context, string, string, *identityv1.UserProfile) (*identityv1.User, error)
	UpdateStatus(context.Context, string, string, identityv1.UserStatus, time.Time) (*identityv1.User, error)
	GetUser(context.Context, identityv1.UserName) (*identityv1.User, error)
	ListUsers(context.Context, corecrud.ListQuery, bool) (corecrud.ListResult[*identityv1.User], error)
	UpdateUser(context.Context, identityv1.UserName, *identityv1.User, *fieldmaskpb.FieldMask, string) (*identityv1.User, error)
	SoftDelete(context.Context, string, *DeleteAccountProof, time.Time) (*identityv1.User, error)
	Undelete(context.Context, string, time.Time) (*identityv1.User, error)
	Expunge(context.Context, string) error
}

// UserUsecase owns administrator CRUD semantics over the repository port.
type UserUsecase struct {
	account     *AccountUsecase
	users       UserRepo
	credentials CredentialRepo
	sessions    SessionRepo
	now         func() time.Time
}

// NewUserUsecase wires administrator user management and lifecycle side effects.
func NewUserUsecase(account *AccountUsecase, users UserRepo, credentials CredentialRepo, sessions SessionRepo) (*UserUsecase, error) {
	if account == nil || users == nil || credentials == nil || sessions == nil {
		return nil, fmt.Errorf("user: usecase dependency is nil")
	}
	return &UserUsecase{
		account:     account,
		users:       users,
		credentials: credentials,
		sessions:    sessions,
		now:         time.Now,
	}, nil
}

// CreateUser delegates identity creation to AccountUsecase without sending verification mail.
func (uc *UserUsecase) CreateUser(ctx context.Context, name identityv1.UserName, prepared corecrud.PreparedCreate[*identityv1.User], plaintextPassword string, requirePasswordChange bool) (*identityv1.User, error) {
	resource := prepared.Resource()
	return uc.account.CreatePendingUser(ctx, name.User, resource.GetEmail(), plaintextPassword, resource.GetProfile(), requirePasswordChange)
}

// SendUserVerificationEmail sends a verification email for an eligible pending user.
func (uc *UserUsecase) SendUserVerificationEmail(ctx context.Context, name identityv1.UserName) error {
	return uc.account.SendUserVerificationEmail(ctx, name.User)
}

func (uc *UserUsecase) GetUser(ctx context.Context, name identityv1.UserName) (*identityv1.User, error) {
	return uc.users.GetUser(ctx, name)
}

func (uc *UserUsecase) ListUsers(ctx context.Context, query corecrud.ListQuery, showDeleted bool) (corecrud.ListResult[*identityv1.User], error) {
	return uc.users.ListUsers(ctx, query, showDeleted)
}

func (uc *UserUsecase) UpdateUser(ctx context.Context, name identityv1.UserName, prepared corecrud.PreparedUpdate[*identityv1.User]) (*identityv1.User, error) {
	expectedEtag := prepared.Etag()
	if expectedEtag == "" {
		return nil, ErrUserEtagMismatch
	}
	current, err := uc.users.Get(ctx, name.User)
	if err != nil {
		return nil, err
	}
	if err := prepared.ValidateImmutable(current); err != nil {
		return nil, err
	}
	updated, err := uc.users.UpdateUser(ctx, name, prepared.Resource(), prepared.WriteMask(), expectedEtag)
	if errors.Is(err, ErrMutationMiss) {
		return nil, ErrUserEtagMismatch
	}
	return updated, err
}

func (uc *UserUsecase) DisableUser(ctx context.Context, name identityv1.UserName, expectedEtag string) (*identityv1.User, error) {
	return uc.updateStatus(ctx, name, expectedEtag, identityv1.UserStatus_USER_STATUS_DISABLED)
}

func (uc *UserUsecase) EnableUser(ctx context.Context, name identityv1.UserName, expectedEtag string) (*identityv1.User, error) {
	return uc.updateStatus(ctx, name, expectedEtag, identityv1.UserStatus_USER_STATUS_ACTIVE)
}

func (uc *UserUsecase) updateStatus(ctx context.Context, name identityv1.UserName, expectedEtag string, status identityv1.UserStatus) (*identityv1.User, error) {
	current, err := uc.users.Get(ctx, name.User)
	if err != nil {
		return nil, err
	}
	if status == identityv1.UserStatus_USER_STATUS_ACTIVE && current.GetStatus() != identityv1.UserStatus_USER_STATUS_DISABLED {
		return nil, ErrUserInvalidState
	}
	if expectedEtag != "" && expectedEtag != current.GetEtag() {
		return nil, ErrUserEtagMismatch
	}

	updated, err := uc.users.UpdateStatus(ctx, name.User, current.GetEtag(), status, uc.now())
	if errors.Is(err, ErrMutationMiss) {
		return nil, ErrUserEtagMismatch
	}
	return updated, err
}

// SetUserPassword replaces the target user's password and revokes all user sessions without altering verification or required actions.
func (uc *UserUsecase) SetUserPassword(ctx context.Context, name identityv1.UserName, newPassword string) error {
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	if _, err := uc.users.Get(ctx, name.User); err != nil {
		return err
	}
	hash, err := password.Hash(newPassword)
	if err != nil {
		return fmt.Errorf("hash user password: %w", err)
	}
	return uc.credentials.SetPasswordAndRevokeSessions(ctx, name.User, hash, uc.now())
}

// RevokeUserSessions revokes all identity login sessions and associated OAuth sessions for a non-deleted user.
func (uc *UserUsecase) RevokeUserSessions(ctx context.Context, name identityv1.UserName) error {
	return uc.sessions.RevokeAll(ctx, name.User, uc.now())
}

// DeleteUser soft-deletes a non-deleted user by current stored state.
func (uc *UserUsecase) DeleteUser(ctx context.Context, name identityv1.UserName) (*identityv1.User, error) {
	return uc.users.SoftDelete(ctx, name.User, nil, uc.now())
}

// UndeleteUser restores a soft-deleted user without reviving revoked sessions or consumed tokens.
func (uc *UserUsecase) UndeleteUser(ctx context.Context, name identityv1.UserName) (*identityv1.User, error) {
	return uc.users.Undelete(ctx, name.User, uc.now())
}

// ExpungeUser permanently deletes a soft-deleted user and all owned Identity/OAuth records.
func (uc *UserUsecase) ExpungeUser(ctx context.Context, name identityv1.UserName) error {
	return uc.users.Expunge(ctx, name.User)
}

// UserStatusToStorage maps Proto UserStatus to canonical storage string.
func UserStatusToStorage(value identityv1.UserStatus) (string, error) {
	switch value {
	case identityv1.UserStatus_USER_STATUS_PENDING_EMAIL_VERIFICATION:
		return UserStatusPendingVerification, nil
	case identityv1.UserStatus_USER_STATUS_ACTIVE:
		return UserStatusActive, nil
	case identityv1.UserStatus_USER_STATUS_DISABLED:
		return UserStatusDisabled, nil
	default:
		return "", fmt.Errorf("%w: unsupported user status %v", ErrUserInvalidState, value)
	}
}

// UserStatusFromStorage maps canonical storage string to Proto UserStatus.
func UserStatusFromStorage(value string) (identityv1.UserStatus, error) {
	switch value {
	case UserStatusPendingVerification:
		return identityv1.UserStatus_USER_STATUS_PENDING_EMAIL_VERIFICATION, nil
	case UserStatusActive:
		return identityv1.UserStatus_USER_STATUS_ACTIVE, nil
	case UserStatusDisabled:
		return identityv1.UserStatus_USER_STATUS_DISABLED, nil
	default:
		return identityv1.UserStatus_USER_STATUS_UNSPECIFIED, fmt.Errorf("unknown stored user status %q", value)
	}
}
