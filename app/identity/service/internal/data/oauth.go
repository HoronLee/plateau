package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthaccesstoken"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthauthorizationcode"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthconsent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthrefreshtoken"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthtokensession"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oidcauthorizationrequest"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc/cimd"
	"github.com/HoronLee/plateau/security"
)

type oauthRepository struct {
	ent  *entmodel.Client
	cimd *cimd.Resolver
}

func NewOAuthRepository(data *Data) (biz.OAuthRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("OAuth repository: client is nil")
	}
	return &oauthRepository{ent: data.ent, cimd: data.cimd}, nil
}

func (repo *oauthRepository) CompleteAuthorizationRequest(
	ctx context.Context,
	requestID, userID, loginID, ownerHash string,
	now time.Time,
) (bool, error) {
	if requestID == "" || userID == "" || loginID == "" {
		return false, biz.ErrOAuthGrantInvalid
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	var needsConsent bool
	err := inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockUser(ctx, tx, userID)
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return biz.ErrOAuthGrantInvalid
			}
			return err
		}
		if current.Status != biz.UserStatusActive || len(current.RequiredActions) > 0 {
			return biz.ErrOAuthGrantInvalid
		}
		if _, err := ensureVerifiedEmail(ctx, tx, userID); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrOAuthGrantInvalid
			}
			return err
		}
		login, err := tx.LoginSession.Get(ctx, loginID)
		if entmodel.IsNotFound(err) {
			return biz.ErrOAuthGrantInvalid
		}
		if err != nil {
			return translateEntError(err)
		}
		if login.UserID != userID || login.RevokedTime != nil {
			return biz.ErrOAuthGrantInvalid
		}
		amr := biz.NormalizeAMR(login.Amr)
		if len(amr) == 0 {
			return biz.ErrOAuthGrantInvalid
		}
		req, err := tx.OIDCAuthorizationRequest.Query().
			Where(
				oidcauthorizationrequest.IDEQ(requestID),
				oidcauthorizationrequest.DoneEQ(false),
				oidcauthorizationrequest.ExpiresTimeGT(now),
			).
			Only(ctx)
		if entmodel.IsNotFound(err) {
			return biz.ErrOAuthGrantInvalid
		}
		if err != nil {
			return translateEntError(err)
		}
		trusted, err := ensureActiveOAuthClientTx(ctx, tx, repo.cimd, req.ClientID)
		if err != nil {
			return err
		}
		if !trusted {
			required, err := consentRequiredTx(ctx, tx, req, req.ClientID, userID)
			if err != nil {
				return err
			}
			if required {
				if ownerHash == "" {
					return biz.ErrOAuthGrantInvalid
				}
				updated, err := tx.OIDCAuthorizationRequest.Update().
					Where(
						oidcauthorizationrequest.IDEQ(requestID),
						oidcauthorizationrequest.DoneEQ(false),
						oidcauthorizationrequest.ExpiresTimeGT(now),
					).
					SetConsentOwnerHash(ownerHash).
					Save(ctx)
				if err != nil {
					return translateEntError(err)
				}
				if updated != 1 {
					return biz.ErrOAuthGrantInvalid
				}
				needsConsent = true
				return nil
			}
		}
		updated, err := tx.OIDCAuthorizationRequest.Update().
			Where(
				oidcauthorizationrequest.IDEQ(requestID),
				oidcauthorizationrequest.DoneEQ(false),
				oidcauthorizationrequest.ExpiresTimeGT(now),
			).
			SetSubject(userID).
			SetLoginSessionID(loginID).
			SetAuthTime(login.CreateTime.UTC()).
			SetAmr(amr).
			SetDone(true).
			Save(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if updated != 1 {
			return biz.ErrOAuthGrantInvalid
		}
		return nil
	})
	return needsConsent, err
}

func consentRequiredTx(
	ctx context.Context,
	tx *entmodel.Tx,
	req *entmodel.OIDCAuthorizationRequest,
	clientID, userID string,
) (bool, error) {
	approvedByCurrentUser := req.ConsentApproved && derefString(req.Subject) == userID
	if slices.Contains(req.Prompt, "consent") && !approvedByCurrentUser {
		return true, nil
	}
	consent, err := tx.OAuthConsent.Query().
		Where(
			oauthconsent.UserIDEQ(userID),
			oauthconsent.ClientIDEQ(clientID),
		).
		Only(ctx)
	if entmodel.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, translateEntError(err)
	}
	for _, scope := range req.Scopes {
		if !slices.Contains(consent.GrantedScopes, scope) {
			return true, nil
		}
	}
	return false, nil
}

