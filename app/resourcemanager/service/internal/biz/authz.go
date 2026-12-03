package biz

import (
	"context"
	"fmt"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
)

// AuthzRepo synchronizes ResourceManager hierarchy and role tuples into OpenFGA.
type AuthzRepo interface {
	BindOrganization(ctx context.Context, orgID, ownerUserID string) error
	UnbindOrganization(ctx context.Context, orgID, ownerUserID string) error
	BindProject(ctx context.Context, orgID, projectID string) error
	UnbindProject(ctx context.Context, orgID, projectID string) error
	SetOrganizationRole(ctx context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) error
	RemoveOrganizationRoles(ctx context.Context, orgID, userID string, projectIDs []string) error
	SetProjectRole(ctx context.Context, projectID, userID string, role resourcemanagerv1.ProjectRole) error
	RemoveProjectRoles(ctx context.Context, projectID, userID string) error
}

func requireHumanActor(actor security.Actor) error {
	if actor.Type != security.ActorTypeHuman || actor.ID == "" {
		return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("human actor is required")
	}
	return nil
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

// authorizeActor enforces OpenFGA permissions for both human (resource-scoped) and service (platform-scoped) actors.
func authorizeActor(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	humanRelation, resourceType, resourceID, serviceRelation string,
) error {
	switch actor.Type {
	case security.ActorTypeHuman:
		if humanRelation == "" {
			return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("operation is not permitted for human actor")
		}
		allowed, err := checkRelation(ctx, authorizer, actor, humanRelation, resourceType, resourceID)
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
