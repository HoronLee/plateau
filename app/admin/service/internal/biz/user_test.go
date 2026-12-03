package biz

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeIdentityUserRepo struct {
	listFn   func(context.Context, *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error)
	createFn func(context.Context, *identityv1.CreateUserRequest) (*identityv1.User, error)
	emailFn  func(context.Context, *identityv1.SendUserVerificationEmailRequest) error
	updateFn func(context.Context, *identityv1.UpdateUserRequest) (*identityv1.User, error)
}

func (f *fakeIdentityUserRepo) ListUsers(ctx context.Context, req *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
	if f.listFn != nil {
		return f.listFn(ctx, req)
	}
	return &identityv1.ListUsersResponse{}, nil
}

func (f *fakeIdentityUserRepo) GetUser(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error) {
	return &identityv1.User{}, nil
}

func (f *fakeIdentityUserRepo) CreateUser(ctx context.Context, req *identityv1.CreateUserRequest) (*identityv1.User, error) {
	if f.createFn != nil {
		return f.createFn(ctx, req)
	}
	return &identityv1.User{Name: "users/u-1", UserId: "u-1"}, nil
}

func (f *fakeIdentityUserRepo) SendUserVerificationEmail(ctx context.Context, req *identityv1.SendUserVerificationEmailRequest) error {
	if f.emailFn != nil {
		return f.emailFn(ctx, req)
	}
	return nil
}

func (f *fakeIdentityUserRepo) UpdateUser(ctx context.Context, req *identityv1.UpdateUserRequest) (*identityv1.User, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, req)
	}
	return req.GetUser(), nil
}

func (f *fakeIdentityUserRepo) SetUserPassword(context.Context, *identityv1.SetUserPasswordRequest) error {
	return nil
}

func (f *fakeIdentityUserRepo) RevokeUserSessions(context.Context, *identityv1.RevokeUserSessionsRequest) error {
	return nil
}

func (f *fakeIdentityUserRepo) DisableUser(context.Context, *identityv1.DisableUserRequest) (*identityv1.User, error) {
	return &identityv1.User{}, nil
}

func (f *fakeIdentityUserRepo) EnableUser(context.Context, *identityv1.EnableUserRequest) (*identityv1.User, error) {
	return &identityv1.User{}, nil
}

func (f *fakeIdentityUserRepo) DeleteUser(context.Context, *identityv1.DeleteUserRequest) (*identityv1.User, error) {
	return &identityv1.User{}, nil
}

func (f *fakeIdentityUserRepo) UndeleteUser(context.Context, *identityv1.UndeleteUserRequest) (*identityv1.User, error) {
	return &identityv1.User{}, nil
}

func (f *fakeIdentityUserRepo) ExpungeUser(context.Context, *identityv1.ExpungeUserRequest) error {
	return nil
}

type fakeSeedRepo struct {
	hasSuperAdmin    bool
	hasSuperAdminErr error
	seededIDs        []string
}

func (f *fakeSeedRepo) HasSuperAdmin(context.Context) (bool, error) {
	if f.hasSuperAdminErr != nil {
		return false, f.hasSuperAdminErr
	}
	return f.hasSuperAdmin, nil
}

func (f *fakeSeedRepo) EnsureAdminTuple(_ context.Context, userID string) error {
	f.seededIDs = append(f.seededIDs, userID)
	f.hasSuperAdmin = true
	return nil
}

func newTestAuthorizer(t *testing.T, handler http.HandlerFunc) *openfga.Authorizer {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	sdk, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               srv.URL,
		StoreId:              "01H00000000000000000000000",
		AuthorizationModelId: "01H00000000000000000000001",
	})
	if err != nil {
		t.Fatal(err)
	}
	authz, err := openfga.NewDefault(sdk)
	if err != nil {
		t.Fatal(err)
	}
	return authz
}