func (repo *oauthRepository) SaveAuthorizationCode(ctx context.Context, requestID, codeID, codeHash string, now, expires time.Time) error {
	if requestID == "" || codeID == "" || codeHash == "" {
		return biz.ErrOAuthGrantInvalid
	}
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	expires = expires.UTC()
	initialRequest, err := repo.ent.OIDCAuthorizationRequest.Query().
		Where(
			oidcauthorizationrequest.IDEQ(requestID),
			oidcauthorizationrequest.DoneEQ(true),
			oidcauthorizationrequest.ExpiresTimeGT(now),
		).
		Only(ctx)
	if entmodel.IsNotFound(err) {
		return biz.ErrOAuthGrantInvalid
	}
	if err != nil {
		return translateEntError(err)
	}
	if initialRequest.Subject == nil || *initialRequest.Subject == "" || initialRequest.LoginSessionID == nil || *initialRequest.LoginSessionID == "" {
		return biz.ErrOAuthGrantInvalid
	}
	subject := *initialRequest.Subject
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockUser(ctx, tx, subject)
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return biz.ErrOAuthGrantInvalid
			}
			return err
		}
		if current.Status != biz.UserStatusActive || len(current.RequiredActions) > 0 {
			return biz.ErrOAuthGrantInvalid
		}
		if _, err := ensureVerifiedEmail(ctx, tx, subject); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrOAuthGrantInvalid
			}
			return err
		}
		request, err := tx.OIDCAuthorizationRequest.Get(ctx, requestID)
		if entmodel.IsNotFound(err) {
			return biz.ErrOAuthGrantInvalid
		}
		if err != nil {
			return translateEntError(err)
		}
		if !request.Done || !request.ExpiresTime.After(now) || request.Subject == nil || *request.Subject != subject || request.LoginSessionID == nil || *request.LoginSessionID == "" {
			return biz.ErrOAuthGrantInvalid
		}
		if _, err := ensureActiveOAuthClientTx(ctx, tx, repo.cimd, request.ClientID); err != nil {
			return err
		}
		login, err := tx.LoginSession.Get(ctx, *request.LoginSessionID)
		if entmodel.IsNotFound(err) {
			return biz.ErrOAuthGrantInvalid
		}
		if err != nil {
			return translateEntError(err)
		}
		if login.UserID != subject || login.RevokedTime != nil {
			return biz.ErrOAuthGrantInvalid
		}
		_, err = tx.OAuthAuthorizationCode.Create().
			SetID(codeID).
			SetAuthorizationRequestID(request.ID).
			SetCodeHash(codeHash).
			SetClientID(request.ClientID).
			SetSubject(subject).
			SetRedirectURI(request.RedirectURI).
			SetScopes(slices.Clone(request.Scopes)).
			SetPkceChallenge(request.PkceChallenge).
			SetPkceChallengeMethod(request.PkceChallengeMethod).
			SetExpiresTime(expires).
			Save(ctx)
		return translateEntError(err)
	})
}

