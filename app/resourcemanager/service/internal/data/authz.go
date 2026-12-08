package data

import (
	"context"
	"fmt"
	"slices"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	fgaclient "github.com/openfga/go-sdk/client"
)

var (
	allOrgRoles            = []string{biz.OrgRoleOwner, biz.OrgRoleAdmin, biz.OrgRoleMember}
	allProjectRoles        = []string{biz.ProjectRoleAdmin, biz.ProjectRoleEditor, biz.ProjectRoleViewer}
	wildcardTenantSubjects = []string{"user:*", "service_account:*"}

	idempotentWriteOpts = fgaclient.ClientWriteOptions{
		Conflict: fgaclient.ClientWriteConflictOptions{
			OnDuplicateWrites: fgaclient.CLIENT_WRITE_REQUEST_ON_DUPLICATE_WRITES_IGNORE,
			OnMissingDeletes:  fgaclient.CLIENT_WRITE_REQUEST_ON_MISSING_DELETES_IGNORE,
		},
	}
)

type openFGAAuthzRepo struct {
	fga *fgaclient.OpenFgaClient
}

// NewAuthzRepo constructs biz.AuthzRepo backed by OpenFGA's native idempotent Write conflict options.
func NewAuthzRepo(data *Data) (biz.AuthzRepo, error) {
	if data == nil || data.fga == nil {
		return nil, fmt.Errorf("resourcemanager authz repo: OpenFGA client is nil")
	}
	return &openFGAAuthzRepo{fga: data.fga}, nil
}

func (r *openFGAAuthzRepo) write(ctx context.Context, req fgaclient.ClientWriteRequest) error {
	if len(req.Writes) == 0 && len(req.Deletes) == 0 {
		return nil
	}
	opts := idempotentWriteOpts
	if len(req.Writes)+len(req.Deletes) > 50 {
		opts.Transaction = &fgaclient.TransactionOptions{
			Disable:             true,
			MaxPerChunk:         50,
			MaxParallelRequests: 1,
		}
	}
	if _, err := r.fga.Write(ctx).Body(req).Options(opts).Execute(); err != nil {
		return fmt.Errorf("openfga write: %w", err)
	}
	return nil
}

func (r *openFGAAuthzRepo) BindOrganization(ctx context.Context, orgID, ownerUserID string) error {
	orgObj := biz.OrganizationResourceType + ":" + orgID
	return r.write(ctx, fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{User: biz.PlatformResourceType + ":" + biz.DefaultPlatformID, Relation: biz.RelationPlatform, Object: orgObj},
			{User: "user:" + ownerUserID, Relation: biz.RelationOwner, Object: orgObj},
		},
	})
}

func (r *openFGAAuthzRepo) UnbindOrganization(ctx context.Context, orgID, ownerUserID string) error {
	orgObj := biz.OrganizationResourceType + ":" + orgID
	return r.write(ctx, fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{
			{User: biz.PlatformResourceType + ":" + biz.DefaultPlatformID, Relation: biz.RelationPlatform, Object: orgObj},
			{User: "user:" + ownerUserID, Relation: biz.RelationOwner, Object: orgObj},
		},
	})
}

func (r *openFGAAuthzRepo) BindProject(ctx context.Context, orgID, projectID string) error {
	return r.write(ctx, fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{
				User:     biz.OrganizationResourceType + ":" + orgID,
				Relation: biz.RelationOrganization,
				Object:   biz.ProjectResourceType + ":" + projectID,
			},
		},
	})
}

func (r *openFGAAuthzRepo) UnbindProject(ctx context.Context, orgID, projectID string) error {
	return r.write(ctx, fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{
			{
				User:     biz.OrganizationResourceType + ":" + orgID,
				Relation: biz.RelationOrganization,
				Object:   biz.ProjectResourceType + ":" + projectID,
			},
		},
	})
}

func (r *openFGAAuthzRepo) SetOrganizationRole(ctx context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) error {
	want, err := biz.OrgRoleToStorage(role)
	if err != nil {
		return err
	}
	return r.replaceRoles(ctx, "user:"+userID, biz.OrganizationResourceType+":"+orgID, []string{want}, allOrgRoles)
}

