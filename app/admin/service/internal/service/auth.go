package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode"

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/oidc"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	"github.com/alexedwards/scs/v2"
	"github.com/go-kratos/kratos/v3/middleware"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
)

const (
	loginPath    = "/v1/admin/auth/login"
	callbackPath = "/v1/admin/auth/callback"
)

// AuthService owns the browser handshake and the local application session, not the Identity login.
type AuthService struct {
	adminv1.UnimplementedAuthServiceServer
	access  *biz.AccessUsecase
	rp      *oidc.RelyingParty
	manager *scs.SessionManager
}

func NewAuthService(access *biz.AccessUsecase, cfg *oidcpb.OIDCClient, app *bootstrapv1.App, manager *scs.SessionManager) (*AuthService, error) {
	if access == nil || manager == nil {
		return nil, fmt.Errorf("admin auth service: dependency is nil")
	}
	if cfg.GetRedirectUri() != strings.TrimRight(app.GetExternalUrl(), "/")+callbackPath ||
		(manager.Cookie.Secure && !strings.HasPrefix(cfg.GetRedirectUri(), "https://")) {
		return nil, fmt.Errorf("admin auth service: redirect_uri must match the public Admin callback")
	}
	rp, err := oidc.NewRelyingParty(context.Background(), cfg)
	if err != nil {
		return nil, fmt.Errorf("admin auth service: %w", err)
	}
	return &AuthService{access: access, rp: rp, manager: manager}, nil
}

// RegisterOIDCHTTP registers navigation endpoints outside the JSON RPC middleware chain.
func (s *AuthService) RegisterOIDCHTTP(srv *khttp.Server, auditor audit.Auditor) {
	srv.Handle(loginPath, http.HandlerFunc(s.login))
	srv.Handle(callbackPath, audit.HTTPHandler(auditor, "plateau.admin.auth.callback.v1", audit.CategoryAuthn)(http.HandlerFunc(s.callback)))
}

func (s *AuthService) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if err := s.rp.BeginLogin(w, r, "/"); err != nil {
		http.Redirect(w, r, "/login?error=login_failed", http.StatusFound)
	}
}

func (s *AuthService) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	ctx := r.Context()
	user, returnTo, err := s.rp.CompleteLogin(w, r)
	if err != nil {
		// An unverified cross-site callback must not log out an existing administrator.
		audit.SetError(ctx, "OIDC_LOGIN_FAILED", "OIDC callback failed")
		if errors.Is(err, oidc.ErrAccessDenied) {
			s.rejectLogin(w, r, "access_denied")
		} else {
			http.Redirect(w, r, "/login?error=login_failed", http.StatusFound)
		}
		return
	}

	actor := security.Actor{Type: security.ActorTypeHuman, ID: user.GetUserId()}
	audit.SetActor(ctx, actor)
	audit.SetResource(ctx, identityv1.UserResourceType, user.GetName())
	if err := s.access.CheckAccess(ctx, actor); err != nil {
		if errors.Is(err, biz.ErrAccessDenied) {
			audit.SetEventOverride(ctx, audit.AuthzDeniedEventType, audit.CategoryAuthz)
			audit.SetError(ctx, "SECURITY_ERROR_REASON_PERMISSION_DENIED", "admin access denied")
			s.rejectLogin(w, r, "access_denied")
		} else {
			audit.SetError(ctx, "ADMIN_ACCESS_CHECK_FAILED", "cannot verify admin access")
			s.rejectLogin(w, r, "login_failed")
		}
		return
	}

	// SaveUser rotates the SCS token. Store only the stable subject, never claims or permissions.
	if err := session.SaveUser(ctx, s.manager, &identityv1.User{UserId: actor.ID}); err != nil {
		audit.SetError(ctx, "SESSION_PERSIST_FAILED", "cannot establish admin session")
		s.rejectLogin(w, r, "login_failed")
		return
	}
	http.Redirect(w, r, adminReturnTo(returnTo), http.StatusFound)
}

// A verified but rejected login must not leave the browser signed in as a previous user.
func (s *AuthService) rejectLogin(w http.ResponseWriter, r *http.Request, code string) {
	if err := s.manager.Destroy(r.Context()); err != nil {
		http.Error(w, "failed to clear admin session", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/login?error="+code, http.StatusFound)
}

// The RP already excludes external URLs. Also reject encoded separators, traversal and
// protocol endpoints so a browser or the SPA cannot reinterpret the redirect as a new login.
func adminReturnTo(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(raw, "/") ||
		strings.HasPrefix(raw, "//") || strings.ContainsAny(u.Path, `\%`) || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return "/"
	}
	clean := path.Clean(u.Path)
	if (u.Path != "/" && clean != strings.TrimSuffix(u.Path, "/")) || clean == "/login" || strings.HasPrefix(clean, "/v1/") {
		return "/"
	}
	return raw
}

// RequireAdmin prevents a stale session from bypassing profile and access checks by
// calling a business RPC directly. GetAccess already checks both; logout remains local.
func (s *AuthService) RequireAdmin(next middleware.Handler) middleware.Handler {
	return func(ctx context.Context, req any) (any, error) {
		switch req.(type) {
		case *adminv1.GetAccessRequest, *adminv1.LogoutRequest:
			return next(ctx, req)
		}
		actor, _ := security.ActorFrom(ctx)
		if err := s.access.CheckAccess(ctx, actor); err != nil {
			return nil, accessError(ctx, err)
		}
		return next(ctx, req)
	}
}

func (s *AuthService) Logout(ctx context.Context, _ *adminv1.LogoutRequest) (*adminv1.LogoutResponse, error) {
	if actor, ok := security.ActorFrom(ctx); ok {
		audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(actor.ID).MustFormat())
	}
	if err := s.manager.Destroy(ctx); err != nil {
		return nil, securityerrorspb.ErrorSecurityErrorReasonInternal("failed to destroy admin session").WithCause(err)
	}
	return &adminv1.LogoutResponse{}, nil
}