func TestUserUsecaseProtectionCreateAndUpdateRules(t *testing.T) {
	adminUsers := map[string]bool{"user:fellow-admin": true}
	var failFGA bool
	authz := newTestAuthorizer(t, func(w http.ResponseWriter, r *http.Request) {
		if failFGA {
			http.Error(w, "openfga down", http.StatusServiceUnavailable)
			return
		}
		var payload struct {
			TupleKey struct {
				User     string `json:"user"`
				Relation string `json:"relation"`
				Object   string `json:"object"`
			} `json:"tuple_key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.Header().Set("Content-Type", "application/json")
		if payload.TupleKey.Relation == RelationOperator &&
			payload.TupleKey.Object == "platform:default" &&
			adminUsers[payload.TupleKey.User] {
			_, _ = w.Write([]byte(`{"allowed":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"allowed":false}`))
	})

	var lastUpdate *identityv1.UpdateUserRequest
	var lastCreate *identityv1.CreateUserRequest
	var emailSent bool
	var emailErr error
	repo := &fakeIdentityUserRepo{
		createFn: func(_ context.Context, req *identityv1.CreateUserRequest) (*identityv1.User, error) {
			lastCreate = req
			return &identityv1.User{Name: "users/new-1", UserId: "new-1"}, nil
		},
		emailFn: func(context.Context, *identityv1.SendUserVerificationEmailRequest) error {
			emailSent = true
			return emailErr
		},
		updateFn: func(_ context.Context, req *identityv1.UpdateUserRequest) (*identityv1.User, error) {
			lastUpdate = req
			return req.GetUser(), nil
		},
	}

	uc, err := NewUserUsecase(repo, authz, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Missing actor is rejected.
	if _, err := uc.DisableUser(t.Context(), identityv1.NewUserName("target-1"), "", ""); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("missing actor err = %v, want ErrUnauthenticated", err)
	}

	ctx := security.WithActor(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "operator-1"})

	// Self-protection across DisableUser, DeleteUser, ExpungeUser.
	if _, err := uc.DisableUser(ctx, identityv1.NewUserName("operator-1"), "", ""); !errors.Is(err, ErrSelfActionForbidden) {
		t.Fatalf("self disable err = %v, want ErrSelfActionForbidden", err)
	}
	if _, err := uc.DeleteUser(ctx, identityv1.NewUserName("operator-1")); !errors.Is(err, ErrSelfActionForbidden) {
		t.Fatalf("self delete err = %v, want ErrSelfActionForbidden", err)
	}
	if err := uc.ExpungeUser(ctx, identityv1.NewUserName("operator-1")); !errors.Is(err, ErrSelfActionForbidden) {
		t.Fatalf("self expunge err = %v, want ErrSelfActionForbidden", err)
	}

	// Fellow-admin protection across DisableUser, DeleteUser, ExpungeUser.
	if _, err := uc.DisableUser(ctx, identityv1.NewUserName("fellow-admin"), "", ""); !errors.Is(err, ErrTargetIsAdmin) {
		t.Fatalf("fellow admin disable err = %v, want ErrTargetIsAdmin", err)
	}
	if _, err := uc.DeleteUser(ctx, identityv1.NewUserName("fellow-admin")); !errors.Is(err, ErrTargetIsAdmin) {
		t.Fatalf("fellow admin delete err = %v, want ErrTargetIsAdmin", err)
	}
	if err := uc.ExpungeUser(ctx, identityv1.NewUserName("fellow-admin")); !errors.Is(err, ErrTargetIsAdmin) {
		t.Fatalf("fellow admin expunge err = %v, want ErrTargetIsAdmin", err)
	}

	// OpenFGA outage during protection check fails closed by propagating the error.
	failFGA = true
	if _, err := uc.DeleteUser(ctx, identityv1.NewUserName("normal-user")); err == nil {
		t.Fatal("expected OpenFGA failure to fail closed")
	}
	failFGA = false

	// CreateUser preserves tri-state require_password_change and degrades gracefully on email failure.
	emailErr = identityv1.ErrorUserErrorReasonVerificationEmailFailed("smtp down")
	created, sent, err := uc.CreateUser(ctx, &adminv1.CreateUserRequest{
		User:                  &identityv1.User{Email: proto.String("u@example.com")},
		Password:              "StrongPass!123",
		RequirePasswordChange: proto.Bool(false),
	})
	if err != nil || sent || created.GetUserId() != "new-1" || lastCreate.RequirePasswordChange == nil || lastCreate.GetRequirePasswordChange() {
		t.Fatalf("CreateUser(email fail) created=%+v sent=%v err=%v", created, sent, err)
	}
	if !emailSent {
		t.Fatal("expected SendUserVerificationEmail to be attempted")
	}

	// UpdateUser enforces the 7-field profile whitelist and strips email from payload.
	for _, badMask := range [][]string{
		nil,
		{"email"},
		{"profile.name", "status"},
		{"profile"},
	} {
		if _, err := uc.UpdateUser(ctx, identityv1.NewUserName("u-1"), &identityv1.User{}, &fieldmaskpb.FieldMask{Paths: badMask}); !errors.Is(err, ErrInvalidUpdateMask) {
			t.Fatalf("UpdateUser(badMask=%v) err = %v, want ErrInvalidUpdateMask", badMask, err)
		}
	}

	allSeven := []string{
		"profile.name",
		"profile.given_name",
		"profile.family_name",
		"profile.nickname",
		"profile.preferred_username",
		"profile.picture",
		"profile.locale",
		"profile.name", // duplicate should be deduplicated
	}
	_, err = uc.UpdateUser(ctx, identityv1.NewUserName("u-1"), &identityv1.User{
		Email:   proto.String("tamper@example.com"),
		Profile: &identityv1.UserProfile{Name: proto.String("Alice")},
	}, &fieldmaskpb.FieldMask{Paths: allSeven})
	if err != nil {
		t.Fatalf("UpdateUser(all 7 fields) error = %v", err)
	}
	if lastUpdate.GetUser().Email != nil {
		t.Fatal("UpdateUser did not strip Email field from payload")
	}
	if len(lastUpdate.GetUpdateMask().GetPaths()) != 7 {
		t.Fatalf("UpdateMask paths = %v, want 7 unique paths", lastUpdate.GetUpdateMask().GetPaths())
	}
}

func TestSeedInitializerEnsureModes(t *testing.T) {
	var users []*identityv1.User
	repo := &fakeIdentityUserRepo{
		listFn: func(context.Context, *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
			return &identityv1.ListUsersResponse{Users: users}, nil
		},
	}
	seedRepo := &fakeSeedRepo{}
	seed, err := NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String("Admin@Plateau.Local"),
	}, repo, seedRepo, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. User not created in Identity yet -> returns nil, Seeded() stays false.
	if err := seed.Ensure(t.Context()); err != nil || seed.Seeded() {
		t.Fatalf("Ensure(missing user) err=%v seeded=%v", err, seed.Seeded())
	}

	// 2. Soft-deleted user in Identity -> skipped, Seeded() stays false.
	users = []*identityv1.User{{
		UserId:     "deleted-admin",
		Email:      proto.String("admin@plateau.local"),
		DeleteTime: timestamppb.Now(),
	}}
	if err := seed.Ensure(t.Context()); err != nil || seed.Seeded() {
		t.Fatalf("Ensure(soft-deleted user) err=%v seeded=%v", err, seed.Seeded())
	}

	// 3. Active user -> writes tuple once and marks Seeded() == true.
	users = []*identityv1.User{{
		UserId: "active-admin",
		Email:  proto.String("admin@plateau.local"),
	}}
	if err := seed.Ensure(t.Context()); err != nil || !seed.Seeded() {
		t.Fatalf("Ensure(active user) err=%v seeded=%v", err, seed.Seeded())
	}
	if err := seed.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seedRepo.seededIDs, []string{"active-admin"}) {
		t.Fatalf("seededIDs = %v, want [active-admin]", seedRepo.seededIDs)
	}

	// 4. Handover: existing super_admin already present in OpenFGA -> skips writing bootstrap_admin_email
	//    even when bootstrap user is active (or deleted/missing) and marks Seeded() == true.
	handoverRepo := &fakeSeedRepo{hasSuperAdmin: true}
	handoverSeed, err := NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String("Admin@Plateau.Local"),
	}, repo, handoverRepo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handoverSeed.Ensure(t.Context()); err != nil || !handoverSeed.Seeded() {
		t.Fatalf("Ensure(existing super_admin) err=%v seeded=%v", err, handoverSeed.Seeded())
	}
	if len(handoverRepo.seededIDs) != 0 {
		t.Fatalf("Ensure(existing super_admin) unexpectedly wrote tuples: %v", handoverRepo.seededIDs)
	}

	// 5. OpenFGA HasSuperAdmin failure -> fails fast without marking Seeded().
	fgaErrRepo := &fakeSeedRepo{hasSuperAdminErr: errors.New("openfga unavailable")}
	fgaErrSeed, err := NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String("Admin@Plateau.Local"),
	}, repo, fgaErrRepo, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := fgaErrSeed.Ensure(t.Context()); err == nil || fgaErrSeed.Seeded() {
		t.Fatalf("Ensure(openfga error) err=%v seeded=%v, want error & seeded=false", err, fgaErrSeed.Seeded())
	}

	// 6. Identity ListUsers failure still fails fast even when OpenFGA already has a super_admin.
	badIdentityRepo := &fakeIdentityUserRepo{
		listFn: func(context.Context, *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
			return nil, errors.New("invalid client_secret")
		},
	}
	badIdentitySeed, err := NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String("Admin@Plateau.Local"),
	}, badIdentityRepo, &fakeSeedRepo{hasSuperAdmin: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := badIdentitySeed.Ensure(t.Context()); err == nil || badIdentitySeed.Seeded() {
		t.Fatalf("Ensure(identity error) err=%v seeded=%v, want error & seeded=false", err, badIdentitySeed.Seeded())
	}
}
