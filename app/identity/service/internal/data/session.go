package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/authflow"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/loginsession"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthaccesstoken"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthrefreshtoken"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/oauthtokensession"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent/predicate"
)

type sessionRepository struct{ ent *entmodel.Client }

func NewSessionRepository(data *Data) (biz.SessionRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("session repository: data is nil")
	}
	return &sessionRepository{ent: data.ent}, nil
}

func (repo *sessionRepository) Find(ctx context.Context, id string) (*biz.LoginSession, error) {
	entity, err := repo.ent.LoginSession.Get(ctx, id)
	if err != nil {
		return nil, translateEntError(err)
	}
	return toSession(entity), nil
}

func (repo *sessionRepository) Revoke(ctx context.Context, id string, now time.Time) error {
	if now.IsZero() {
		now = time.Now()
	}
	login, err := repo.ent.LoginSession.Get(ctx, id)
	if entmodel.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return translateEntError(err)
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		if _, err := lockUser(ctx, tx, login.UserID); err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return nil
			}
			return err
		}
		if _, err := tx.LoginSession.Update().Where(loginsession.IDEQ(id), loginsession.RevokedTimeIsNil()).SetRevokedTime(now).Save(ctx); err != nil {
			return translateEntError(err)
		}
		return revokeOAuthSessions(ctx, tx, now, oauthtokensession.LoginSessionIDEQ(id))
	})
}

func (repo *sessionRepository) RevokeAll(ctx context.Context, userID string, now time.Time) error {
	if userID == "" {
		return fmt.Errorf("revoke all sessions: user ID is required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		if _, err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		if err := revokeUserSessions(ctx, tx, userID, "", now); err != nil {
			return err
		}
		_, err := tx.OAuthAccessToken.Update().Where(
			oauthaccesstoken.ActorTypeEQ(oauthaccesstoken.ActorTypeHuman),
			oauthaccesstoken.SubjectEQ(userID),
			oauthaccesstoken.RevokedTimeIsNil(),
		).SetRevokedTime(now).Save(ctx)
		return translateEntError(err)
	})
}

func insertLoginSession(ctx context.Context, tx *entmodel.Tx, userID string, amr []string, now time.Time) (*biz.LoginSession, error) {
	normalizedAMR := biz.NormalizeAMR(amr)
	if len(normalizedAMR) == 0 {
		return nil, fmt.Errorf("insert login session: AMR is required")
	}
	id, err := biz.NewUserID()
	if err != nil {
		return nil, err
	}
	login, err := tx.LoginSession.Create().
		SetID(id).
		SetUserID(userID).
		SetAmr(normalizedAMR).
		SetCreateTime(now).
		Save(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return toSession(login), nil
}

func revokeUserSessions(ctx context.Context, tx *entmodel.Tx, userID, keepID string, now time.Time) error {
	return revokeUserSessionsAndFlows(ctx, tx, userID, keepID, "", now)
}

func revokeUserSessionsAndFlows(ctx context.Context, tx *entmodel.Tx, userID, keepID, exceptFlowID string, now time.Time) error {
	update := tx.LoginSession.Update().Where(loginsession.UserIDEQ(userID), loginsession.RevokedTimeIsNil())
	if keepID != "" {
		update.Where(loginsession.IDNEQ(keepID))
	}
	if _, err := update.SetRevokedTime(now).Save(ctx); err != nil {
		return translateEntError(err)
	}
	if err := invalidateUserAuthFlows(ctx, tx, userID, exceptFlowID, now); err != nil {
		return err
	}
	return revokeOAuthSessions(ctx, tx, now, oauthtokensession.UserIDEQ(userID))
}

func invalidateUserAuthFlows(ctx context.Context, tx *entmodel.Tx, userID, exceptFlowID string, now time.Time) error {
	if userID == "" {
		return nil
	}
	update := tx.AuthFlow.Update().Where(
		authflow.UserIDEQ(userID),
		authflow.StatusEQ(authflow.StatusActive),
	)
	if exceptFlowID != "" {
		update.Where(authflow.IDNEQ(exceptFlowID))
	}
	_, err := update.SetStatus(authflow.StatusInvalidated).SetUpdateTime(now).Save(ctx)
	return translateEntError(err)
}

func revokeOAuthSessions(ctx context.Context, tx *entmodel.Tx, now time.Time, predicates ...predicate.OAuthTokenSession) error {
	ids, err := tx.OAuthTokenSession.Query().Where(predicates...).IDs(ctx)
	if err != nil {
		return translateEntError(err)
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.OAuthTokenSession.Update().Where(oauthtokensession.IDIn(ids...), oauthtokensession.RevokedTimeIsNil()).SetRevokedTime(now).Save(ctx); err != nil {
		return translateEntError(err)
	}
	if _, err := tx.OAuthAccessToken.Update().Where(
		oauthaccesstoken.ActorTypeEQ(oauthaccesstoken.ActorTypeHuman),
		oauthaccesstoken.TokenSessionIDIn(ids...),
		oauthaccesstoken.RevokedTimeIsNil(),
	).SetRevokedTime(now).Save(ctx); err != nil {
		return translateEntError(err)
	}
	if _, err := tx.OAuthRefreshToken.Update().Where(oauthrefreshtoken.TokenSessionIDIn(ids...), oauthrefreshtoken.RevokedTimeIsNil()).SetRevokedTime(now).Save(ctx); err != nil {
		return translateEntError(err)
	}
	return nil
}

func toSession(entity *entmodel.LoginSession) *biz.LoginSession {
	return &biz.LoginSession{
		ID:        entity.ID,
		UserID:    entity.UserID,
		AMR:       slices.Clone(entity.Amr),
		AuthTime:  entity.CreateTime,
		RevokedAt: entity.RevokedTime,
	}
}
