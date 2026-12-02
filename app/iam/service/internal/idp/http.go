package idp

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	authnpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/authn/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	iamauthn "github.com/Servora-Kit/plateau/app/iam/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/iam/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	httpsession "github.com/Servora-Kit/plateau/security/session"
	"github.com/alexedwards/scs/v2"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

// Handler serves browser-facing external identity provider redirect start and callback endpoints.
type Handler struct {
	registry       *Registry
	handshake      *HandshakeManager
	authentication *biz.AuthenticationUsecase
	account        *biz.AccountUsecase
	sessions       *biz.SessionUsecase
	manager        *scs.SessionManager
}

// NewHandler wires external identity provider HTTP redirect and callback dependencies.
func NewHandler(
	registry *Registry,
	handshake *HandshakeManager,
	authentication *biz.AuthenticationUsecase,
	account *biz.AccountUsecase,
	sessions *biz.SessionUsecase,
	manager *scs.SessionManager,
) (*Handler, error) {
	if registry == nil || handshake == nil || authentication == nil || account == nil || sessions == nil || manager == nil {
		return nil, fmt.Errorf("idp http handler: dependency is nil")
	}
	return &Handler{
		registry:       registry,
		handshake:      handshake,
		authentication: authentication,
		account:        account,
		sessions:       sessions,
		manager:        manager,
	}, nil
}

// RegisterHTTPServer mounts GET /v1/iam/authn/idp/{idp_id}/start and audited GET /v1/iam/authn/idp/{idp_id}/callback.
func RegisterHTTPServer(s *khttp.Server, handler *Handler, auditor audit.Auditor) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/iam/authn/idp/{idp_id}/start", handler.Start)
	mux.Handle(
		"GET /v1/iam/authn/idp/{idp_id}/callback",
		audit.HTTPHandler(auditor, "plateau.iam.authn.idp.callback.v1", audit.CategoryAuthn)(http.HandlerFunc(handler.Callback)),
	)
	s.HandlePrefix("/v1/iam/authn/idp/", mux)
}

