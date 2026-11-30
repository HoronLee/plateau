package data

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	accountpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/account/v1"
	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/authflow"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/federatedidentity"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/identityprovider"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/loginidentifier"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/loginsession"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/data/ent/user"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/oidc/cimd"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	"github.com/Servora-Kit/plateau/security"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type federatedIdentityRepository struct {
	ent        *entmodel.Client
	cimd       *cimd.Resolver
	userMapper *crudmapper.ResourceMapper[*userpb.User, entmodel.User]
}

// NewFederatedIdentityRepository constructs the Ent-backed FederatedIdentityRepo adapter.
func NewFederatedIdentityRepository(data *Data) (biz.FederatedIdentityRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("federated identity repository: data is nil")
	}
	mapper, err := newUserResourceMapper()
	if err != nil {
		return nil, err
	}
	return &federatedIdentityRepository{
		ent:        data.ent,
		cimd:       data.cimd,
		userMapper: mapper,
	}, nil
}

func (repo *federatedIdentityRepository) CompleteLoginCallback(
	ctx context.Context,
	flowID, ownerHash, idpID string,
	claims biz.ExternalIdentity,
	stepTTL time.Duration,
	now time.Time,
) (*authnpb.AuthFlow, *biz.LoginSession, string, error) {
	now = now.UTC()
	subject := strings.TrimSpace(claims.Subject)
	if flowID == "" || ownerHash == "" || idpID == "" || subject == "" {
		return nil, nil, "", biz.ErrAuthFlowInvalidated
	}

	var (
		outFlow      *authnpb.AuthFlow
		loginSession *biz.LoginSession
		outUserID    string
	)
	err := inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		preFlow, err := tx.AuthFlow.Get(ctx, flowID)
		if entmodel.IsNotFound(err) {
			return biz.ErrAuthFlowNotFound
		}
		if err != nil {
			return translateEntError(err)
		}
		if flowErr := checkOwnedAuthenticateFlow(preFlow, ownerHash, now); flowErr != nil {
			return flowErr
		}

		idpEntity, err := tx.IdentityProvider.Get(ctx, idpID)
		if entmodel.IsNotFound(err) {
			return biz.ErrIdpUnavailable
		}
		if err != nil {
			return translateEntError(err)
		}
		if idpEntity.Status != biz.IdpStatusActive {
			return biz.ErrIdpUnavailable
		}

		existingLink, err := tx.FederatedIdentity.Query().
			Where(
				federatedidentity.IdpIDEQ(idpID),
				federatedidentity.ExternalSubjectEQ(subject),
			).
			Only(ctx)
		if err != nil && !entmodel.IsNotFound(err) {
			return translateEntError(err)
		}

		// Case 1: Existing federated identity binding.
		if existingLink != nil {
			// Fixed lock order: lockUserIncludingDeleted BEFORE lockAuthFlow.
			lockedUser, err := lockUserIncludingDeleted(ctx, tx, existingLink.UserID)
			if err != nil {
				if errors.Is(err, biz.ErrNotFound) {
					return biz.ErrIdpUserDisabled
				}
				return err
			}
			if lockedUser.DeleteTime != nil || lockedUser.Status != biz.UserStatusActive {
				return biz.ErrIdpUserDisabled
			}
			if _, err := ensureVerifiedEmail(ctx, tx, lockedUser.ID); err != nil {
				if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
					return biz.ErrIdpUserDisabled
				}
				return err
			}

			flowRow, oidcCtx, oidcRequestID, err := lockAndValidateAuthenticateFlowTx(ctx, tx, repo.cimd, flowID, ownerHash, now)
			if err != nil {
				return err
			}

			if err := refreshFederatedIdentitySnapshotTx(ctx, tx, existingLink.ID, claims, now); err != nil {
				return err
			}
			updatedUser, err := backfillUserEmptyProfileTx(ctx, tx, lockedUser, claims.Name, claims.Nickname, claims.Picture, now)
			if err != nil {
				return err
			}
			outFlow, loginSession, err = repo.advanceFlowAfterFederationTx(ctx, tx, flowRow, updatedUser, oidcCtx, oidcRequestID, []string{biz.AMRFederated}, stepTTL, now)
			if err != nil {
				return err
			}
			outUserID = updatedUser.ID
			return nil
		}

		// Case 2 & 3 require a non-empty verified email from the upstream provider.
		displayEmail := strings.TrimSpace(claims.Email)
		canonicalEmail := security.NormalizeEmail(displayEmail)
		if !claims.EmailVerified || canonicalEmail == "" {
			return biz.ErrIdpEmailUnverified
		}

		identifier, err := tx.LoginIdentifier.Query().
			Where(
				loginidentifier.TypeEQ(biz.LoginIdentifierEmail),
				loginidentifier.CanonicalValueEQ(canonicalEmail),
			).
			Only(ctx)
		if err != nil && !entmodel.IsNotFound(err) {
			return translateEntError(err)
		}

		// Case 2: Verified upstream email matches an existing IAM account.
		if identifier != nil {
			lockedUser, err := lockUserIncludingDeleted(ctx, tx, identifier.UserID)
			if err != nil {
				if errors.Is(err, biz.ErrNotFound) {
					return biz.ErrIdpUserDisabled
				}
				return err
			}
			if lockedUser.DeleteTime != nil || lockedUser.Status != biz.UserStatusActive || identifier.VerifiedTime == nil {
				return biz.ErrIdpUserDisabled
			}

			flowRow, oidcCtx, oidcRequestID, err := lockAndValidateAuthenticateFlowTx(ctx, tx, repo.cimd, flowID, ownerHash, now)
			if err != nil {
				return err
			}

			conflictCount, err := tx.FederatedIdentity.Query().
				Where(
					federatedidentity.UserIDEQ(lockedUser.ID),
					federatedidentity.IdpIDEQ(idpID),
				).
				Count(ctx)
			if err != nil {
				return translateEntError(err)
			}
			if conflictCount > 0 {
				return biz.ErrIdentityAlreadyLinked
			}

			switch idpEntity.EmailLinkingPolicy {
			case biz.EmailLinkingAutoLinkVerified:
				if err := insertFederatedIdentityTx(ctx, tx, lockedUser.ID, idpID, subject, claims, now); err != nil {
					return err
				}
				updatedUser, err := backfillUserEmptyProfileTx(ctx, tx, lockedUser, claims.Name, claims.Nickname, claims.Picture, now)
				if err != nil {
					return err
				}
				outFlow, loginSession, err = repo.advanceFlowAfterFederationTx(ctx, tx, flowRow, updatedUser, oidcCtx, oidcRequestID, []string{biz.AMRFederated}, stepTTL, now)
				if err != nil {
					return err
				}
				outUserID = updatedUser.ID
				return nil

			case biz.EmailLinkingPromptPassword:
				authEntity, passEntity, err := ensureActivePasswordAuthenticator(ctx, tx, lockedUser.ID)
				if err != nil {
					if errors.Is(err, biz.ErrNotFound) {
						return biz.ErrIdpLinkRequiresExistingMethod
					}
					return err
				}
				stepExpires := now.Add(stepTTL)
				if flowRow.ExpiresTime.Before(stepExpires) {
					stepExpires = flowRow.ExpiresTime
				}
				extEmail, extName, extAvatar := normalizeExternalSnapshotFields(claims)
				changedAt := biz.NormalizeTimestamp(passEntity.ChangedTime)
				savedFlow, err := tx.AuthFlow.UpdateOneID(flowRow.ID).
					SetState(authflow.StateConfirmIdpLink).
					SetUserID(lockedUser.ID).
					SetUserEmail(identifier.DisplayValue).
					SetUserEtag(lockedUser.Etag).
					SetAuthenticatorID(authEntity.ID).
					SetPasswordAuthenticatorID(passEntity.ID).
					SetPasswordChangedTime(changedAt).
					SetPendingIdpID(idpID).
					SetPendingExternalSubject(subject).
					SetNillablePendingExternalEmail(extEmail).
					SetNillablePendingExternalName(extName).
					SetNillablePendingExternalAvatar(extAvatar).
					SetStepExpiresTime(stepExpires).
					SetUpdateTime(now).
					Save(ctx)
				if err != nil {
					return translateEntError(err)
				}
				templateEnum, err := biz.IdpTemplateFromStorage(idpEntity.Template)
				if err != nil {
					return err
				}
				snap, err := toAuthFlowSnapshot(savedFlow)
				if err != nil {
					return err
				}
				snap.Flow.Oidc = oidcCtx
				snap.Flow.PendingIdpLink = &authnpb.PendingIdpLinkContext{
					IdpId:       idpEntity.ID,
					DisplayName: idpEntity.DisplayName,
					Template:    templateEnum,
					LogoUri:     derefString(idpEntity.LogoURI),
				}
				outFlow = snap.Flow
				outUserID = lockedUser.ID
				return nil

			default:
				return fmt.Errorf("unknown email_linking_policy %q", idpEntity.EmailLinkingPolicy)
			}
		}

		// Case 3: Unregistered email -> JIT auto-signup when enabled.
		if !idpEntity.AllowAutoSignup {
			return biz.ErrIdpSignupDisabled
		}

		flowRow, oidcCtx, oidcRequestID, err := lockAndValidateAuthenticateFlowTx(ctx, tx, repo.cimd, flowID, ownerHash, now)
		if err != nil {
			return err
		}

		createdUser, err := createPasswordlessActiveUserTx(ctx, tx, displayEmail, canonicalEmail, claims, now)
		if err != nil {
			return err
		}
		if err := insertFederatedIdentityTx(ctx, tx, createdUser.ID, idpID, subject, claims, now); err != nil {
			return err
		}
		outFlow, loginSession, err = repo.advanceFlowAfterFederationTx(ctx, tx, flowRow, createdUser, oidcCtx, oidcRequestID, []string{biz.AMRFederated}, stepTTL, now)
		if err != nil {
			return err
		}
		outUserID = createdUser.ID
		return nil
	})
	if err != nil {
		return nil, nil, "", err
	}
	return outFlow, loginSession, outUserID, nil
}

