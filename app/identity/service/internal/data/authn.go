package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/authenticator"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/loginidentifier"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/loginsession"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/passwordauthenticator"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/user"
	entgomixin "github.com/Servora-Kit/plateau/infra/entgo/mixin"
)

type credentialRepository struct{ ent *entmodel.Client }

func NewCredentialRepository(data *Data) (biz.CredentialRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("credential repository: data is nil")
	}
	return &credentialRepository{ent: data.ent}, nil
}

// lockUser serializes identity changes, authentication flows, and OAuth token commits on a single database row.
func lockUser(ctx context.Context, tx *entmodel.Tx, userID string) (*entmodel.User, error) {
	value, err := tx.User.Query().Where(user.IDEQ(userID), user.DeleteTimeIsNil()).ForUpdate().Only(ctx)
	return value, translateEntError(err)
}

// lockUserIncludingDeleted locks the target User row regardless of soft-delete state.
// Only Undelete, Expunge, and federated pre-checks may call this helper.
func lockUserIncludingDeleted(ctx context.Context, tx *entmodel.Tx, userID string) (*entmodel.User, error) {
	value, err := tx.User.Query().Where(user.IDEQ(userID)).ForUpdate().Only(entgomixin.SkipSoftDelete(ctx))
	return value, translateEntError(err)
}

func ensureVerifiedEmail(ctx context.Context, tx *entmodel.Tx, userID string) (*entmodel.LoginIdentifier, error) {
	identifier, err := tx.LoginIdentifier.Query().Where(
		loginidentifier.UserIDEQ(userID),
		loginidentifier.TypeEQ(biz.LoginIdentifierEmail),
	).Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	if identifier.VerifiedTime == nil {
		return nil, biz.ErrMutationMiss
	}
	return identifier, nil
}

func ensureActivePasswordAuthenticator(ctx context.Context, tx *entmodel.Tx, userID string) (*entmodel.Authenticator, *entmodel.PasswordAuthenticator, error) {
	authEntity, err := tx.Authenticator.Query().Where(
		authenticator.UserIDEQ(userID),
		authenticator.TypeEQ(biz.AuthenticatorPassword),
		authenticator.StateEQ(biz.AuthenticatorActive),
		authenticator.RevokedTimeIsNil(),
	).Only(ctx)
	if err != nil {
		return nil, nil, translateEntError(err)
	}
	passEntity, err := tx.PasswordAuthenticator.Query().Where(
		passwordauthenticator.AuthenticatorIDEQ(authEntity.ID),
	).Only(ctx)
	if err != nil {
		return nil, nil, translateEntError(err)
	}
	return authEntity, passEntity, nil
}

func verifyPasswordCredentialSnapshot(ctx context.Context, tx *entmodel.Tx, expected biz.PasswordCredential) (*entmodel.PasswordAuthenticator, error) {
	if expected.UserID == "" || expected.AuthenticatorID == "" || expected.PasswordAuthenticatorID == "" || expected.PasswordHash == "" {
		return nil, biz.ErrMutationMiss
	}
	if _, err := tx.Authenticator.Query().Where(
		authenticator.IDEQ(expected.AuthenticatorID),
		authenticator.UserIDEQ(expected.UserID),
		authenticator.TypeEQ(biz.AuthenticatorPassword),
		authenticator.StateEQ(biz.AuthenticatorActive),
		authenticator.RevokedTimeIsNil(),
	).Only(ctx); err != nil {
		if entmodel.IsNotFound(err) {
			return nil, biz.ErrMutationMiss
		}
		return nil, translateEntError(err)
	}
	passEntity, err := tx.PasswordAuthenticator.Query().Where(
		passwordauthenticator.IDEQ(expected.PasswordAuthenticatorID),
		passwordauthenticator.AuthenticatorIDEQ(expected.AuthenticatorID),
	).Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, biz.ErrMutationMiss
		}
		return nil, translateEntError(err)
	}
	if passEntity.PasswordHash != expected.PasswordHash {
		return nil, biz.ErrMutationMiss
	}
	return passEntity, nil
}

func (repo *credentialRepository) FindActivePassword(ctx context.Context, userID string) (*biz.PasswordCredential, error) {
	entity, err := repo.ent.Authenticator.Query().Where(
		authenticator.UserIDEQ(userID),
		authenticator.TypeEQ(biz.AuthenticatorPassword),
		authenticator.StateEQ(biz.AuthenticatorActive),
		authenticator.RevokedTimeIsNil(),
	).Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	passwordEntity, err := repo.ent.PasswordAuthenticator.Query().Where(passwordauthenticator.AuthenticatorIDEQ(entity.ID)).Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return &biz.PasswordCredential{
		UserID:                  userID,
		AuthenticatorID:         entity.ID,
		PasswordAuthenticatorID: passwordEntity.ID,
		PasswordHash:            passwordEntity.PasswordHash,
		ChangedTime:             biz.NormalizeTimestamp(passwordEntity.ChangedTime),
	}, nil
}