// Start validates browser session/flow ownership, writes the encrypted handshake cookie, and redirects to the upstream IdP.
func (h *Handler) Start(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if !httpsession.Loaded(ctx, h.manager) {
		http.Error(w, "browser session is unavailable", http.StatusInternalServerError)
		return
	}

	idpID := strings.TrimSpace(r.PathValue("idp_id"))
	if !biz.ValidateIdpID(idpID) {
		http.Error(w, "invalid identity provider identifier", http.StatusBadRequest)
		return
	}

	query := r.URL.Query()
	intent := strings.TrimSpace(query.Get("intent"))
	flowID := strings.TrimSpace(query.Get("flow"))

	switch {
	case intent == IntentLink && flowID == "":
		loginID := h.manager.GetString(ctx, iamauthn.LoginReferenceKey)
		user, loginSession, err := h.sessions.Resolve(ctx, loginID)
		if err != nil {
			http.Redirect(w, r, "/login/", http.StatusFound)
			return
		}
		if err := h.account.CanStartExternalLink(ctx, user.GetUserId(), idpID); err != nil {
			if errors.Is(err, biz.ErrIdentityAlreadyLinked) {
				http.Redirect(w, r, "/account/security/?link_error=already_linked", http.StatusFound)
				return
			}
			http.Redirect(w, r, "/account/security/?link_error=idp_unavailable", http.StatusFound)
			return
		}
		adapter, err := h.registry.Resolve(ctx, idpID)
		if err != nil {
			http.Redirect(w, r, "/account/security/?link_error=idp_unavailable", http.StatusFound)
			return
		}
		state, nonce, verifier, err := h.handshake.Issue(w, HandshakePayload{
			IdpID:          idpID,
			Intent:         IntentLink,
			UserID:         user.GetUserId(),
			LoginSessionID: loginSession.ID,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, adapter.AuthURL(state, nonce, verifier), http.StatusFound)

	case flowID != "" && (intent == "" || intent == IntentLogin):
		ownerToken := h.manager.GetString(ctx, iamauthn.AuthFlowOwnerKey)
		ownerHash, err := h.authentication.PrepareIdpLoginFlow(ctx, ownerToken, flowID)
		if err != nil {
			http.Redirect(w, r, "/login/?idp_error=flow_expired", http.StatusFound)
			return
		}
		adapter, err := h.registry.Resolve(ctx, idpID)
		if err != nil {
			http.Redirect(w, r, loginErrorURL(flowID, "idp_unavailable"), http.StatusFound)
			return
		}
		state, nonce, verifier, err := h.handshake.Issue(w, HandshakePayload{
			IdpID:     idpID,
			Intent:    IntentLogin,
			FlowID:    flowID,
			OwnerHash: ownerHash,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, adapter.AuthURL(state, nonce, verifier), http.StatusFound)

	default:
		http.Error(w, "invalid federation start parameters", http.StatusBadRequest)
	}
}

// Callback verifies the handshake cookie and browser binding, exchanges the upstream code, and resolves login or account linking.
func (h *Handler) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if !httpsession.Loaded(ctx, h.manager) {
		audit.SetError(ctx, "SESSION_UNAVAILABLE", "browser session is unavailable")
		http.Error(w, "browser session is unavailable", http.StatusInternalServerError)
		return
	}

	idpID := strings.TrimSpace(r.PathValue("idp_id"))
	if idpName, err := iamidpv1.NewIdentityProviderName(idpID).Format(); err == nil {
		audit.SetResource(ctx, iamidpv1.IdentityProviderResourceType, idpName)
	}

	hs, err := h.handshake.Consume(w, r)
	if err != nil {
		audit.SetError(ctx, "HANDSHAKE_INVALID", "missing or invalid handshake cookie")
		http.Redirect(w, r, "/login/?idp_error=handshake_expired", http.StatusFound)
		return
	}
	audit.SetDetail(ctx, map[string]any{
		"idp_id": idpID,
		"intent": hs.Intent,
	})

	if !biz.ValidateIdpID(idpID) || subtle.ConstantTimeCompare([]byte(idpID), []byte(hs.IdpID)) != 1 {
		audit.SetError(ctx, "IDP_MISMATCH", "callback provider does not match handshake")
		http.Redirect(w, r, fallbackErrorURL(hs, "handshake_expired"), http.StatusFound)
		return
	}

	var linkedUserID string
	switch hs.Intent {
	case IntentLogin:
		ownerToken := h.manager.GetString(ctx, iamauthn.AuthFlowOwnerKey)
		if ownerToken == "" {
			audit.SetError(ctx, "OWNER_MISMATCH", "browser auth flow owner token is missing")
			http.Redirect(w, r, "/login/?idp_error=handshake_expired", http.StatusFound)
			return
		}
		currentOwnerHash := biz.HashOpaqueSecret(ownerToken)
		if subtle.ConstantTimeCompare([]byte(currentOwnerHash), []byte(hs.OwnerHash)) != 1 {
			audit.SetError(ctx, "OWNER_MISMATCH", "browser auth flow owner does not match handshake")
			http.Redirect(w, r, "/login/?idp_error=handshake_expired", http.StatusFound)
			return
		}

	case IntentLink:
		loginID := h.manager.GetString(ctx, iamauthn.LoginReferenceKey)
		if loginID == "" || subtle.ConstantTimeCompare([]byte(loginID), []byte(hs.LoginSessionID)) != 1 {
			audit.SetError(ctx, "SESSION_MISMATCH", "browser login session does not match handshake")
			http.Redirect(w, r, "/login/?idp_error=unauthenticated", http.StatusFound)
			return
		}
		user, _, resolveErr := h.sessions.Resolve(ctx, loginID)
		if resolveErr != nil || subtle.ConstantTimeCompare([]byte(user.GetUserId()), []byte(hs.UserID)) != 1 {
			audit.SetError(ctx, "SESSION_MISMATCH", "authenticated user does not match handshake")
			http.Redirect(w, r, "/login/?idp_error=unauthenticated", http.StatusFound)
			return
		}
		linkedUserID = user.GetUserId()
		audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: linkedUserID})
		audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(linkedUserID).MustFormat())
	}

	query := r.URL.Query()
	stateValues := query["state"]
	if len(stateValues) != 1 || subtle.ConstantTimeCompare([]byte(stateValues[0]), []byte(hs.State)) != 1 {
		audit.SetError(ctx, "STATE_MISMATCH", "oauth state parameter mismatch")
		http.Redirect(w, r, fallbackErrorURL(hs, "handshake_expired"), http.StatusFound)
		return
	}

	if query.Get("error") != "" {
		audit.SetError(ctx, "UPSTREAM_CANCELLED", "upstream authorization cancelled or denied")
		http.Redirect(w, r, fallbackErrorURL(hs, "cancelled"), http.StatusFound)
		return
	}

	codeValues := query["code"]
	if len(codeValues) != 1 || strings.TrimSpace(codeValues[0]) == "" {
		audit.SetError(ctx, "MISSING_CODE", "authorization code is missing")
		http.Redirect(w, r, fallbackErrorURL(hs, "handshake_expired"), http.StatusFound)
		return
	}

	adapter, err := h.registry.Resolve(ctx, idpID)
	if err != nil {
		audit.SetError(ctx, "IDP_UNAVAILABLE", "identity provider is disabled or unavailable")
		http.Redirect(w, r, fallbackErrorURL(hs, "idp_unavailable"), http.StatusFound)
		return
	}

	extIdentity, err := adapter.Exchange(ctx, codeValues[0], hs.Nonce, hs.CodeVerifier)
	if err != nil {
		if errors.Is(err, biz.ErrIdpUnavailable) {
			audit.SetError(ctx, "IDP_UNAVAILABLE", "upstream provider request failed")
			http.Redirect(w, r, fallbackErrorURL(hs, "idp_unavailable"), http.StatusFound)
			return
		}
		audit.SetError(ctx, "EXCHANGE_FAILED", "authorization code exchange or profile fetch failed")
		http.Redirect(w, r, fallbackErrorURL(hs, "exchange_failed"), http.StatusFound)
		return
	}

	if hs.Intent == IntentLink {
		if err := h.account.LinkExternalIdentity(ctx, linkedUserID, hs.LoginSessionID, idpID, *extIdentity); err != nil {
			switch {
			case errors.Is(err, biz.ErrIdentityAlreadyLinked):
				audit.SetError(ctx, "IDENTITY_ALREADY_LINKED", "external identity is already linked")
				http.Redirect(w, r, "/account/security/?link_error=already_linked", http.StatusFound)
			case errors.Is(err, biz.ErrIdpUnavailable):
				audit.SetError(ctx, "IDP_UNAVAILABLE", "identity provider is unavailable")
				http.Redirect(w, r, "/account/security/?link_error=idp_unavailable", http.StatusFound)
			default:
				audit.SetError(ctx, "LINK_FAILED", "failed to link external identity")
				http.Redirect(w, r, "/account/security/?link_error=exchange_failed", http.StatusFound)
			}
			return
		}
		http.Redirect(w, r, "/account/security/?linked="+url.QueryEscape(idpID), http.StatusFound)
		return
	}

	outcome, err := h.authentication.CompleteIdpCallback(ctx, hs.OwnerHash, hs.FlowID, idpID, *extIdentity)
	if err != nil {
		code, errQuery, keepFlow := mapLoginCallbackError(err)
		audit.SetError(ctx, code, "federated login resolution rejected")
		if keepFlow {
			http.Redirect(w, r, loginErrorURL(hs.FlowID, errQuery), http.StatusFound)
		} else {
			http.Redirect(w, r, "/login/?idp_error="+url.QueryEscape(errQuery), http.StatusFound)
		}
		return
	}

	if outcome.UserID != "" {
		audit.SetResource(ctx, userpb.UserResourceType, userpb.NewUserName(outcome.UserID).MustFormat())
		if outcome.Flow.GetState() != authnpb.AuthFlowState_AUTH_FLOW_STATE_CONFIRM_IDP_LINK {
			audit.SetActor(ctx, security.Actor{Type: security.ActorTypeHuman, ID: outcome.UserID})
		}
	}

	switch outcome.Flow.GetState() {
	case authnpb.AuthFlowState_AUTH_FLOW_STATE_COMPLETED:
		if outcome.LoginSession == nil || outcome.LoginSession.ID == "" {
			audit.SetError(ctx, "INTERNAL_ERROR", "completed auth flow missing login session")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		if err := h.manager.RenewToken(ctx); err != nil {
			audit.SetError(ctx, "SESSION_ERROR", "failed to renew session token")
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		h.manager.Put(ctx, iamauthn.LoginReferenceKey, outcome.LoginSession.ID)
		http.Redirect(w, r, outcome.Flow.GetContinueUrl(), http.StatusFound)

	case authnpb.AuthFlowState_AUTH_FLOW_STATE_REQUIRED_ACTION,
		authnpb.AuthFlowState_AUTH_FLOW_STATE_CONFIRM_IDP_LINK:
		if h.manager.Exists(ctx, iamauthn.LoginReferenceKey) {
			h.manager.Remove(ctx, iamauthn.LoginReferenceKey)
			if err := h.manager.RenewToken(ctx); err != nil {
				audit.SetError(ctx, "SESSION_ERROR", "failed to renew session token")
				http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				return
			}
		}
		http.Redirect(w, r, "/login/?flow="+url.QueryEscape(hs.FlowID), http.StatusFound)

	default:
		audit.SetError(ctx, "INTERNAL_ERROR", "unexpected flow state")
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}

func loginErrorURL(flowID, errCode string) string {
	return "/login/?flow=" + url.QueryEscape(flowID) + "&idp_error=" + url.QueryEscape(errCode)
}

func fallbackErrorURL(hs *HandshakePayload, errCode string) string {
	if hs.Intent == IntentLink {
		return "/account/security/?link_error=" + url.QueryEscape(errCode)
	}
	if hs.FlowID != "" {
		return loginErrorURL(hs.FlowID, errCode)
	}
	return "/login/?idp_error=" + url.QueryEscape(errCode)
}

func mapLoginCallbackError(err error) (auditCode, queryCode string, keepFlow bool) {
	switch {
	case errors.Is(err, biz.ErrIdpUserDisabled):
		return "USER_DISABLED", "user_disabled", true
	case errors.Is(err, biz.ErrIdpLinkRequiresExistingMethod):
		return "LINK_REQUIRES_EXISTING_METHOD", "link_requires_existing_method", true
	case errors.Is(err, biz.ErrIdpEmailUnverified):
		return "EMAIL_UNVERIFIED", "email_unverified", true
	case errors.Is(err, biz.ErrIdpSignupDisabled):
		return "SIGNUP_DISABLED", "signup_disabled", true
	case errors.Is(err, biz.ErrIdentityAlreadyLinked):
		return "IDENTITY_ALREADY_LINKED", "already_linked", true
	case errors.Is(err, biz.ErrIdpUnavailable):
		return "IDP_UNAVAILABLE", "idp_unavailable", true
	default:
		return "FLOW_EXPIRED", "flow_expired", false
	}
}