func (repo *federatedIdentityRepository) ConfirmIdpLink(
	ctx context.Context,
	flowID, ownerHash string,
	credential biz.PasswordCredential,
	stepTTL time.Duration,
	now time.Time,
) (*authnpb.AuthFlow, *biz.LoginSession, error) {
	now = now.UTC()
	var (
		outFlow         *authnpb.AuthFlow
		loginSession    *biz.LoginSession
		invalidatedInTx bool
	)
	err := inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		// Fixed lock order: lockUser BEFORE lockAuthFlow.
		currentUser, err := lockUser(ctx, tx, credential.UserID)
		if err != nil {
			return err
		}
		flowRow, err := lockAuthFlow(ctx, tx, flowID)
		if err != nil {
			if errors.Is(err, biz.ErrNotFound) {
				return biz.ErrAuthFlowNotFound
			}
			return err
		}
		if subtle.ConstantTimeCompare([]byte(ownerHash), []byte(flowRow.OwnerHash)) != 1 {
			return biz.ErrAuthFlowNotFound
		}
		if isTerminalEntFlowStatus(flowRow.Status) {
			return biz.ErrAuthFlowNotFound
		}
		if !now.Before(flowRow.ExpiresTime) {
			return biz.ErrAuthFlowExpired
		}
		if flowRow.Status == authflow.StatusInvalidated {
			return biz.ErrAuthFlowInvalidated
		}
		if flowRow.State != authflow.StateConfirmIdpLink || derefString(flowRow.UserID) != currentUser.ID {
			return biz.ErrAuthFlowInvalidated
		}
		if flowRow.StepExpiresTime == nil || !now.Before(*flowRow.StepExpiresTime) {
			return biz.ErrAuthFlowExpired
		}

		idpID := derefString(flowRow.PendingIdpID)
		subject := derefString(flowRow.PendingExternalSubject)
		if idpID == "" || subject == "" {
			return biz.ErrAuthFlowInvalidated
		}

		idpEntity, err := tx.IdentityProvider.Get(ctx, idpID)
		if entmodel.IsNotFound(err) {
			return biz.ErrIdpUnavailable
		}
		if err != nil {
			return translateEntError(err)
		}
		if idpEntity.Status != biz.IdpStatusActive {
			return biz.ErrIdpUnavailable
		}

		var oidcCtx *authnpb.AuthFlowOidcContext
		oidcRequestID := derefString(flowRow.OidcRequestID)
		if oidcRequestID != "" {
			_, client, err := loadPendingOIDCRequestAndClient(ctx, tx.Client(), repo.cimd, oidcRequestID, false, true, now)
			if errors.Is(err, biz.ErrNotFound) {
				return biz.ErrOIDCRequestInvalid
			}
			if err != nil {
				return err
			}
			oidcCtx = toAuthFlowOIDCContext(client)
		}

		if currentUser.Status != biz.UserStatusActive {
			return biz.ErrUserNotActive
		}
		if flowRow.UserEtag == nil || currentUser.Etag != *flowRow.UserEtag {
			return biz.ErrMutationMiss
		}
		if _, err := ensureVerifiedEmail(ctx, tx, currentUser.ID); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrUserNotActive
			}
			return err
		}
		if _, err := verifyPasswordCredentialSnapshot(ctx, tx, credential); err != nil {
			if errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrInvalidCredentials
			}
			return err
		}

		subjectTaken, err := tx.FederatedIdentity.Query().
			Where(
				federatedidentity.IdpIDEQ(idpID),
				federatedidentity.ExternalSubjectEQ(subject),
			).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		userIdpTaken, err := tx.FederatedIdentity.Query().
			Where(
				federatedidentity.UserIDEQ(currentUser.ID),
				federatedidentity.IdpIDEQ(idpID),
			).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if subjectTaken || userIdpTaken {
			if _, err := tx.AuthFlow.UpdateOneID(flowRow.ID).
				SetStatus(authflow.StatusInvalidated).
				SetUpdateTime(now).
				Save(ctx); err != nil {
				return translateEntError(err)
			}
			invalidatedInTx = true
			return nil
		}

		pendingClaims := biz.ExternalIdentity{
			Subject: subject,
			Email:   derefString(flowRow.PendingExternalEmail),
			Name:    derefString(flowRow.PendingExternalName),
			Picture: derefString(flowRow.PendingExternalAvatar),
		}
		if err := insertFederatedIdentityTx(ctx, tx, currentUser.ID, idpID, subject, pendingClaims, now); err != nil {
			return err
		}
		updatedUser, err := backfillUserEmptyProfileTx(ctx, tx, currentUser, pendingClaims.Name, "", pendingClaims.Picture, now)
		if err != nil {
			return err
		}

		outFlow, loginSession, err = repo.advanceFlowAfterFederationTx(
			ctx,
			tx,
			flowRow,
			updatedUser,
			oidcCtx,
			oidcRequestID,
			[]string{biz.AMRFederated, biz.AMRPassword},
			stepTTL,
			now,
		)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	if invalidatedInTx {
		return nil, nil, biz.ErrAuthFlowInvalidated
	}
	return outFlow, loginSession, nil
}

