package biz

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestUserBootstrapCreatesOnceAndReusesIdentity(t *testing.T) {
	users := new(fakeAccountUsers)
	creator := &fakeBootstrapCreator{users: users}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	bootstrap, err := NewUserInitializer(
		&identityconf.Identity{BootstrapUserEmail: proto.String(" Admin@Example.com ")},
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
	var entry map[string]any
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		t.Fatalf("decode startup credential log: %v", err)
	}
	initialPassword, _ := entry["initial_password"].(string)
	match, _, err := password.Compare(initialPassword, creator.passwordHash)
	if err != nil || !match || initialPassword == creator.passwordHash {
		t.Fatalf("initial password handoff match=%t error=%v", match, err)
	}

	if err := bootstrap.Initialize(t.Context()); err != nil {
		t.Fatalf("second Initialize() error = %v", err)
	}
	if creator.calls != 1 {
		t.Fatalf("repeated creator calls=%d", creator.calls)
	}
	if strings.Count(output.String(), "initial_password") != 1 {
		t.Fatalf("initial password emitted more than once: %s", output.String())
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