func (repo *oauthRepository) Issue(ctx context.Context, grant biz.OAuthGrant, issue biz.OAuthTokenIssue) error {
	var replay bool
	err := inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		if grant.Service {
			return issueServiceToken(ctx, tx, grant, issue)
		}
		current, err := lockUser(ctx, tx, grant.Subject)
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return biz.ErrOAuthGrantInvalid
			}
			return err
		}
		if current.Status != biz.UserStatusActive || len(current.RequiredActions) > 0 {
			return biz.ErrOAuthGrantInvalid
		}
		if _, err := ensureVerifiedEmail(ctx, tx, grant.Subject); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrOAuthGrantInvalid
			}
			return err
		}
		if _, err := ensureActiveOAuthClientTx(ctx, tx, repo.cimd, grant.ClientID); err != nil {
			return err
		}
		var confidentialClient bool
		if !repo.cimd.IsClientID(grant.ClientID) {
			if oauthClient, clientErr := tx.OAuthClient.Get(ctx, grant.ClientID); clientErr == nil {
				confidentialClient = oauthClient.TokenEndpointAuthMethod != biz.AuthMethodNone
			}
		}
		loginID := grant.LoginID
		sessionID, familyID, parentID := grant.TokenSessionID, "", ""
		if sessionID != "" {
			session, err := tx.OAuthTokenSession.Get(ctx, sessionID)
			if err != nil {
				return err
			}
			if session.UserID != grant.Subject || session.ClientID != grant.ClientID || session.RevokedTime != nil {
				return biz.ErrOAuthGrantInvalid
			}
			loginID, familyID = session.LoginSessionID, session.RefreshFamilyID
			token, err := tx.OAuthRefreshToken.Get(ctx, grant.RefreshTokenID)
			if err != nil {
				return err
			}
			if token.TokenSessionID != sessionID {
				return biz.ErrOAuthGrantInvalid
			}
			if token.ConsumedTime != nil {
				allowConcurrent := false
				if confidentialClient && issue.IssuedAt.UTC().Sub(token.ConsumedTime.UTC()) <= biz.ConcurrentRefreshGraceWindow {
					childConsumed, childErr := tx.OAuthRefreshToken.Query().
						Where(
							oauthrefreshtoken.ParentTokenIDEQ(token.ID),
							oauthrefreshtoken.ConsumedTimeNotNil(),
						).
						Exist(ctx)
					if childErr != nil {
						return childErr
					}
					allowConcurrent = !childConsumed
				}
				if !allowConcurrent {
					replay = true
					return revokeOAuthSessions(ctx, tx, issue.IssuedAt, oauthtokensession.IDEQ(sessionID))
				}
			}
			if token.RevokedTime != nil || !token.ExpiresTime.After(issue.IssuedAt) {
				return biz.ErrOAuthGrantInvalid
			}
			for _, scope := range grant.Scopes {
				if !slices.Contains(session.Scopes, scope) {
					return biz.ErrOAuthGrantInvalid
				}
			}
			parentID = token.ID
			if token.ConsumedTime == nil {
				if _, err := tx.OAuthRefreshToken.UpdateOneID(token.ID).SetConsumedTime(issue.IssuedAt).Save(ctx); err != nil {
					return err
				}
			}
			if _, err := tx.OAuthTokenSession.UpdateOneID(sessionID).SetScopes(grant.Scopes).Save(ctx); err != nil {
				return err
			}
		} else {
			code, err := tx.OAuthAuthorizationCode.Get(ctx, grant.CodeID)
			if err != nil {
				return err
			}
			if code.ConsumedTime != nil || !code.ExpiresTime.After(issue.IssuedAt) || code.Subject != grant.Subject || code.ClientID != grant.ClientID {
				return biz.ErrOAuthGrantInvalid
			}
			request, err := tx.OIDCAuthorizationRequest.Get(ctx, code.AuthorizationRequestID)
			if err != nil {
				return err
			}
			if !request.Done || request.LoginSessionID == nil || *request.LoginSessionID != loginID {
				return biz.ErrOAuthGrantInvalid
			}
			sessionID, err = biz.NewUserID()
			if err != nil {
				return err
			}
			familyID, err = biz.NewUserID()
			if err != nil {
				return err
			}
			if _, err := tx.OAuthAuthorizationCode.UpdateOneID(code.ID).Where(oauthauthorizationcode.ConsumedTimeIsNil()).SetConsumedTime(issue.IssuedAt).SetTokenSessionID(sessionID).Save(ctx); err != nil {
				return err
			}
		}
		login, err := tx.LoginSession.Get(ctx, loginID)
		if err != nil {
			return err
		}
		if login.RevokedTime != nil || login.UserID != grant.Subject {
			return biz.ErrOAuthGrantInvalid
		}
		if grant.TokenSessionID == "" {
			resources := slices.Clone(grant.Resources)
			if resources == nil {
				resources = []string{}
			}
			_, err := tx.OAuthTokenSession.Create().SetID(sessionID).SetUserID(grant.Subject).SetClientID(grant.ClientID).
				SetLoginSessionID(loginID).SetRefreshFamilyID(familyID).SetScopes(grant.Scopes).SetResources(resources).
				SetAuthTime(login.CreateTime).SetAmr(grant.AMR).Save(ctx)
			if err != nil {
				return err
			}
		}
		_, err = tx.OAuthAccessToken.Create().SetID(issue.AccessID).SetTokenSessionID(sessionID).
			SetSubject(grant.Subject).SetClientID(grant.ClientID).SetScopes(grant.Scopes).SetAudiences(grant.Audiences).
			SetIssuedTime(issue.IssuedAt).SetExpiresTime(issue.AccessExpiresAt).Save(ctx)
		if err != nil {
			return err
		}
		if issue.RefreshID != "" {
			builder := tx.OAuthRefreshToken.Create().SetID(issue.RefreshID).SetTokenSessionID(sessionID).SetFamilyID(familyID).
				SetTokenHash(issue.RefreshHash).SetIssuedTime(issue.IssuedAt).SetExpiresTime(issue.RefreshExpiresAt)
			if parentID != "" {
				builder.SetParentTokenID(parentID)
			}
			_, err = builder.Save(ctx)
		}
		return err
	})
	if replay || entmodel.IsNotFound(err) {
		return biz.ErrOAuthGrantInvalid
	}
	return translateEntError(err)
}