func (r *openFGAAuthzRepo) RemoveOrganizationRoles(ctx context.Context, orgID, userID string, projectIDs []string) error {
	subject := "user:" + userID
	deletes := make([]fgaclient.ClientTupleKeyWithoutCondition, 0, len(allOrgRoles)+len(projectIDs)*len(allProjectRoles))
	deletes = appendRoleDeletes(deletes, subject, biz.OrganizationResourceType+":"+orgID, nil, allOrgRoles)
	for _, projectID := range projectIDs {
		deletes = appendRoleDeletes(deletes, subject, biz.ProjectResourceType+":"+projectID, nil, allProjectRoles)
	}
	return r.write(ctx, fgaclient.ClientWriteRequest{Deletes: deletes})
}

func (r *openFGAAuthzRepo) SetProjectRoles(
	ctx context.Context,
	projectID string,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
	roles []resourcemanagerv1.ProjectRole,
) error {
	subject, err := biz.MemberOpenFGASubject(actorType, actorID)
	if err != nil {
		return err
	}
	want, err := biz.ProjectRolesToStorage(roles)
	if err != nil {
		return err
	}
	return r.replaceRoles(ctx, subject, biz.ProjectResourceType+":"+projectID, want, allProjectRoles)
}

func (r *openFGAAuthzRepo) RemoveProjectRoles(
	ctx context.Context,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
	projectIDs ...string,
) error {
	if len(projectIDs) == 0 {
		return nil
	}
	subject, err := biz.MemberOpenFGASubject(actorType, actorID)
	if err != nil {
		return err
	}
	deletes := make([]fgaclient.ClientTupleKeyWithoutCondition, 0, len(projectIDs)*len(allProjectRoles))
	for _, projectID := range projectIDs {
		deletes = appendRoleDeletes(deletes, subject, biz.ProjectResourceType+":"+projectID, nil, allProjectRoles)
	}
	return r.write(ctx, fgaclient.ClientWriteRequest{Deletes: deletes})
}

func (r *openFGAAuthzRepo) SetOrganizationFrozen(ctx context.Context, orgID string, frozen bool) error {
	return r.setWildcardState(ctx, biz.OrganizationResourceType+":"+orgID, biz.RelationFrozen, frozen)
}

func (r *openFGAAuthzRepo) SetProjectDeleted(ctx context.Context, projectID string, deleted bool) error {
	return r.setWildcardState(ctx, biz.ProjectResourceType+":"+projectID, biz.RelationDeleted, deleted)
}

func (r *openFGAAuthzRepo) setWildcardState(ctx context.Context, object, relation string, active bool) error {
	if active {
		writes := make([]fgaclient.ClientTupleKey, len(wildcardTenantSubjects))
		for i, subject := range wildcardTenantSubjects {
			writes[i] = fgaclient.ClientTupleKey{User: subject, Relation: relation, Object: object}
		}
		return r.write(ctx, fgaclient.ClientWriteRequest{Writes: writes})
	}
	deletes := make([]fgaclient.ClientTupleKeyWithoutCondition, len(wildcardTenantSubjects))
	for i, subject := range wildcardTenantSubjects {
		deletes[i] = fgaclient.ClientTupleKeyWithoutCondition{User: subject, Relation: relation, Object: object}
	}
	return r.write(ctx, fgaclient.ClientWriteRequest{Deletes: deletes})
}

func (r *openFGAAuthzRepo) replaceRoles(ctx context.Context, subject, object string, want, candidates []string) error {
	writes := make([]fgaclient.ClientTupleKey, len(want))
	for i, rel := range want {
		writes[i] = fgaclient.ClientTupleKey{User: subject, Relation: rel, Object: object}
	}
	return r.write(ctx, fgaclient.ClientWriteRequest{
		Writes:  writes,
		Deletes: appendRoleDeletes(nil, subject, object, want, candidates),
	})
}

func appendRoleDeletes(
	dst []fgaclient.ClientTupleKeyWithoutCondition,
	subject, object string,
	excludes, candidates []string,
) []fgaclient.ClientTupleKeyWithoutCondition {
	for _, rel := range candidates {
		if !slices.Contains(excludes, rel) {
			dst = append(dst, fgaclient.ClientTupleKeyWithoutCondition{
				User:     subject,
				Relation: rel,
				Object:   object,
			})
		}
	}
	return dst
}
