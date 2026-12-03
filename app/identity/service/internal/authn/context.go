package authn

import (
	"context"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
)

type identityContextKey struct{}

type identity struct {
	user    *identityv1.User
	session *biz.LoginSession
}

func withIdentity(ctx context.Context, value *identity) context.Context {
	return context.WithValue(ctx, identityContextKey{}, value)
}

// From returns the Identity User and Session resolved by session authentication.
func From(ctx context.Context) (*identityv1.User, *biz.LoginSession, error) {
	if ctx == nil {
		return nil, nil, biz.ErrUnauthenticated
	}
	value, ok := ctx.Value(identityContextKey{}).(*identity)
	if !ok || value == nil || value.user == nil || value.session == nil {
		return nil, nil, biz.ErrUnauthenticated
	}
	return value.user, value.session, nil
}
