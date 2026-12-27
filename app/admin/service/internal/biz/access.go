package biz

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
)

const (
	PlatformResourceType = "platform"
	PlatformResourceID   = "default"

	RelationSuperAdmin = "super_admin"
	RelationOperator   = "operator"

	PermAccessAdmin   = "access_admin"
	PermManageUsers   = "manage_users"
	PermExpungeUsers  = "expunge_users"
	PermManageClients = "manage_clients"
	PermManageIdps    = "manage_idps"
	PermReadAudit     = "read_audit"
)

var adminPermissionOrder = []string{
	PermAccessAdmin,
	PermManageUsers,
	PermExpungeUsers,
	PermManageClients,
	PermManageIdps,
	PermReadAudit,
}

// AccessUsecase evaluates real-time OpenFGA permissions and resolves current administrator profile from Identity.
type AccessUsecase struct {
	authorizer *openfga.Authorizer
	users      IdentityUserRepo
	seed       *SeedInitializer
	log        *slog.Logger
}

// NewAccessUsecase constructs an AccessUsecase backed by OpenFGA, IdentityUserRepo, and SeedInitializer.
func NewAccessUsecase(
	authorizer *openfga.Authorizer,
	users IdentityUserRepo,
	seed *SeedInitializer,
	l *slog.Logger,
) (*AccessUsecase, error) {
	if authorizer == nil || users == nil || seed == nil {
		return nil, fmt.Errorf("admin access usecase: dependency is nil")
	}
	if l == nil {
		l = slog.Default()
	}
	return &AccessUsecase{
		authorizer: authorizer,
		users:      users,
		seed:       seed,
		log:        l.With("scope", "admin/biz/access"),
	}, nil
}

// GetAccess resolves the authenticated human user's profile and real-time Admin permission codes.
func (uc *AccessUsecase) GetAccess(ctx context.Context, actor security.Actor) (*adminv1.GetAccessResponse, error) {
	if actor.Type != security.ActorTypeHuman || !actor.Valid() {
		return nil, ErrUnauthenticated
	}

	if err := uc.ensureSeed(ctx); err != nil {
		return nil, err
	}

	perms, err := uc.Permissions(ctx, actor)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(perms, PermAccessAdmin) {
		return nil, ErrAccessDenied
	}

	user, err := uc.activeUser(ctx, actor)
	if err != nil {
		return nil, err
	}
	return &adminv1.GetAccessResponse{User: user, Permissions: perms}, nil
}

// CheckAccess validates a new or existing application session without fetching unrelated permissions.
func (uc *AccessUsecase) CheckAccess(ctx context.Context, actor security.Actor) error {
	if actor.Type != security.ActorTypeHuman || !actor.Valid() {
		return ErrUnauthenticated
	}
	if err := uc.ensureSeed(ctx); err != nil {
		return err
	}
	allowed, err := uc.authorizer.Check(ctx, actor, PermAccessAdmin, PlatformResourceType, PlatformResourceID)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrAccessDenied
	}
	_, err = uc.activeUser(ctx, actor)
	return err
}

func (uc *AccessUsecase) ensureSeed(ctx context.Context) error {
	if err := uc.seed.Ensure(ctx); err != nil {
		uc.log.WarnContext(ctx, "bootstrap admin seed sync failed during access check", "err", err)
		return err
	}
	return nil
}

func (uc *AccessUsecase) activeUser(ctx context.Context, actor security.Actor) (*identityv1.User, error) {
	name, err := identityv1.NewUserName(actor.ID).Format()
	if err != nil {
		return nil, ErrUnauthenticated
	}
	user, err := uc.users.GetUser(ctx, &identityv1.GetUserRequest{Name: name})
	if err != nil {
		if identityv1.IsUserErrorReasonNotFound(err) {
			return nil, ErrAccessDenied
		}
		return nil, err
	}
	if user.GetUserId() != actor.ID || user.GetStatus() != identityv1.UserStatus_USER_STATUS_ACTIVE ||
		user.GetDeleteTime() != nil || !user.GetEmailVerified() || len(user.GetRequiredActions()) != 0 {
		return nil, ErrAccessDenied
	}
	return user, nil
}

// Permissions queries OpenFGA BatchCheck for all Admin permission codes in deterministic order.
func (uc *AccessUsecase) Permissions(ctx context.Context, actor security.Actor) ([]string, error) {
	reqs := make([]openfga.Request, len(adminPermissionOrder))
	for i, action := range adminPermissionOrder {
		reqs[i] = openfga.Request{
			Actor:        actor,
			Action:       action,
			ResourceType: PlatformResourceType,
			ResourceID:   PlatformResourceID,
		}
	}
	allowed, err := uc.authorizer.BatchCheck(ctx, reqs)
	if err != nil {
		return nil, err
	}
	perms := make([]string, 0, len(adminPermissionOrder))
	for i, ok := range allowed {
		if ok {
			perms = append(perms, adminPermissionOrder[i])
		}
	}
	return perms, nil
}
