package data

import (
	"context"
	"fmt"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/identity/service/internal/data/ent"
)

type initialUserCreator struct{ ent *entmodel.Client }

// NewInitialUserCreator provides the startup-only active User creation path.
func NewInitialUserCreator(data *Data) (biz.InitialUserCreator, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("initial user creator: data is nil")
	}
	return &initialUserCreator{ent: data.ent}, nil
}

func (creator *initialUserCreator) CreateInitialUser(ctx context.Context, userID, email, canonical, passwordHash string, now time.Time) error {
	if userID == "" || email == "" || canonical == "" || passwordHash == "" {
		return fmt.Errorf("initial user creator: required identity fields are missing")
	}
	if now.IsZero() {
		now = time.Now()
	}
	resource := &identityv1.User{
		UserId:          userID,
		Email:           &email,
		RequiredActions: []identityv1.UserRequiredAction{identityv1.UserRequiredAction_USER_REQUIRED_ACTION_UPDATE_PASSWORD},
	}
	return createUserAggregate(ctx, creator.ent, resource, passwordHash, canonical, biz.UserStatusActive, &now, now)
}