func issueServiceToken(ctx context.Context, tx *entmodel.Tx, grant biz.OAuthGrant, issue biz.OAuthTokenIssue) error {
	client, err := tx.OAuthClient.Get(ctx, grant.ClientID)
	if err != nil {
		return err
	}
	expectedSubject := client.ID
	expectedActorType := security.ActorTypeService
	tokenActorType := oauthaccesstoken.ActorTypeService
	if security.ActorType(client.ActorType) == security.ActorTypeServiceAccount {
		if client.SubjectID == nil || *client.SubjectID == "" {
			return biz.ErrOAuthGrantInvalid
		}
		expectedSubject = *client.SubjectID
		expectedActorType = security.ActorTypeServiceAccount
		tokenActorType = oauthaccesstoken.ActorTypeServiceAccount
	}
	if client.Status != biz.ClientStatusActive ||
		(grant.ActorType != "" && grant.ActorType != expectedActorType) ||
		grant.Subject != expectedSubject ||
		issue.RefreshID != "" ||
		!slices.Contains(client.AllowedGrantTypes, biz.GrantTypeClientCredentials) ||
		len(client.Audiences) == 0 ||
		len(grant.Audiences) == 0 {
		return biz.ErrOAuthGrantInvalid
	}
	for _, aud := range grant.Audiences {
		if !slices.Contains(client.Audiences, aud) {
			return biz.ErrOAuthGrantInvalid
		}
	}
	_, err = tx.OAuthAccessToken.Create().SetID(issue.AccessID).SetActorType(tokenActorType).
		SetSubject(expectedSubject).SetClientID(client.ID).SetScopes(grant.Scopes).SetAudiences(slices.Clone(grant.Audiences)).
		SetIssuedTime(issue.IssuedAt).SetExpiresTime(issue.AccessExpiresAt).Save(ctx)
	return err
}

func (repo *oauthRepository) PurgeStaticClient(ctx context.Context, clientID string, now time.Time) error {
	now = now.UTC()
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		current, err := lockOAuthClient(ctx, tx, clientID)
		if errors.Is(err, biz.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.Source != biz.ClientSourceStatic {
			return fmt.Errorf("refusing to purge non-static OAuth client %q", clientID)
		}
		return cascadeRevokeClientTx(ctx, tx, clientID, true, now)
	})
}

func (repo *oauthRepository) RevokeSession(ctx context.Context, sessionID string, now time.Time) error {
	session, err := repo.ent.OAuthTokenSession.Get(ctx, sessionID)
	if entmodel.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		if _, err := lockUser(ctx, tx, session.UserID); err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return nil
			}
			return err
		}
		return revokeOAuthSessions(ctx, tx, now, oauthtokensession.IDEQ(sessionID))
	})
}

func (repo *oauthRepository) RevokeClient(ctx context.Context, userID, clientID string, now time.Time) error {
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		if _, err := lockUser(ctx, tx, userID); err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return nil
			}
			return err
		}
		return revokeOAuthSessions(ctx, tx, now, oauthtokensession.UserIDEQ(userID), oauthtokensession.ClientIDEQ(clientID))
	})
}

func (repo *oauthRepository) RevokeToken(ctx context.Context, tokenID, subject, clientID string, now time.Time) error {
	access, err := repo.ent.OAuthAccessToken.Query().Where(oauthaccesstoken.IDEQ(tokenID), oauthaccesstoken.SubjectEQ(subject), oauthaccesstoken.ClientIDEQ(clientID)).Only(ctx)
	if err == nil {
		if access.ActorType == oauthaccesstoken.ActorTypeService || access.ActorType == oauthaccesstoken.ActorTypeServiceAccount {
			_, err := repo.ent.OAuthAccessToken.UpdateOneID(access.ID).SetRevokedTime(now).Save(ctx)
			return err
		}
		return repo.RevokeSession(ctx, access.TokenSessionID, now)
	}
	if !entmodel.IsNotFound(err) {
		return err
	}
	token, err := repo.ent.OAuthRefreshToken.Query().Where(oauthrefreshtoken.IDEQ(tokenID)).Only(ctx)
	if entmodel.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	session, err := repo.ent.OAuthTokenSession.Get(ctx, token.TokenSessionID)
	if err != nil {
		return err
	}
	if session.ClientID != clientID || session.UserID != subject {
		return nil
	}
	return repo.RevokeSession(ctx, session.ID, now)
}
