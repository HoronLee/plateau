package biz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/password"
)

// InitialUserCreator creates the initial active, email-verified identity user.
type InitialUserCreator interface {
	CreateInitialUser(context.Context, string, string, string, string, time.Time) error
}

// UserInitializer creates the configured initial active user.
type UserInitializer struct {
	displayEmail    string
	canonicalEmail  string
	initialPassword string
	users           UserRepo
	creator         InitialUserCreator
	log             *slog.Logger
	now             func() time.Time
}

// NewUserInitializer validates immutable initialization dependencies.
func NewUserInitializer(config *identityconf.Identity, users UserRepo, creator InitialUserCreator, logger *slog.Logger) (*UserInitializer, error) {
	if config == nil || users == nil || creator == nil {
		return nil, fmt.Errorf("user initializer: dependency is nil")
	}
	if err := config.Apply(); err != nil {
		return nil, fmt.Errorf("user initializer config: %w", err)
	}
	displayEmail := strings.TrimSpace(config.GetBootstrapUserEmail())
	canonicalEmail := security.NormalizeEmail(displayEmail)
	if canonicalEmail == "" {
		return nil, fmt.Errorf("user initializer: email is empty")
	}
	initialPassword := config.GetBootstrapUserPassword()
	if initialPassword != "" {
		if err := ValidatePassword(initialPassword); err != nil {
			return nil, fmt.Errorf("user initializer password: %w", err)
		}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &UserInitializer{
		displayEmail:    displayEmail,
		canonicalEmail:  canonicalEmail,
		initialPassword: initialPassword,
		users:           users,
		creator:         creator,
		log:             logger.With("scope", "identity/startup"),
		now:             time.Now,
	}, nil
}

// Initialize creates the initial user idempotently using the configured Secret password on first creation.
func (initializer *UserInitializer) Initialize(ctx context.Context) error {
	user, err := initializer.users.FindByEmailIncludingDeleted(ctx, initializer.canonicalEmail)
	switch {
	case err == nil:
	case errors.Is(err, ErrNotFound):
		user, err = initializer.create(ctx)
		if err != nil {
			if !errors.Is(err, ErrAlreadyExists) {
				return err
			}
			user, err = initializer.users.FindByEmailIncludingDeleted(ctx, initializer.canonicalEmail)
			if err != nil {
				return fmt.Errorf("load concurrently created bootstrap user: %w", err)
			}
		}
	default:
		return fmt.Errorf("find bootstrap user: %w", err)
	}
	if user.GetDeleteTime() != nil {
		initializer.log.WarnContext(ctx, "bootstrap user exists in soft-deleted state; skipping creation", "email", initializer.displayEmail, "user_id", user.GetUserId())
		return nil
	}
	if user.GetStatus() != identityv1.UserStatus_USER_STATUS_ACTIVE || !user.GetEmailVerified() {
		initializer.log.WarnContext(ctx, "bootstrap user exists in inactive or unverified state; skipping creation", "email", initializer.displayEmail, "user_id", user.GetUserId(), "status", user.GetStatus().String(), "email_verified", user.GetEmailVerified())
		return nil
	}
	return nil
}
func (initializer *UserInitializer) create(ctx context.Context) (*identityv1.User, error) {
	if initializer.initialPassword == "" {
		return nil, fmt.Errorf("bootstrap user %q does not exist and bootstrap_user_password is not configured", initializer.displayEmail)
	}
	userID, err := NewUserID()
	if err != nil {
		return nil, err
	}
	passwordHash, err := password.Hash(initializer.initialPassword)
	if err != nil {
		return nil, fmt.Errorf("hash bootstrap user password: %w", err)
	}
	if err := initializer.creator.CreateInitialUser(ctx, userID, initializer.displayEmail, initializer.canonicalEmail, passwordHash, initializer.now()); err != nil {
		return nil, fmt.Errorf("create bootstrap user: %w", err)
	}

	initializer.log.InfoContext(ctx, "bootstrap user created", "email", initializer.displayEmail, "user_id", userID)
	email := initializer.displayEmail
	return &identityv1.User{
		Name: identityv1.NewUserName(userID).MustFormat(), UserId: userID, Email: &email,
		Status:          identityv1.UserStatus_USER_STATUS_ACTIVE,
		EmailVerified:   true,
		RequiredActions: []identityv1.UserRequiredAction{identityv1.UserRequiredAction_USER_REQUIRED_ACTION_UPDATE_PASSWORD},
	}, nil
}
