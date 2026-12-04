package biz

import (
	"context"
	"fmt"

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

// AuthUsecase evaluates real-time OpenFGA permissions for Admin BFF sessions.
type AuthUsecase struct {
	authorizer *openfga.Authorizer
}

// NewAuthUsecase constructs an AuthUsecase backed by the shared OpenFGA Authorizer.
func NewAuthUsecase(authorizer *openfga.Authorizer) (*AuthUsecase, error) {
	if authorizer == nil {
		return nil, fmt.Errorf("admin auth usecase: authorizer is nil")
	}
	return &AuthUsecase{authorizer: authorizer}, nil
}

// CheckAccess verifies whether a human user holds access_admin on platform:default.
func (uc *AuthUsecase) CheckAccess(ctx context.Context, userID string) (bool, error) {
	return uc.authorizer.Check(
		ctx,
		security.Actor{Type: security.ActorTypeHuman, ID: userID},
		PermAccessAdmin,
		PlatformResourceType,
		PlatformResourceID,
	)
}

// Permissions queries OpenFGA BatchCheck for all Admin permission codes in deterministic order.
func (uc *AuthUsecase) Permissions(ctx context.Context, actor security.Actor) ([]string, error) {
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
