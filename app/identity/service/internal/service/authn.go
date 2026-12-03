package service

import (
	"context"
	"errors"
	"fmt"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	identityauthn "github.com/Servora-Kit/plateau/app/identity/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	sessions "github.com/Servora-Kit/plateau/security/session"
	"github.com/alexedwards/scs/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// AuthnService exposes browser-bound authentication flows.
type AuthnService struct {
	identityv1.UnimplementedAuthnServiceServer
	authentication *biz.AuthenticationUsecase
	manager        *scs.SessionManager
}

func NewAuthnService(
	authentication *biz.AuthenticationUsecase,
	manager *scs.SessionManager,
) (*AuthnService, error) {
	if authentication == nil || manager == nil {
		return nil, fmt.Errorf("authn service: dependency is nil")
	}
	return &AuthnService{
		authentication: authentication,
		manager:        manager,
	}, nil
}

func (s *AuthnService) CreateAuthFlow(
	ctx context.Context,
	request *identityv1.CreateAuthFlowRequest,
) (*identityv1.CreateAuthFlowResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	loginID := s.manager.GetString(ctx, identityauthn.LoginReferenceKey)
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	flow, newOwnerToken, err := s.authentication.CreateAuthFlow(ctx, loginID, ownerToken, request.GetOidcRequestId())
	if err != nil {
		return nil, authnError(err)
	}
	if newOwnerToken != "" {
		s.manager.Put(ctx, identityauthn.AuthFlowOwnerKey, newOwnerToken)
	}
	return &identityv1.CreateAuthFlowResponse{Flow: flow}, nil
}

func (s *AuthnService) GetAuthFlow(
	ctx context.Context,
	request *identityv1.GetAuthFlowRequest,
) (*identityv1.GetAuthFlowResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	loginID := s.manager.GetString(ctx, identityauthn.LoginReferenceKey)
	flow, err := s.authentication.GetAuthFlow(ctx, ownerToken, loginID, request.GetFlowId())
	if err != nil {
		return nil, authnError(err)
	}
	return &identityv1.GetAuthFlowResponse{Flow: flow}, nil
}

func (s *AuthnService) SubmitPassword(
	ctx context.Context,
	request *identityv1.SubmitPasswordRequest,
) (*identityv1.SubmitPasswordResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	flow, loginSession, actorUserID, err := s.authentication.SubmitPassword(ctx, ownerToken, request.GetFlowId(), request.GetEmail(), request.GetPassword())
	enrichAuthnAudit(ctx, actorUserID)
	if err != nil {
		return nil, authnError(err)
	}
	if err := s.applyFlowSessionState(ctx, flow, loginSession); err != nil {
		return nil, authnError(err)
	}
	return &identityv1.SubmitPasswordResponse{Flow: flow}, nil
}

func (s *AuthnService) CompleteUpdatePassword(
	ctx context.Context,
	request *identityv1.CompleteUpdatePasswordRequest,
) (*identityv1.CompleteUpdatePasswordResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	flow, loginSession, actorUserID, err := s.authentication.CompleteUpdatePassword(ctx, ownerToken, request.GetFlowId(), request.GetNewPassword())
	enrichAuthnAudit(ctx, actorUserID)
	if err != nil {
		return nil, authnError(err)
	}
	if err := s.applyFlowSessionState(ctx, flow, loginSession); err != nil {
		return nil, authnError(err)
	}
	return &identityv1.CompleteUpdatePasswordResponse{Flow: flow}, nil
}

func (s *AuthnService) ResetAuthFlow(
	ctx context.Context,
	request *identityv1.ResetAuthFlowRequest,
) (*identityv1.ResetAuthFlowResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	flow, actorUserID, err := s.authentication.ResetAuthFlow(ctx, ownerToken, request.GetFlowId())
	enrichAuthnAudit(ctx, actorUserID)
	if err != nil {
		return nil, authnError(err)
	}
	return &identityv1.ResetAuthFlowResponse{Flow: flow}, nil
}

func (s *AuthnService) CancelAuthFlow(
	ctx context.Context,
	request *identityv1.CancelAuthFlowRequest,
) (*identityv1.CancelAuthFlowResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	redirectURI, actorUserID, err := s.authentication.CancelAuthFlow(ctx, ownerToken, request.GetFlowId())
	enrichAuthnAudit(ctx, actorUserID)
	if err != nil {
		return nil, authnError(err)
	}
	return &identityv1.CancelAuthFlowResponse{RedirectUri: redirectURI}, nil
}

func (s *AuthnService) GetConsentView(
	ctx context.Context,
	request *identityv1.GetConsentViewRequest,
) (*identityv1.GetConsentViewResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, _, err := identityauthn.From(ctx)
	if err != nil {
		return nil, authnError(err)
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	view, err := s.authentication.GetConsentView(ctx, user, ownerToken, request.GetRequestId())
	if err != nil {
		return nil, authnError(err)
	}
	return &identityv1.GetConsentViewResponse{Consent: view}, nil
}

func (s *AuthnService) ListPublicIdentityProviders(
	ctx context.Context,
	_ *identityv1.ListPublicIdentityProvidersRequest,
) (*identityv1.ListPublicIdentityProvidersResponse, error) {
	providers, err := s.authentication.ListPublicIdentityProviders(ctx)
	if err != nil {
		return nil, authnError(err)
	}
	return &identityv1.ListPublicIdentityProvidersResponse{IdentityProviders: providers}, nil
}

func (s *AuthnService) ConfirmIdpLink(
	ctx context.Context,
	request *identityv1.ConfirmIdpLinkRequest,
) (*identityv1.ConfirmIdpLinkResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	flow, loginSession, actorUserID, err := s.authentication.ConfirmIdpLink(ctx, ownerToken, request.GetFlowId(), request.GetPassword())
	enrichAuthnAudit(ctx, actorUserID)
	if err != nil {
		return nil, authnError(err)
	}
	if err := s.applyFlowSessionState(ctx, flow, loginSession); err != nil {
		return nil, authnError(err)
	}
	return &identityv1.ConfirmIdpLinkResponse{Flow: flow}, nil
}

func (s *AuthnService) SubmitConsentDecision(
	ctx context.Context,
	request *identityv1.SubmitConsentDecisionRequest,
) (*identityv1.SubmitConsentDecisionResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, authnError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, _, err := identityauthn.From(ctx)
	if err != nil {
		return nil, authnError(err)
	}
	enrichAuthnAudit(ctx, user.GetUserId())
	ownerToken := s.manager.GetString(ctx, identityauthn.AuthFlowOwnerKey)
	redirectURI, clientID, err := s.authentication.SubmitConsentDecision(ctx, user, ownerToken, request.GetRequestId(), request.GetApproved())
	if clientID != "" {
		if clientName, fmtErr := identityv1.NewOAuthClientName(clientID).Format(); fmtErr == nil {
			audit.SetResource(ctx, identityv1.OAuthClientResourceType, clientName)
		} else {
			audit.SetDetail(ctx, map[string]any{"client_id": clientID})
		}
	}
	if err != nil {
		return nil, authnError(err)
	}
	return &identityv1.SubmitConsentDecisionResponse{RedirectUri: redirectURI}, nil
}

func (s *AuthnService) applyFlowSessionState(
	ctx context.Context,
	flow *identityv1.AuthFlow,
	loginSession *biz.LoginSession,
) error {
	switch flow.GetState() {
	case identityv1.AuthFlowState_AUTH_FLOW_STATE_COMPLETED:
		if loginSession == nil || loginSession.ID == "" {
			return fmt.Errorf("completed auth flow is missing login session")
		}
		if err := s.manager.RenewToken(ctx); err != nil {
			return err
		}
		s.manager.Put(ctx, identityauthn.LoginReferenceKey, loginSession.ID)
		return nil
	case identityv1.AuthFlowState_AUTH_FLOW_STATE_REQUIRED_ACTION,
		identityv1.AuthFlowState_AUTH_FLOW_STATE_CONFIRM_IDP_LINK:
		if s.manager.Exists(ctx, identityauthn.LoginReferenceKey) {
			s.manager.Remove(ctx, identityauthn.LoginReferenceKey)
			if err := s.manager.RenewToken(ctx); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

func enrichAuthnAudit(ctx context.Context, userID string) {
	if userID == "" {
		return
	}
	audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: userID})
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(userID).MustFormat())
}

func authnError(err error) error {
	switch {
	case errors.Is(err, biz.ErrInvalidCredentials):
		return identityv1.ErrorAuthnErrorReasonInvalidCredentials("credentials rejected").WithCause(err)
	case errors.Is(err, biz.ErrAuthFlowNotFound):
		return identityv1.ErrorAuthnErrorReasonFlowNotFound("authentication flow not found").WithCause(err)
	case errors.Is(err, biz.ErrAuthFlowExpired):
		return identityv1.ErrorAuthnErrorReasonFlowExpired("authentication flow expired").WithCause(err)
	case errors.Is(err, biz.ErrAuthFlowInvalidated):
		return identityv1.ErrorAuthnErrorReasonFlowInvalidated("authentication flow state changed").WithCause(err)
	case errors.Is(err, biz.ErrInvalidPassword):
		return identityv1.ErrorAuthnErrorReasonInvalidPassword("password does not meet requirements").WithCause(err)
	case errors.Is(err, biz.ErrOIDCRequestInvalid):
		return identityv1.ErrorAuthnErrorReasonOidcRequestInvalid("authorization request is invalid or expired").WithCause(err)
	case errors.Is(err, biz.ErrIdpUnavailable):
		return identityv1.ErrorAuthnErrorReasonIdpUnavailable("identity provider is unavailable").WithCause(err)
	case errors.Is(err, biz.ErrIdpLinkPasswordRequired):
		return identityv1.ErrorAuthnErrorReasonIdpLinkPasswordRequired("password confirmation is unavailable for this account").WithCause(err)
	case errors.Is(err, biz.ErrUnauthenticated):
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required").WithCause(err)
	default:
		return kerrors.InternalServer("identity authentication failed", "authentication failed").WithCause(err)
	}
}