func (repo *federatedIdentityRepository) CanStartLink(ctx context.Context, userID, idpID string) error {
	idpEntity, err := repo.ent.IdentityProvider.Get(ctx, idpID)
	if entmodel.IsNotFound(err) {
		return biz.ErrIdpUnavailable
	}
	if err != nil {
		return translateEntError(err)
	}
	if idpEntity.Status != biz.IdpStatusActive {
		return biz.ErrIdpUnavailable
	}
	alreadyLinked, err := repo.ent.FederatedIdentity.Query().
		Where(
			federatedidentity.UserIDEQ(userID),
			federatedidentity.IdpIDEQ(idpID),
		).
		Exist(ctx)
	if err != nil {
		return translateEntError(err)
	}
	if alreadyLinked {
		return biz.ErrIdentityAlreadyLinked
	}
	return nil
}

func (repo *federatedIdentityRepository) LinkUserIdentity(
	ctx context.Context,
	userID, loginSessionID, idpID string,
	claims biz.ExternalIdentity,
	now time.Time,
) error {
	now = now.UTC()
	subject := strings.TrimSpace(claims.Subject)
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		currentUser, err := lockUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if currentUser.Status != biz.UserStatusActive || len(currentUser.RequiredActions) > 0 {
			return biz.ErrUnauthenticated
		}
		if _, err := ensureVerifiedEmail(ctx, tx, userID); err != nil {
			if errors.Is(err, biz.ErrNotFound) || errors.Is(err, biz.ErrMutationMiss) {
				return biz.ErrUnauthenticated
			}
			return err
		}
		if _, err := tx.LoginSession.Query().
			Where(
				loginsession.IDEQ(loginSessionID),
				loginsession.UserIDEQ(userID),
				loginsession.RevokedTimeIsNil(),
			).
			Only(ctx); err != nil {
			if entmodel.IsNotFound(err) {
				return biz.ErrSessionRevoked
			}
			return translateEntError(err)
		}

		idpEntity, err := tx.IdentityProvider.Get(ctx, idpID)
		if entmodel.IsNotFound(err) {
			return biz.ErrIdpUnavailable
		}
		if err != nil {
			return translateEntError(err)
		}
		if idpEntity.Status != biz.IdpStatusActive {
			return biz.ErrIdpUnavailable
		}

		subjectTaken, err := tx.FederatedIdentity.Query().
			Where(
				federatedidentity.IdpIDEQ(idpID),
				federatedidentity.ExternalSubjectEQ(subject),
			).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		userIdpTaken, err := tx.FederatedIdentity.Query().
			Where(
				federatedidentity.UserIDEQ(userID),
				federatedidentity.IdpIDEQ(idpID),
			).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if subjectTaken || userIdpTaken {
			return biz.ErrIdentityAlreadyLinked
		}

		if err := insertFederatedIdentityTx(ctx, tx, userID, idpID, subject, claims, now); err != nil {
			if errors.Is(err, biz.ErrAlreadyExists) {
				return biz.ErrIdentityAlreadyLinked
			}
			return err
		}
		if _, err := backfillUserEmptyProfileTx(ctx, tx, currentUser, claims.Name, claims.Nickname, claims.Picture, now); err != nil {
			return err
		}
		return nil
	})
}

