package service

import (
	"context"
	"errors"
	"fmt"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	identityauthn "github.com/Servora-Kit/plateau/app/identity/service/internal/authn"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	"github.com/Servora-Kit/plateau/security/audit"
	sessions "github.com/Servora-Kit/plateau/security/session"
	"github.com/alexedwards/scs/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

type SessionService struct {
	identityv1.UnimplementedSessionServiceServer
	sessions *biz.SessionUsecase
	manager  *scs.SessionManager
}

func NewSessionService(sessions *biz.SessionUsecase, manager *scs.SessionManager) (*SessionService, error) {
	if sessions == nil || manager == nil {
		return nil, fmt.Errorf("session service: dependency is nil")
	}
	return &SessionService{sessions: sessions, manager: manager}, nil
}

func (s *SessionService) Logout(ctx context.Context, _ *identityv1.LogoutRequest) (*identityv1.LogoutResponse, error) {
	if !sessions.Loaded(ctx, s.manager) {
		return nil, sessionError(fmt.Errorf("HTTP session is not loaded"))
	}
	user, login, err := identityauthn.From(ctx)
	if err != nil {
		return nil, identityv1.ErrorSessionErrorReasonRevoked("session is not active")
	}
	audit.SetResource(ctx, identityv1.UserResourceType, identityv1.NewUserName(user.GetUserId()).MustFormat())
	if err := s.sessions.Logout(ctx, login.ID); err != nil {
		return nil, sessionError(err)
	}
	if err := s.manager.Destroy(ctx); err != nil {
		return nil, sessionError(err)
	}
	return &identityv1.LogoutResponse{}, nil
}

func sessionError(err error) error {
	if errors.Is(err, biz.ErrSessionRevoked) || errors.Is(err, biz.ErrUnauthenticated) {
		return identityv1.ErrorSessionErrorReasonRevoked("session is not active").WithCause(err)
	}
	return kerrors.InternalServer("identity session operation failed", "session operation failed").WithCause(err)
}
