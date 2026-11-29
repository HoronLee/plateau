package biz

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	accountpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/account/v1"
	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	"github.com/Servora-Kit/plateau/security/password"
)

// ExternalIdentity carries verified upstream user attributes returned during an OIDC or OAuth 2.0 callback.
type ExternalIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Nickname      string
	Picture       string
}

// IdpCallbackOutcome contains the resolved AuthFlow, optional LoginSession, and verified UserID after an upstream login callback.
type IdpCallbackOutcome struct {
	Flow         *authnpb.AuthFlow
	LoginSession *LoginSession
	UserID       string
}

// FederatedIdentityRepo manages external identity bindings, JIT user provisioning, and password-confirmed linking.
type FederatedIdentityRepo interface {
	CompleteLoginCallback(ctx context.Context, flowID, ownerHash, idpID string, identity ExternalIdentity, stepTTL time.Duration, now time.Time) (*authnpb.AuthFlow, *LoginSession, string, error)
	ConfirmIdpLink(ctx context.Context, flowID, ownerHash string, credential PasswordCredential, stepTTL time.Duration, now time.Time) (*authnpb.AuthFlow, *LoginSession, error)
	CanStartLink(ctx context.Context, userID, idpID string) error
	LinkUserIdentity(ctx context.Context, userID, loginSessionID, idpID string, identity ExternalIdentity, now time.Time) error
	ListUserIdentities(ctx context.Context, userID string) ([]*accountpb.ExternalIdentity, []*authnpb.ExternalIdentityProvider, error)
	UnlinkUserIdentity(ctx context.Context, userID, idpID string, now time.Time) error
}

// ListPublicIdentityProviders returns active external identity providers in ascending creation order.
func (uc *AuthenticationUsecase) ListPublicIdentityProviders(ctx context.Context) ([]*authnpb.ExternalIdentityProvider, error) {
	return uc.providers.ListPublicActive(ctx)
}

// PrepareIdpLoginFlow validates that the browser owns an active AUTHENTICATE-stage flow before starting an external redirect.
func (uc *AuthenticationUsecase) PrepareIdpLoginFlow(
	ctx context.Context,
	ownerToken, flowID string,
) (string, error) {
	now := uc.now().UTC()
	snapshot, ownerHash, err := uc.loadOwnedFlow(ctx, ownerToken, flowID, now)
	if err != nil {
		return "", err
	}
	if snapshot.Status == AuthFlowStatusInvalidated {
		return "", ErrAuthFlowInvalidated
	}
	if snapshot.Flow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_AUTHENTICATE {
		return "", ErrAuthFlowInvalidated
	}
	if snapshot.OIDCRequestID != "" {
		if _, _, err := uc.flows.FindPendingOIDCRequest(ctx, snapshot.OIDCRequestID, now); err != nil {
			if errors.Is(err, ErrNotFound) {
				return "", ErrOIDCRequestInvalid
			}
			return "", fmt.Errorf("find pending OIDC request: %w", err)
		}
	}
	return ownerHash, nil
}

// CompleteIdpCallback resolves an authenticated upstream identity against an owned authentication flow.
func (uc *AuthenticationUsecase) CompleteIdpCallback(
	ctx context.Context,
	ownerHash, flowID, idpID string,
	identity ExternalIdentity,
) (*IdpCallbackOutcome, error) {
	if ownerHash == "" || flowID == "" || idpID == "" || strings.TrimSpace(identity.Subject) == "" {
		return nil, ErrAuthFlowInvalidated
	}
	now := uc.now().UTC()
	flow, loginSession, userID, err := uc.federation.CompleteLoginCallback(ctx, flowID, ownerHash, idpID, identity, uc.stepTTL, now)
	if err != nil {
		return nil, err
	}
	return &IdpCallbackOutcome{
		Flow:         flow,
		LoginSession: loginSession,
		UserID:       userID,
	}, nil
}