func (repo *federatedIdentityRepository) ListUserIdentities(
	ctx context.Context,
	userID string,
) ([]*accountpb.ExternalIdentity, []*authnpb.ExternalIdentityProvider, error) {
	links, err := repo.ent.FederatedIdentity.Query().
		Where(federatedidentity.UserIDEQ(userID)).
		Order(federatedidentity.ByCreateTime(entsql.OrderAsc()), federatedidentity.ByID(entsql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, nil, translateEntError(err)
	}

	providers, err := repo.ent.IdentityProvider.Query().
		Order(identityprovider.ByCreateTime(entsql.OrderAsc()), identityprovider.ByID(entsql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, nil, translateEntError(err)
	}
	providersByID := make(map[string]*entmodel.IdentityProvider, len(providers))
	for _, p := range providers {
		providersByID[p.ID] = p
	}

	linkedSet := make(map[string]struct{}, len(links))
	identities := make([]*accountpb.ExternalIdentity, 0, len(links))
	for _, link := range links {
		linkedSet[link.IdpID] = struct{}{}
		item := &accountpb.ExternalIdentity{
			IdpId:           link.IdpID,
			DisplayName:     link.IdpID,
			ExternalSubject: link.ExternalSubject,
			ExternalEmail:   derefString(link.ExternalEmail),
			ExternalName:    derefString(link.ExternalName),
			ExternalAvatar:  derefString(link.ExternalAvatar),
			CreateTime:      timestamppb.New(link.CreateTime.UTC()),
			LastLoginTime:   timestamppb.New(link.LastLoginTime.UTC()),
		}
		if p, ok := providersByID[link.IdpID]; ok {
			templateEnum, tErr := biz.IdpTemplateFromStorage(p.Template)
			if tErr != nil {
				return nil, nil, tErr
			}
			statusEnum, sErr := biz.IdpStatusFromStorage(p.Status)
			if sErr != nil {
				return nil, nil, sErr
			}
			item.DisplayName = p.DisplayName
			item.Template = templateEnum
			item.IdpStatus = statusEnum
			item.LogoUri = derefString(p.LogoURI)
		} else {
			item.IdpStatus = iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED
		}
		identities = append(identities, item)
	}

	available := make([]*authnpb.ExternalIdentityProvider, 0, len(providers))
	for _, p := range providers {
		if p.Status != biz.IdpStatusActive {
			continue
		}
		if _, alreadyLinked := linkedSet[p.ID]; alreadyLinked {
			continue
		}
		pub, convErr := toPublicIdentityProvider(p)
		if convErr != nil {
			return nil, nil, convErr
		}
		available = append(available, pub)
	}
	return identities, available, nil
}

func (repo *federatedIdentityRepository) UnlinkUserIdentity(
	ctx context.Context,
	userID, idpID string,
	now time.Time,
) error {
	now = now.UTC()
	etag, err := biz.NewUserID()
	if err != nil {
		return err
	}
	return inTx(ctx, repo.ent, func(tx *entmodel.Tx) error {
		currentUser, err := lockUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if currentUser.Status != biz.UserStatusActive {
			return biz.ErrUserNotActive
		}

		links, err := tx.FederatedIdentity.Query().
			Where(federatedidentity.UserIDEQ(userID)).
			All(ctx)
		if err != nil {
			return translateEntError(err)
		}
		var targetID string
		for _, link := range links {
			if link.IdpID == idpID {
				targetID = link.ID
				break
			}
		}
		if targetID == "" {
			return biz.ErrAccountInvalidState
		}

		_, _, pwdErr := ensureActivePasswordAuthenticator(ctx, tx, userID)
		hasPassword := pwdErr == nil
		if pwdErr != nil && !errors.Is(pwdErr, biz.ErrNotFound) {
			return pwdErr
		}
		if !hasPassword && len(links) <= 1 {
			return biz.ErrLastLoginMethod
		}

		if err := tx.FederatedIdentity.DeleteOneID(targetID).Exec(ctx); err != nil {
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

func (repo *federatedIdentityRepository) advanceFlowAfterFederationTx(
	ctx context.Context,
	tx *entmodel.Tx,
	flowRow *entmodel.AuthFlow,
	userEntity *entmodel.User,
	oidcCtx *authnpb.AuthFlowOidcContext,
	oidcRequestID string,
	addedAMR []string,
	stepTTL time.Duration,
	now time.Time,
) (*authnpb.AuthFlow, *biz.LoginSession, error) {
	resources, err := projectUsersWithClient(ctx, tx.Client(), repo.userMapper, []*entmodel.User{userEntity})
	if err != nil {
		return nil, nil, err
	}
	projectedUser := resources[0]

	completedAMR := biz.NormalizeAMR(append(slices.Clone(flowRow.CompletedAmr), addedAMR...))
	progress := biz.EvaluateFlowProgress(completedAMR, biz.DefaultAuthPolicy(), projectedUser.GetRequiredActions())

	switch progress.GetState() {
	case authnpb.AuthFlowState_AUTH_FLOW_STATE_REQUIRED_ACTION:
		stepExpires := now.Add(stepTTL)
		if flowRow.ExpiresTime.Before(stepExpires) {
			stepExpires = flowRow.ExpiresTime
		}
		updateBuilder := tx.AuthFlow.UpdateOneID(flowRow.ID).
			SetState(authflow.StateRequiredAction).
			SetUserID(userEntity.ID).
			SetUserEmail(projectedUser.GetEmail()).
			SetUserEtag(userEntity.Etag).
			SetCompletedAmr(completedAMR).
			SetRequiredActions(slices.Clone(userEntity.RequiredActions)).
			SetStepExpiresTime(stepExpires).
			ClearPendingIdpID().
			ClearPendingExternalSubject().
			ClearPendingExternalEmail().
			ClearPendingExternalName().
			ClearPendingExternalAvatar().
			SetUpdateTime(now)

		authEntity, passEntity, pwdErr := ensureActivePasswordAuthenticator(ctx, tx, userEntity.ID)
		if pwdErr == nil {
			updateBuilder.
				SetAuthenticatorID(authEntity.ID).
				SetPasswordAuthenticatorID(passEntity.ID).
				SetPasswordChangedTime(biz.NormalizeTimestamp(passEntity.ChangedTime))
		} else if errors.Is(pwdErr, biz.ErrNotFound) {
			updateBuilder.
				ClearAuthenticatorID().
				ClearPasswordAuthenticatorID().
				ClearPasswordChangedTime()
		} else {
			return nil, nil, pwdErr
		}

		saved, err := updateBuilder.Save(ctx)
		if err != nil {
			return nil, nil, translateEntError(err)
		}
		snap, err := toAuthFlowSnapshot(saved)
		if err != nil {
			return nil, nil, err
		}
		snap.Flow.Oidc = oidcCtx
		return snap.Flow, nil, nil

	case authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED:
		login, err := insertLoginSession(ctx, tx, userEntity.ID, completedAMR, now)
		if err != nil {
			return nil, nil, err
		}
		saved, err := tx.AuthFlow.UpdateOneID(flowRow.ID).
			SetStatus(authflow.StatusCompleted).
			SetState(authflow.StateCompleted).
			SetUserID(userEntity.ID).
			SetUserEmail(projectedUser.GetEmail()).
			SetCompletedAmr(completedAMR).
			SetRequiredActions([]string{}).
			ClearStepExpiresTime().
			ClearPendingIdpID().
			ClearPendingExternalSubject().
			ClearPendingExternalEmail().
			ClearPendingExternalName().
			ClearPendingExternalAvatar().
			SetUpdateTime(now).
			Save(ctx)
		if err != nil {
			return nil, nil, translateEntError(err)
		}
		return &authnpb.AuthFlow{
			FlowId:       saved.ID,
			State:        authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED,
			CompletedAmr: completedAMR,
			Email:        projectedUser.GetEmail(),
			Oidc:         oidcCtx,
			ExpiresTime:  timestamppb.New(saved.ExpiresTime.UTC()),
			ContinueUrl:  biz.BuildContinueURL(oidcRequestID),
			User:         projectedUser,
		}, login, nil

	default:
		return nil, nil, fmt.Errorf("unexpected evaluated flow state %v after federated login", progress.GetState())
	}
}

func checkOwnedAuthenticateFlow(flowRow *entmodel.AuthFlow, ownerHash string, now time.Time) error {
	if subtle.ConstantTimeCompare([]byte(ownerHash), []byte(flowRow.OwnerHash)) != 1 {
		return biz.ErrAuthFlowNotFound
	}
	if isTerminalEntFlowStatus(flowRow.Status) {
		return biz.ErrAuthFlowNotFound
	}
	if !now.Before(flowRow.ExpiresTime) {
		return biz.ErrAuthFlowExpired
	}
	if flowRow.Status == authflow.StatusInvalidated || flowRow.State != authflow.StateAuthenticate {
		return biz.ErrAuthFlowInvalidated
	}
	return nil
}

func lockAndValidateAuthenticateFlowTx(
	ctx context.Context,
	tx *entmodel.Tx,
	cimdResolver *cimd.Resolver,
	flowID, ownerHash string,
	now time.Time,
) (*entmodel.AuthFlow, *authnpb.AuthFlowOidcContext, string, error) {
	flowRow, err := lockAuthFlow(ctx, tx, flowID)
	if err != nil {
		if errors.Is(err, biz.ErrNotFound) {
			return nil, nil, "", biz.ErrAuthFlowNotFound
		}
		return nil, nil, "", err
	}
	if err := checkOwnedAuthenticateFlow(flowRow, ownerHash, now); err != nil {
		return nil, nil, "", err
	}
	var oidcCtx *authnpb.AuthFlowOidcContext
	oidcRequestID := derefString(flowRow.OidcRequestID)
	if oidcRequestID != "" {
		_, client, err := loadPendingOIDCRequestAndClient(ctx, tx.Client(), cimdResolver, oidcRequestID, false, true, now)
		if errors.Is(err, biz.ErrNotFound) {
			return nil, nil, "", biz.ErrOIDCRequestInvalid
		}
		if err != nil {
			return nil, nil, "", err
		}
		oidcCtx = toAuthFlowOIDCContext(client)
	}
	return flowRow, oidcCtx, oidcRequestID, nil
}

func createPasswordlessActiveUserTx(
	ctx context.Context,
	tx *entmodel.Tx,
	displayEmail, canonicalEmail string,
	claims biz.ExternalIdentity,
	now time.Time,
) (*entmodel.User, error) {
	userID, err := biz.NewUserID()
	if err != nil {
		return nil, err
	}
	identifierID, err := biz.NewUserID()
	if err != nil {
		return nil, err
	}
	etag, err := biz.NewUserID()
	if err != nil {
		return nil, err
	}
	userBuilder := tx.User.Create().
		SetID(userID).
		SetStatus(biz.UserStatusActive).
		SetEtag(etag).
		SetCreateTime(now).
		SetUpdateTime(now)
	if trimmedName := strings.TrimSpace(claims.Name); trimmedName != "" {
		userBuilder.SetName(trimmedName)
	}
	if trimmedNick := strings.TrimSpace(claims.Nickname); trimmedNick != "" {
		userBuilder.SetNickname(trimmedNick)
	}
	if safePic, ok := biz.SanitizeSafeImageURL(claims.Picture); ok {
		userBuilder.SetPicture(safePic)
	}
	createdUser, err := userBuilder.Save(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	if _, err := tx.LoginIdentifier.Create().
		SetID(identifierID).
		SetUserID(createdUser.ID).
		SetType(biz.LoginIdentifierEmail).
		SetCanonicalValue(canonicalEmail).
		SetDisplayValue(displayEmail).
		SetVerifiedTime(now).
		Save(ctx); err != nil {
		return nil, translateEntError(err)
	}
	return createdUser, nil
}

func insertFederatedIdentityTx(
	ctx context.Context,
	tx *entmodel.Tx,
	userID, idpID, subject string,
	claims biz.ExternalIdentity,
	now time.Time,
) error {
	id, err := biz.NewID()
	if err != nil {
		return err
	}
	extEmail, extName, extAvatar := normalizeExternalSnapshotFields(claims)
	_, err = tx.FederatedIdentity.Create().
		SetID(id).
		SetUserID(userID).
		SetIdpID(idpID).
		SetExternalSubject(subject).
		SetNillableExternalEmail(extEmail).
		SetNillableExternalName(extName).
		SetNillableExternalAvatar(extAvatar).
		SetCreateTime(now).
		SetLastLoginTime(now).
		Save(ctx)
	return translateEntError(err)
}

func refreshFederatedIdentitySnapshotTx(
	ctx context.Context,
	tx *entmodel.Tx,
	linkID string,
	claims biz.ExternalIdentity,
	now time.Time,
) error {
	extEmail, extName, extAvatar := normalizeExternalSnapshotFields(claims)
	builder := tx.FederatedIdentity.UpdateOneID(linkID).SetLastLoginTime(now)
	if extEmail != nil {
		builder.SetExternalEmail(*extEmail)
	} else {
		builder.ClearExternalEmail()
	}
	if extName != nil {
		builder.SetExternalName(*extName)
	} else {
		builder.ClearExternalName()
	}
	if extAvatar != nil {
		builder.SetExternalAvatar(*extAvatar)
	} else {
		builder.ClearExternalAvatar()
	}
	_, err := builder.Save(ctx)
	return translateEntError(err)
}

func normalizeExternalSnapshotFields(claims biz.ExternalIdentity) (extEmail, extName, extAvatar *string) {
	if trimmedEmail := strings.TrimSpace(claims.Email); trimmedEmail != "" {
		extEmail = &trimmedEmail
	}
	if trimmedName := strings.TrimSpace(claims.Name); trimmedName != "" {
		extName = &trimmedName
	} else if trimmedNick := strings.TrimSpace(claims.Nickname); trimmedNick != "" {
		extName = &trimmedNick
	}
	if safePic, ok := biz.SanitizeSafeImageURL(claims.Picture); ok {
		extAvatar = &safePic
	}
	return extEmail, extName, extAvatar
}

func backfillUserEmptyProfileTx(
	ctx context.Context,
	tx *entmodel.Tx,
	current *entmodel.User,
	name, nickname, picture string,
	now time.Time,
) (*entmodel.User, error) {
	builder := tx.User.UpdateOneID(current.ID).Where(user.DeleteTimeIsNil())
	needsUpdate := false
	if isBlankStringPtr(current.Name) {
		if trimmedName := strings.TrimSpace(name); trimmedName != "" {
			builder.SetName(trimmedName)
			needsUpdate = true
		}
	}
	if isBlankStringPtr(current.Nickname) {
		if trimmedNick := strings.TrimSpace(nickname); trimmedNick != "" {
			builder.SetNickname(trimmedNick)
			needsUpdate = true
		}
	}
	if isBlankStringPtr(current.Picture) {
		if safePic, ok := biz.SanitizeSafeImageURL(picture); ok {
			builder.SetPicture(safePic)
			needsUpdate = true
		}
	}
	if !needsUpdate {
		return current, nil
	}
	etag, err := biz.NewUserID()
	if err != nil {
		return nil, err
	}
	updated, err := builder.SetEtag(etag).SetUpdateTime(now).Save(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return updated, nil
}

func isBlankStringPtr(value *string) bool {
	return value == nil || strings.TrimSpace(*value) == ""
}
