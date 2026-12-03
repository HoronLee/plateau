package data

import (
	"context"
	"fmt"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	fgaclient "github.com/openfga/go-sdk/client"
)

var (
	allOrgRoles     = []string{biz.OrgRoleOwner, biz.OrgRoleAdmin, biz.OrgRoleMember}
	allProjectRoles = []string{biz.ProjectRoleAdmin, biz.ProjectRoleEditor, biz.ProjectRoleViewer}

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
	return r.replaceRole(ctx, "user:"+userID, biz.OrganizationResourceType+":"+orgID, want, allOrgRoles)
}

func (r *openFGAAuthzRepo) RemoveOrganizationRoles(ctx context.Context, orgID, userID string, projectIDs []string) error {
	subject := "user:" + userID
	deletes := make([]fgaclient.ClientTupleKeyWithoutCondition, 0, len(allOrgRoles)+len(projectIDs)*len(allProjectRoles))
	deletes = appendRoleDeletes(deletes, subject, biz.OrganizationResourceType+":"+orgID, "", allOrgRoles)
	for _, projectID := range projectIDs {
		deletes = appendRoleDeletes(deletes, subject, biz.ProjectResourceType+":"+projectID, "", allProjectRoles)
	}
	return r.write(ctx, fgaclient.ClientWriteRequest{Deletes: deletes})
}

func (r *openFGAAuthzRepo) SetProjectRole(ctx context.Context, projectID, userID string, role resourcemanagerv1.ProjectRole) error {
	want, err := biz.ProjectRoleToStorage(role)
	if err != nil {
		return err
	}
	return r.replaceRole(ctx, "user:"+userID, biz.ProjectResourceType+":"+projectID, want, allProjectRoles)
}

func (r *openFGAAuthzRepo) RemoveProjectRoles(ctx context.Context, projectID, userID string) error {
	deletes := appendRoleDeletes(nil, "user:"+userID, biz.ProjectResourceType+":"+projectID, "", allProjectRoles)
	return r.write(ctx, fgaclient.ClientWriteRequest{Deletes: deletes})
}

func (r *openFGAAuthzRepo) replaceRole(ctx context.Context, subject, object, want string, candidates []string) error {
	return r.write(ctx, fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{User: subject, Relation: want, Object: object},
		},
		Deletes: appendRoleDeletes(nil, subject, object, want, candidates),
	})
}

func appendRoleDeletes(
	dst []fgaclient.ClientTupleKeyWithoutCondition,
	subject, object, exclude string,
	candidates []string,
) []fgaclient.ClientTupleKeyWithoutCondition {
	for _, rel := range candidates {
		if rel != exclude {
			dst = append(dst, fgaclient.ClientTupleKeyWithoutCondition{
				User:     subject,
				Relation: rel,
				Object:   object,
			})
		}
	}
	return dst
}