// ConfirmIdpLink verifies the target user's local password once to complete a PROMPT_PASSWORD external identity link.
func (uc *AuthenticationUsecase) ConfirmIdpLink(
	ctx context.Context,
	ownerToken, flowID, plainPassword string,
) (*authnpb.AuthFlow, *LoginSession, string, error) {
	now := uc.now().UTC()
	snapshot, ownerHash, err := uc.loadOwnedFlow(ctx, ownerToken, flowID, now)
	if err != nil {
		return nil, nil, "", err
	}
	if snapshot.Status == AuthFlowStatusInvalidated {
		return nil, nil, "", ErrAuthFlowInvalidated
	}
	if snapshot.Flow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_CONFIRM_IDP_LINK || snapshot.UserID == "" || snapshot.PendingIdpID == "" {
		return nil, nil, "", ErrAuthFlowInvalidated
	}
	if snapshot.Flow.GetStepExpiresTime() == nil || !now.Before(snapshot.Flow.GetStepExpiresTime().AsTime()) {
		return nil, nil, "", ErrAuthFlowExpired
	}
	if snapshot.OIDCRequestID != "" {
		if _, _, err := uc.flows.FindPendingOIDCRequest(ctx, snapshot.OIDCRequestID, now); err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, nil, "", ErrOIDCRequestInvalid
			}
			return nil, nil, "", fmt.Errorf("find pending OIDC request: %w", err)
		}
	}

	idpResource, err := uc.providers.Get(ctx, snapshot.PendingIdpID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil, "", ErrIdpUnavailable
		}
		return nil, nil, "", fmt.Errorf("get pending identity provider: %w", err)
	}
	if idpResource.GetStatus() != iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE {
		return nil, nil, "", ErrIdpUnavailable
	}

	_, credential, valid, err := uc.checkConfirmIdpLinkSnapshot(ctx, snapshot)
	if err != nil {
		return nil, nil, "", err
	}
	if !valid {
		_ = uc.flows.Invalidate(ctx, flowID, now)
		return nil, nil, "", ErrAuthFlowInvalidated
	}

	if plainPassword == "" {
		return nil, nil, "", ErrInvalidCredentials
	}
	match, _, err := password.Compare(plainPassword, credential.PasswordHash)
	if err != nil || !match {
		return nil, nil, "", ErrInvalidCredentials
	}

	flow, loginSession, err := uc.federation.ConfirmIdpLink(ctx, flowID, ownerHash, *credential, uc.stepTTL, now)
	if err != nil {
		switch {
		case errors.Is(err, ErrAuthFlowNotFound),
			errors.Is(err, ErrAuthFlowExpired),
			errors.Is(err, ErrAuthFlowInvalidated),
			errors.Is(err, ErrOIDCRequestInvalid),
			errors.Is(err, ErrIdpUnavailable),
			errors.Is(err, ErrIdpLinkPasswordRequired):
			return nil, nil, "", err
		case errors.Is(err, ErrNotFound),
			errors.Is(err, ErrMutationMiss),
			errors.Is(err, ErrUserEtagMismatch),
			errors.Is(err, ErrInvalidCredentials),
			errors.Is(err, ErrUserNotActive),
			errors.Is(err, ErrUserDisabled),
			errors.Is(err, ErrUnauthenticated):
			return nil, nil, "", ErrInvalidCredentials
		default:
			return nil, nil, "", fmt.Errorf("confirm idp link: %w", err)
		}
	}
	return flow, loginSession, credential.UserID, nil
}

// HasPassword reports whether the user currently holds an active local password authenticator.
func (uc *AccountUsecase) HasPassword(ctx context.Context, userID string) (bool, error) {
	if strings.TrimSpace(userID) == "" {
		return false, ErrUnauthenticated
	}
	_, err := uc.credentials.FindActivePassword(ctx, userID)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return false, fmt.Errorf("check active password: %w", err)
}

// SetPassword initializes a local password authenticator for a passwordless active account while keeping the current session.
func (uc *AccountUsecase) SetPassword(ctx context.Context, userID, currentSessionID, newPassword string) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(currentSessionID) == "" {
		return ErrUnauthenticated
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	if _, err := uc.credentials.FindActivePassword(ctx, userID); err == nil {
		return ErrUserInvalidState
	} else if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("check existing password: %w", err)
	}
	hash, err := password.Hash(newPassword)
	if err != nil {
		return fmt.Errorf("hash initial password: %w", err)
	}
	return uc.credentials.CreateInitialPassword(ctx, userID, currentSessionID, hash, uc.now())
}

// ListExternalIdentities returns linked external identities and remaining active providers available to link.
func (uc *AccountUsecase) ListExternalIdentities(
	ctx context.Context,
	userID string,
) ([]*accountpb.ExternalIdentity, []*authnpb.ExternalIdentityProvider, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, nil, ErrUnauthenticated
	}
	return uc.federation.ListUserIdentities(ctx, userID)
}

// CanStartExternalLink verifies that the target connector is active and not yet linked to the signed-in user.
func (uc *AccountUsecase) CanStartExternalLink(ctx context.Context, userID, idpID string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrUnauthenticated
	}
	if strings.TrimSpace(idpID) == "" {
		return ErrIdpUnavailable
	}
	return uc.federation.CanStartLink(ctx, userID, idpID)
}

// LinkExternalIdentity binds an external identity to the currently signed-in user.
func (uc *AccountUsecase) LinkExternalIdentity(
	ctx context.Context,
	userID, loginSessionID, idpID string,
	identity ExternalIdentity,
) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(loginSessionID) == "" {
		return ErrUnauthenticated
	}
	if strings.TrimSpace(idpID) == "" || strings.TrimSpace(identity.Subject) == "" {
		return ErrAccountInvalidState
	}
	return uc.federation.LinkUserIdentity(ctx, userID, loginSessionID, idpID, identity, uc.now().UTC())
}

// UnlinkExternalIdentity removes one external identity link while preventing lockout of the sole login method.
func (uc *AccountUsecase) UnlinkExternalIdentity(ctx context.Context, userID, idpID string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrUnauthenticated
	}
	idpID = strings.TrimSpace(idpID)
	if idpID == "" {
		return ErrAccountInvalidState
	}
	return uc.federation.UnlinkUserIdentity(ctx, userID, idpID, uc.now().UTC())
}
