package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	blogauthv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/auth/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	"github.com/Servora-Kit/plateau/security/authn/session"
	securityoidc "github.com/Servora-Kit/plateau/security/oidc"
	"github.com/alexedwards/scs/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

const (
	oidcLoginPath    = "/v1/blog/auth/login"
	oidcCallbackPath = "/v1/blog/auth/callback"
	studioWebPath    = "/studio"
)

// AuthService implements plateau.blog.auth.v1.AuthServiceServer and browser OIDC handshake routes.
type AuthService struct {
	blogauthv1.UnimplementedAuthServiceServer
	uc          *biz.AuthUsecase
	profilePlan *corecrud.ResourcePlan[*blogprofilev1.Profile]
	oidcRP      *securityoidc.RelyingParty
	manager     *scs.SessionManager
	log         *slog.Logger
}

// NewAuthService constructs AuthService.
func NewAuthService(
	uc *biz.AuthUsecase,
	oidcCfg *oidcpb.OIDCClient,
	manager *scs.SessionManager,
	l *slog.Logger,
) (*AuthService, error) {
	if uc == nil || manager == nil {
		return nil, fmt.Errorf("blog auth service: dependency is nil")
	}
	oidcRP, err := securityoidc.NewRelyingParty(context.Background(), oidcCfg)
	if err != nil {
		return nil, fmt.Errorf("blog auth service: %w", err)
	}
	if l == nil {
		l = slog.Default()
	}
	return &AuthService{
		uc:          uc,
		profilePlan: corecrud.MustBuildResourcePlan[*blogprofilev1.Profile](blogprofilev1.ProfileCRUDDescriptor()),
		oidcRP:      oidcRP,
		manager:     manager,
		log:         l.With("scope", "blog/service/auth"),
	}, nil
}

// RegisterOIDCHTTP mounts browser OIDC login redirect and callback endpoints.
func (s *AuthService) RegisterOIDCHTTP(srv *khttp.Server, auditor audit.Auditor) {
	srv.Handle(oidcLoginPath, http.HandlerFunc(s.handleLogin))
	srv.Handle(
		oidcCallbackPath,
		audit.HTTPHandler(auditor, "plateau.blog.auth.callback.v1", audit.CategoryAuthn)(http.HandlerFunc(s.handleCallback)),
	)
}

func (s *AuthService) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if err := s.oidcRP.BeginLogin(w, r, studioWebPath); err != nil {
		s.log.ErrorContext(r.Context(), "OIDC BeginLogin failed", "err", err)
		http.Redirect(w, r, studioWebPath+"?auth_error=service_unavailable", http.StatusFound)
	}
}

func (s *AuthService) handleCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	user, returnTo, err := s.oidcRP.CompleteLogin(w, r)
	if err != nil {
		_ = s.manager.Destroy(r.Context())
		switch {
		case errors.Is(err, securityoidc.ErrAccessDenied):
			audit.SetError(r.Context(), "OIDC_LOGIN_CANCELLED", "user cancelled OIDC login")
			http.Redirect(w, r, studioWebPath+"?auth_error=login_cancelled", http.StatusFound)
		case errors.Is(err, securityoidc.ErrProviderUnavailable):
			audit.SetError(r.Context(), "OIDC_PROVIDER_UNAVAILABLE", "identity provider is unavailable")
			s.log.ErrorContext(r.Context(), "OIDC CompleteLogin provider unavailable", "err", err)
			http.Redirect(w, r, studioWebPath+"?auth_error=service_unavailable", http.StatusFound)
		default:
			audit.SetError(r.Context(), "OIDC_LOGIN_FAILED", "OIDC callback verification failed")
			http.Redirect(w, r, studioWebPath+"?auth_error=login_failed", http.StatusFound)
		}
		return
	}

	audit.SetActor(r.Context(), security.Actor{Type: security.ActorTypeHuman, ID: user.GetUserId()})
	if resName, fmtErr := identityv1.NewUserName(user.GetUserId()).Format(); fmtErr == nil {
		audit.SetResource(r.Context(), identityv1.UserResourceType, resName)
	}

	if _, syncErr := s.uc.SyncLoginUser(r.Context(), user); syncErr != nil {
		s.log.WarnContext(r.Context(), "sync local blog profile snapshot during callback failed", "user_id", user.GetUserId(), "err", syncErr)
	}

	if err := session.SaveUser(r.Context(), s.manager, user); err != nil {
		_ = s.manager.Destroy(r.Context())
		audit.SetError(r.Context(), "SESSION_PERSIST_FAILED", "blog session persistence failed")
		s.log.ErrorContext(r.Context(), "persist blog session failed during callback", "err", err)
		http.Redirect(w, r, studioWebPath+"?auth_error=service_unavailable", http.StatusFound)
		return
	}

	http.Redirect(w, r, returnTo, http.StatusFound)
}

func (s *AuthService) GetSession(ctx context.Context, _ *blogauthv1.GetSessionRequest) (*blogauthv1.GetSessionResponse, error) {
	user, ok := session.UserFrom(ctx)
	actor, actorErr := requireHumanActor(ctx)
	if !ok || actorErr != nil {
		return nil, securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authentication required")
	}

	role, profile, err := s.uc.ResolveSession(ctx, actor, user)
	if err != nil {
		return nil, authError(ctx, err)
	}
	cleanProfile, err := s.profilePlan.ToResponse(profile)
	if err != nil {
		return nil, err
	}
	return &blogauthv1.GetSessionResponse{
		User:    user,
		Role:    role,
		Profile: cleanProfile,
	}, nil
}

func (s *AuthService) Logout(ctx context.Context, _ *blogauthv1.LogoutRequest) (*blogauthv1.LogoutResponse, error) {
	if actor, err := requireHumanActor(ctx); err == nil {
		if resName, fmtErr := identityv1.NewUserName(actor.ID).Format(); fmtErr == nil {
			audit.SetResource(ctx, identityv1.UserResourceType, resName)
		}
	}
	if err := s.manager.Destroy(ctx); err != nil {
		return nil, kerrors.InternalServer("SESSION_DESTROY_FAILED", "failed to destroy local blog session").WithCause(err)
	}
	return &blogauthv1.LogoutResponse{}, nil
}

func authError(ctx context.Context, err error) error {
	if errors.Is(err, biz.ErrDownstreamUnavailable) {
		return kerrors.ServiceUnavailable("DOWNSTREAM_UNAVAILABLE", "auth dependency is unavailable").WithCause(err)
	}
	return localServiceError(ctx, err)
}
