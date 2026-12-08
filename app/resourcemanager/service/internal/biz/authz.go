package biz

import (
	"context"
	"fmt"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	securityerrorspb "github.com/HoronLee/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
)

// AuthzRepo synchronizes ResourceManager hierarchy and role tuples into OpenFGA.
type AuthzRepo interface {
	BindOrganization(ctx context.Context, orgID, ownerUserID string) error
	UnbindOrganization(ctx context.Context, orgID, ownerUserID string) error
	BindProject(ctx context.Context, orgID, projectID string) error
	UnbindProject(ctx context.Context, orgID, projectID string) error
	SetOrganizationRole(ctx context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) error
	RemoveOrganizationRoles(ctx context.Context, orgID, userID string, projectIDs []string) error
	SetProjectRoles(ctx context.Context, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string, roles []resourcemanagerv1.ProjectRole) error
	RemoveProjectRoles(ctx context.Context, actorType resourcemanagerv1.MemberActorType, actorID string, projectIDs ...string) error
	SetOrganizationFrozen(ctx context.Context, orgID string, frozen bool) error
	SetProjectDeleted(ctx context.Context, projectID string, deleted bool) error
}

func requireHumanActor(actor security.Actor) error {
	if actor.Type != security.ActorTypeHuman || actor.ID == "" {
		return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("human actor is required")
	}
	return nil
}

func requireTenantActor(actor security.Actor) error {
	switch actor.Type {
	case security.ActorTypeHuman, security.ActorTypeServiceAccount:
		if actor.ID == "" {
			return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authenticated actor is required")
		}
		return nil
	case security.ActorTypeService:
		return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("tenant actor is required")
	default:
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authenticated actor is required")
	}
}

func checkRelation(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	relation, resourceType, resourceID string,
) (bool, error) {
	allowed, err := authorizer.Check(ctx, actor, relation, resourceType, resourceID)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return allowed, nil
}

// authorizeActor enforces OpenFGA permissions for tenant (human / service_account, resource-scoped) and internal service (platform-scoped) actors.
func authorizeActor(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	tenantRelation, resourceType, resourceID, serviceRelation string,
) error {
	switch actor.Type {
	case security.ActorTypeHuman, security.ActorTypeServiceAccount:
		if actor.ID == "" {
			return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authenticated actor is required")
		}
		if tenantRelation == "" {
			return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("operation is not permitted for %s actor", actor.Type)
		}
		allowed, err := checkRelation(ctx, authorizer, actor, tenantRelation, resourceType, resourceID)
		if err != nil {
			return err
		}
		if !allowed {
			return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied on %s %s", resourceType, resourceID)
		}
		return nil
	case security.ActorTypeService:
		if serviceRelation == "" {
			return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("operation is not permitted for service actor")
		}
		allowed, err := checkRelation(ctx, authorizer, actor, serviceRelation, PlatformResourceType, DefaultPlatformID)
		if err != nil {
			return err
		}
		if !allowed {
			return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("service lacks %s on platform %s", serviceRelation, DefaultPlatformID)
		}
		return nil
	default:
		return securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("authenticated actor is required")
	}
}

func listAllowedIDs(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	relation, resourceType string,
) ([]string, error) {
	ids, err := authorizer.ListAllowed(ctx, actor, relation, resourceType)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return ids, nil
}
