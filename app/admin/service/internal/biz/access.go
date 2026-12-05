package biz

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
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
	PermViewTenants   = "view_tenants"
	PermManageTenants = "manage_tenants"
)

var adminPermissionOrder = []string{
	PermAccessAdmin,
	PermManageUsers,
	PermExpungeUsers,
	PermManageClients,
	PermManageIdps,
	PermReadAudit,
	PermViewTenants,
	PermManageTenants,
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

	if !uc.seed.Seeded() {
		if seedErr := uc.seed.Ensure(ctx); seedErr != nil {
			uc.log.WarnContext(ctx, "bootstrap admin seed sync failed during access check", "err", seedErr)
		}
	}

	perms, err := uc.Permissions(ctx, actor)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(perms, PermAccessAdmin) {
		return nil, ErrAccessDenied
	}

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
	if user.GetStatus() != identityv1.UserStatus_USER_STATUS_ACTIVE {
		return nil, ErrAccessDenied
	}

	return &adminv1.GetAccessResponse{
		User:        user,
		Permissions: perms,
	}, nil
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