func (repo *credentialRepository) CreateInitialPassword(
	ctx context.Context,
	userID, keepLoginID, passwordHash string,
	now time.Time,
) error {
	if userID == "" || keepLoginID == "" || passwordHash == "" {
		return fmt.Errorf("create initial password: user ID, session ID, and password hash are required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	etag, err := biz.NewUserID()
	if err != nil {
		return err
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if current.Status != biz.UserStatusActive {
			return biz.ErrUserNotActive
		}
		if len(current.RequiredActions) > 0 {
			return biz.ErrRequiredActionPending
		}
		if _, err := ensureVerifiedEmail(ctx, tx, userID); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrUserNotActive
			}
			return err
		}
		if _, err := tx.LoginSession.Query().Where(
			loginsession.IDEQ(keepLoginID),
			loginsession.UserIDEQ(userID),
			loginsession.RevokedTimeIsNil(),
		).Only(ctx); err != nil {
			if entmodel.IsNotFound(err) {
				return biz.ErrSessionRevoked
			}
			return translateEntError(err)
		}
		exists, err := tx.Authenticator.Query().Where(
			authenticator.UserIDEQ(userID),
			authenticator.TypeEQ(biz.AuthenticatorPassword),
		).Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if exists {
			return biz.ErrUserInvalidState
		}
		authID, err := biz.NewUserID()
		if err != nil {
			return err
		}
		passID, err := biz.NewUserID()
		if err != nil {
			return err
		}
		if _, err := tx.Authenticator.Create().
			SetID(authID).
			SetUserID(userID).
			SetType(biz.AuthenticatorPassword).
			SetState(biz.AuthenticatorActive).
			Save(ctx); err != nil {
			return translateEntError(err)
		}
		if _, err := tx.PasswordAuthenticator.Create().
			SetID(passID).
			SetAuthenticatorID(authID).
			SetPasswordHash(passwordHash).
			SetChangedTime(biz.NormalizeTimestamp(now)).
			Save(ctx); err != nil {
			return translateEntError(err)
		}
		if _, err := tx.User.UpdateOneID(userID).
			Where(user.DeleteTimeIsNil()).
			SetEtag(etag).
			SetUpdateTime(now).
			Save(ctx); err != nil {
			return translateEntError(err)
		}
		return nil
	})
}

func (repo *credentialRepository) ReplacePassword(ctx context.Context, userID, authenticatorID, expectedHash, passwordHash, keepLoginID string, now time.Time) error {
	if now.IsZero() {
		now = time.Now()
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if current.Status != biz.UserStatusActive {
			return biz.ErrUserNotActive
		}
		if len(current.RequiredActions) > 0 {
			return biz.ErrRequiredActionPending
		}
		if _, err := ensureVerifiedEmail(ctx, tx, userID); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrUserNotActive
			}
			return err
		}
		_, err = tx.LoginSession.Query().Where(loginsession.IDEQ(keepLoginID), loginsession.UserIDEQ(userID), loginsession.RevokedTimeIsNil()).Only(ctx)
		if entmodel.IsNotFound(err) {
			return biz.ErrSessionRevoked
		}
		if err != nil {
			return translateEntError(err)
		}
		entity, err := tx.Authenticator.Query().Where(
			authenticator.IDEQ(authenticatorID),
			authenticator.UserIDEQ(userID),
			authenticator.TypeEQ(biz.AuthenticatorPassword),
			authenticator.StateEQ(biz.AuthenticatorActive),
			authenticator.RevokedTimeIsNil(),
		).Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		updated, err := tx.PasswordAuthenticator.Update().Where(
			passwordauthenticator.AuthenticatorIDEQ(entity.ID),
			passwordauthenticator.PasswordHashEQ(expectedHash),
		).SetPasswordHash(passwordHash).SetChangedTime(biz.NormalizeTimestamp(now)).Save(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if updated != 1 {
			return biz.ErrInvalidCredentials
		}
		return revokeUserSessions(ctx, tx, userID, keepLoginID, now)
	})
}

func (repo *credentialRepository) SetPasswordAndRevokeSessions(ctx context.Context, userID, passwordHash string, now time.Time) error {
	if userID == "" || passwordHash == "" {
		return fmt.Errorf("set password: user ID and password hash are required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		authEntity, err := tx.Authenticator.Query().Where(
			authenticator.UserIDEQ(userID),
			authenticator.TypeEQ(biz.AuthenticatorPassword),
		).Only(ctx)
		if err != nil && !entmodel.IsNotFound(err) {
			return translateEntError(err)
		}
		changedAt := biz.NormalizeTimestamp(now)
		if authEntity != nil {
			passEntity, passErr := tx.PasswordAuthenticator.Query().Where(
				passwordauthenticator.AuthenticatorIDEQ(authEntity.ID),
			).Only(ctx)
			if passErr != nil {
				if entmodel.IsNotFound(passErr) {
					return biz.ErrUserInvalidState
				}
				return translateEntError(passErr)
			}
			if _, err := tx.PasswordAuthenticator.UpdateOneID(passEntity.ID).
				SetPasswordHash(passwordHash).
				SetChangedTime(changedAt).
				Save(ctx); err != nil {
				return translateEntError(err)
			}
		} else {
			authID, err := biz.NewUserID()
			if err != nil {
				return err
			}
			passID, err := biz.NewUserID()
			if err != nil {
				return err
			}
			authBuilder := tx.Authenticator.Create().
				SetID(authID).
				SetUserID(userID).
				SetType(biz.AuthenticatorPassword)
			if current.Status == biz.UserStatusDisabled {
				authBuilder.SetState(biz.AuthenticatorDisabled).SetRevokedTime(now)
			} else {
				authBuilder.SetState(biz.AuthenticatorActive)
			}
			if _, err := authBuilder.Save(ctx); err != nil {
				return translateEntError(err)
			}
			if _, err := tx.PasswordAuthenticator.Create().
				SetID(passID).
				SetAuthenticatorID(authID).
				SetPasswordHash(passwordHash).
				SetChangedTime(changedAt).
				Save(ctx); err != nil {
				return translateEntError(err)
			}
		}
		return revokeUserSessions(ctx, tx, userID, "", now)
	})
}
