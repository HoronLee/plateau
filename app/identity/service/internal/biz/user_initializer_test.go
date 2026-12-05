package biz

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security/password"
	"google.golang.org/protobuf/proto"
)

type fakeBootstrapCreator struct {
	users        *fakeAccountUsers
	calls        int
	passwordHash string
}

func (creator *fakeBootstrapCreator) CreateInitialUser(_ context.Context, userID, email, _ string, passwordHash string, _ time.Time) error {
	creator.calls++
	creator.passwordHash = passwordHash
	creator.users.user = &identityv1.User{
		Name: "users/" + userID, UserId: userID, Email: &email,
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE, EmailVerified: true,
		RequiredActions: []identityv1.UserRequiredAction{identityv1.UserRequiredAction_USER_REQUIRED_ACTION_UPDATE_PASSWORD},
	}
	return nil
}

func TestUserBootstrapCreatesOnceWithoutLoggingPlaintext(t *testing.T) {
	const initialPassword = "Plateau@2026"
	users := new(fakeAccountUsers)
	creator := &fakeBootstrapCreator{users: users}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	bootstrap, err := NewUserInitializer(
		&identityconf.Identity{
			BootstrapUserEmail:    proto.String(" Admin@Example.com "),
			BootstrapUserPassword: proto.String(initialPassword),
		},
		users, creator, logger,
	)
	if err != nil {
		t.Fatalf("NewUserInitializer() error = %v", err)
	}
	bootstrap.now = func() time.Time { return time.Unix(1_700_000_000, 0) }

	if err := bootstrap.Initialize(t.Context()); err != nil {
		t.Fatalf("first Initialize() error = %v", err)
	}
	if creator.calls != 1 {
		t.Fatalf("creator calls=%d", creator.calls)
	}
	match, _, err := password.Compare(initialPassword, creator.passwordHash)
	if err != nil || !match || initialPassword == creator.passwordHash {
		t.Fatalf("initial password hash match=%t error=%v", match, err)
	}
	if strings.Contains(output.String(), initialPassword) || strings.Contains(output.String(), "initial_password") {
		t.Fatalf("bootstrap log leaked plaintext password: %s", output.String())
	}

	if err := bootstrap.Initialize(t.Context()); err != nil {
		t.Fatalf("second Initialize() error = %v", err)
	}
	if creator.calls != 1 {
		t.Fatalf("repeated creator calls=%d", creator.calls)
	}
}

func TestUserBootstrapRequiresPasswordOnFirstCreation(t *testing.T) {
	users := new(fakeAccountUsers)
	creator := &fakeBootstrapCreator{users: users}
	bootstrap, err := NewUserInitializer(
		&identityconf.Identity{BootstrapUserEmail: proto.String("admin@example.com")},
		users, creator, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)),
	)
	if err != nil {
		t.Fatalf("NewUserInitializer() error = %v", err)
	}
	if err := bootstrap.Initialize(t.Context()); err == nil {
		t.Fatal("expected Initialize() error when bootstrap user does not exist and password is empty")
	}
	if creator.calls != 0 {
		t.Fatalf("creator calls=%d, want 0", creator.calls)
	}
}

func TestUserBootstrapAllowsEmptyPasswordWhenUserExists(t *testing.T) {
	email := "admin@example.com"
	users := &fakeAccountUsers{
		anyEmailUser: &identityv1.User{
			UserId:        "user-1",
			Email:         &email,
			Status:        identityv1.UserStatus_USER_STATUS_ACTIVE,
			EmailVerified: true,
		},
	}
	creator := &fakeBootstrapCreator{users: users}
	bootstrap, err := NewUserInitializer(
		&identityconf.Identity{BootstrapUserEmail: proto.String(email)},
		users, creator, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)),
	)
	if err != nil {
		t.Fatalf("NewUserInitializer() error = %v", err)
	}
	if err := bootstrap.Initialize(t.Context()); err != nil {
		t.Fatalf("Initialize() error = %v, want nil for existing bootstrap user without Secret password", err)
	}
	if creator.calls != 0 {
		t.Fatalf("creator calls=%d, want 0", creator.calls)
	}
}

func TestUserBootstrapRejectsInvalidConfiguredPassword(t *testing.T) {
	users := new(fakeAccountUsers)
	creator := &fakeBootstrapCreator{users: users}
	_, err := NewUserInitializer(
		&identityconf.Identity{
			BootstrapUserEmail:    proto.String("admin@example.com"),
			BootstrapUserPassword: proto.String("short"),
		},
		users, creator, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)),
	)
	if !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("NewUserInitializer() error = %v, want wrapping ErrInvalidPassword", err)
	}
}

func TestUserBootstrapWarnsAndAllowsInactiveOrSoftDeletedExistingUser(t *testing.T) {
	for _, tc := range []struct {
		name string
		user *identityv1.User
	}{
		{
			name: "disabled",
			user: &identityv1.User{UserId: "user-1", Status: identityv1.UserStatus_USER_STATUS_DISABLED},
		},
		{
			name: "pending verification",
			user: &identityv1.User{UserId: "user-1", Status: identityv1.UserStatus_USER_STATUS_PENDING_EMAIL_VERIFICATION},
		},
		{
			name: "soft deleted",
			user: &identityv1.User{
				UserId:        "user-1",
				Status:        identityv1.UserStatus_USER_STATUS_ACTIVE,
				EmailVerified: true,
				DeleteTime:    timestamppbFromUnix(1_700_000_000),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			users := &fakeAccountUsers{anyEmailUser: tc.user}
			creator := &fakeBootstrapCreator{users: users}
			bootstrap, err := NewUserInitializer(&identityconf.Identity{BootstrapUserEmail: proto.String("alice@example.com")}, users, creator, logger)
			if err != nil {
				t.Fatal(err)
			}
			if err := bootstrap.Initialize(t.Context()); err != nil {
				t.Fatalf("Initialize() error = %v, want startup allowed", err)
			}
			if creator.calls != 0 {
				t.Fatal("existing user was replaced")
			}
			if !strings.Contains(output.String(), "WARN") {
				t.Fatalf("expected warning log, got %s", output.String())
			}
		})
	}
}
