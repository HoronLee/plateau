package biz

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"testing"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security"
	"google.golang.org/protobuf/proto"
)

type stubAccessUserRepo struct {
	IdentityUserRepo
	listFn func(context.Context, *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error)
	getFn  func(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error)
}

func (s *stubAccessUserRepo) ListUsers(ctx context.Context, req *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
	if s.listFn != nil {
		return s.listFn(ctx, req)
	}
	return &identityv1.ListUsersResponse{}, nil
}

func (s *stubAccessUserRepo) GetUser(ctx context.Context, req *identityv1.GetUserRequest) (*identityv1.User, error) {
	if s.getFn != nil {
		return s.getFn(ctx, req)
	}
	return &identityv1.User{
		Name:          req.GetName(),
		UserId:        "u-admin",
		Email:         proto.String("admin@plateau.local"),
		EmailVerified: true,
		Status:        identityv1.UserStatus_USER_STATUS_ACTIVE,
	}, nil
}

type stubAccessSeedRepo struct {
	hasSuperAdmin bool
	ensuredUserID string
}

func (s *stubAccessSeedRepo) HasSuperAdmin(context.Context) (bool, error) {
	return s.hasSuperAdmin, nil
}

func (s *stubAccessSeedRepo) EnsureAdminTuple(_ context.Context, userID string) error {
	s.ensuredUserID = userID
	s.hasSuperAdmin = true
	return nil
}

func TestAccessUsecaseGetAccessAndLazyBootstrapSeed(t *testing.T) {
	if _, err := NewAccessUsecase(nil, nil, nil, nil); err == nil {
		t.Fatal("NewAccessUsecase(nil...) succeeded, want error")
	}

	granted := map[string]bool{}
	authz := newTestAuthorizer(t, func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Checks []struct {
				TupleKey struct {
					User     string `json:"user"`
					Relation string `json:"relation"`
					Object   string `json:"object"`
				} `json:"tuple_key"`
				CorrelationID string `json:"correlation_id"`
			} `json:"checks"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		result := make(map[string]any, len(payload.Checks))
		for _, item := range payload.Checks {
			result[item.CorrelationID] = map[string]bool{
				"allowed": item.TupleKey.Object == "platform:default" && granted[item.TupleKey.User+":"+item.TupleKey.Relation],
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result": result})
	})

	seedRepo := &stubAccessSeedRepo{}
	userRepo := &stubAccessUserRepo{
		listFn: func(context.Context, *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
			return &identityv1.ListUsersResponse{
				Users: []*identityv1.User{{
					Name:   "users/u-admin",
					UserId: "u-admin",
					Email:  proto.String("admin@plateau.local"),
					Status: identityv1.UserStatus_USER_STATUS_ACTIVE,
				}},
			}, nil
		},
	}
	seedRepoWithGrant := &stubAccessSeedRepo{}
	// Grant access_admin + manage_users when EnsureAdminTuple runs.
	seedInit, err := NewSeedInitializer(
		&adminconf.Admin{BootstrapAdminEmail: proto.String("admin@plateau.local")},
		userRepo,
		&stubSeedHookRepo{
			inner: seedRepoWithGrant,
			onEnsure: func(uid string) {
				granted["user:"+uid+":"+PermAccessAdmin] = true
				granted["user:"+uid+":"+PermManageUsers] = true
			},
		},
		slog.New(slog.DiscardHandler),
	)
	if err != nil {
		t.Fatal(err)
	}
	_ = seedRepo

	uc, err := NewAccessUsecase(authz, userRepo, seedInit, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Non-human actor -> ErrUnauthenticated.
	if _, err := uc.GetAccess(t.Context(), security.Actor{Type: security.ActorTypeService, ID: "admin"}); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("GetAccess(service actor) err = %v, want ErrUnauthenticated", err)
	}

	// 2. Cold-start bootstrap admin visits first time -> lazy seed runs before BatchCheck and returns active user + permissions.
	resp, err := uc.GetAccess(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "u-admin"})
	if err != nil {
		t.Fatalf("GetAccess(bootstrap admin) err = %v", err)
	}
	if !seedInit.Seeded() || seedRepoWithGrant.ensuredUserID != "u-admin" {
		t.Fatalf("expected lazy seed for u-admin, seeded=%v ensured=%q", seedInit.Seeded(), seedRepoWithGrant.ensuredUserID)
	}
	if resp.GetUser().GetUserId() != "u-admin" || !slices.Equal(resp.GetPermissions(), []string{PermAccessAdmin, PermManageUsers}) {
		t.Fatalf("unexpected GetAccess response: %+v", resp)
	}

	// 3. Ordinary user without access_admin -> ErrAccessDenied.
	if _, err := uc.GetAccess(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "u-member"}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("GetAccess(no access_admin) err = %v, want ErrAccessDenied", err)
	}

	// 4. User holding tuple in OpenFGA but disabled or deleted in Identity -> ErrAccessDenied.
	userRepo.getFn = func(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error) {
		return &identityv1.User{
			Name:   "users/u-admin",
			UserId: "u-admin",
			Status: identityv1.UserStatus_USER_STATUS_DISABLED,
		}, nil
	}
	if _, err := uc.GetAccess(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "u-admin"}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("GetAccess(disabled user) err = %v, want ErrAccessDenied", err)
	}

	for _, user := range []*identityv1.User{
		{UserId: "u-admin", Status: identityv1.UserStatus_USER_STATUS_ACTIVE},
		{UserId: "u-admin", Status: identityv1.UserStatus_USER_STATUS_ACTIVE, EmailVerified: true, RequiredActions: []identityv1.UserRequiredAction{identityv1.UserRequiredAction_USER_REQUIRED_ACTION_UPDATE_PASSWORD}},
		{UserId: "u-other", Status: identityv1.UserStatus_USER_STATUS_ACTIVE, EmailVerified: true},
	} {
		userRepo.getFn = func(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error) {
			return user, nil
		}
		if _, err := uc.GetAccess(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "u-admin"}); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("GetAccess(ineligible user %v) err = %v, want ErrAccessDenied", user, err)
		}
	}

	userRepo.getFn = func(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error) {
		return nil, identityv1.ErrorUserErrorReasonNotFound("deleted")
	}
	if _, err := uc.GetAccess(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "u-admin"}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("GetAccess(not found user) err = %v, want ErrAccessDenied", err)
	}
}

type stubSeedHookRepo struct {
	inner    *stubAccessSeedRepo
	onEnsure func(string)
}

func (s *stubSeedHookRepo) HasSuperAdmin(ctx context.Context) (bool, error) {
	return s.inner.HasSuperAdmin(ctx)
}

func (s *stubSeedHookRepo) EnsureAdminTuple(ctx context.Context, userID string) error {
	if err := s.inner.EnsureAdminTuple(ctx, userID); err != nil {
		return err
	}
	if s.onEnsure != nil {
		s.onEnsure(userID)
	}
	return nil
}
