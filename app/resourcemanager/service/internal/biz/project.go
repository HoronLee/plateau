package biz

import (
	"context"
	"errors"
	"fmt"
	"strings"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
)

// ProjectRepo defines persistence operations for projects.
type ProjectRepo interface {
	Create(ctx context.Context, orgID string, project *resourcemanagerv1.Project) (*resourcemanagerv1.Project, error)
	HardDelete(ctx context.Context, projectID string) error
	Get(ctx context.Context, projectID string, includeDeleted bool) (*resourcemanagerv1.Project, error)
	ListByOrganization(ctx context.Context, orgID string, query corecrud.ListQuery, allowedIDs, deletedAllowedIDs []string, showDeleted bool) (corecrud.ListResult[*resourcemanagerv1.Project], error)
	Update(ctx context.Context, projectID string, prepared corecrud.PreparedUpdate[*resourcemanagerv1.Project], newEtag string) (*resourcemanagerv1.Project, error)
	SoftDelete(ctx context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error)
	Undelete(ctx context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error)
}

// ProjectUsecase orchestrates project lifecycle and organization freeze inheritance checks.
type ProjectUsecase struct {
	projects   ProjectRepo
	orgs       OrganizationRepo
	authz      AuthzRepo
	authorizer *openfga.Authorizer
}

// NewProjectUsecase constructs ProjectUsecase.
func NewProjectUsecase(
	projects ProjectRepo,
	orgs OrganizationRepo,
	authz AuthzRepo,
	authorizer *openfga.Authorizer,
) (*ProjectUsecase, error) {
	if projects == nil || orgs == nil || authz == nil || authorizer == nil {
		return nil, fmt.Errorf("resourcemanager project usecase: required dependencies are nil")
	}
	return &ProjectUsecase{
		projects:   projects,
		orgs:       orgs,
		authz:      authz,
		authorizer: authorizer,
	}, nil
}

// CreateProject creates a project under an active, unfrozen parent organization.
func (uc *ProjectUsecase) CreateProject(
	ctx context.Context,
	actor security.Actor,
	orgName resourcemanagerv1.OrganizationName,
	projName resourcemanagerv1.ProjectName,
	prepared corecrud.PreparedCreate[*resourcemanagerv1.Project],
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanCreateProject, OrganizationResourceType, orgName.Organization,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := loadActiveUnfrozenOrg(ctx, uc.orgs, orgName.Organization); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	displayName := strings.TrimSpace(res.GetDisplayName())
	if displayName == "" {
		return nil, fmt.Errorf("%w: display_name is required", ErrInvalidArgument)
	}
	slug, err := NormalizeSlug(res.GetSlug(), displayName, "proj")
	if err != nil {
		return nil, err
	}
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}
	res.Name = projName.MustFormat()
	res.ProjectId = projName.Project
	res.Parent = orgName.MustFormat()
	res.Slug = &slug
	res.DisplayName = &displayName
	res.State = resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE
	res.Etag = etag

	created, err := uc.projects.Create(ctx, orgName.Organization, res)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.BindProject(ctx, orgName.Organization, created.GetProjectId()); syncErr != nil {
		_ = uc.projects.HardDelete(ctx, created.GetProjectId())
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return created, nil
}

// GetProject returns a project visible to the caller.
func (uc *ProjectUsecase) GetProject(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectName,
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, ProjectResourceType, name.Project,
		RelationServiceReadResourceManager,
	); err != nil {
		return nil, err
	}
	proj, err := uc.projects.Get(ctx, name.Project, true)
	if err != nil {
		return nil, err
	}
	if proj.GetDeleteTime() != nil && actor.Type == security.ActorTypeHuman {
		parentName, parseErr := resourcemanagerv1.ParseOrganizationName(proj.GetParent())
		if parseErr != nil {
			return nil, parseErr
		}
		checks, err := uc.authorizer.BatchCheck(ctx, []openfga.Request{
			{Actor: actor, Action: RelationCanDelete, ResourceType: ProjectResourceType, ResourceID: name.Project},
			{Actor: actor, Action: RelationCanFreeze, ResourceType: OrganizationResourceType, ResourceID: parentName.Organization},
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
		}
		if !checks[0] && !checks[1] {
			return nil, ErrNotFound
		}
	}
	return proj, nil
}

// ListProjects lists visible projects under a parent organization.
func (uc *ProjectUsecase) ListProjects(
	ctx context.Context,
	actor security.Actor,
	orgName resourcemanagerv1.OrganizationName,
	query corecrud.ListQuery,
	showDeleted bool,
) (corecrud.ListResult[*resourcemanagerv1.Project], error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, OrganizationResourceType, orgName.Organization,
		RelationServiceReadResourceManager,
	); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	if _, err := uc.orgs.Get(ctx, orgName.Organization, showDeleted); err != nil {
		if errors.Is(err, ErrNotFound) {
			return corecrud.ListResult[*resourcemanagerv1.Project]{}, ErrOrganizationNotFound
		}
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	if actor.Type == security.ActorTypeService {
		return uc.projects.ListByOrganization(ctx, orgName.Organization, query, nil, nil, showDeleted)
	}
	allowedIDs, err := listAllowedIDs(ctx, uc.authorizer, actor, RelationCanInspect, ProjectResourceType)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	if !showDeleted {
		if len(allowedIDs) == 0 {
			return emptyListResult[*resourcemanagerv1.Project](query)
		}
		return uc.projects.ListByOrganization(ctx, orgName.Organization, query, allowedIDs, nil, false)
	}
	deletedIDs, err := listAllowedIDs(ctx, uc.authorizer, actor, RelationCanDelete, ProjectResourceType)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	canInspectDeletedByOps, err := checkRelation(ctx, uc.authorizer, actor, RelationCanFreeze, OrganizationResourceType, orgName.Organization)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	if canInspectDeletedByOps {
		deletedIDs = mergeUniqueStrings(deletedIDs, allowedIDs)
	}
	if len(allowedIDs) == 0 && len(deletedIDs) == 0 {
		return emptyListResult[*resourcemanagerv1.Project](query)
	}
	return uc.projects.ListByOrganization(ctx, orgName.Organization, query, allowedIDs, deletedIDs, true)
}

// UpdateProject updates mutable metadata on an active project whose parent organization is unfrozen.
func (uc *ProjectUsecase) UpdateProject(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectName,
	prepared corecrud.PreparedUpdate[*resourcemanagerv1.Project],
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanAdmin, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireActiveParentOrg(ctx, name.Project, false); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	if prepared.Has(resourcemanagerv1.ProjectUpdateFields.DisplayName) {
		trimmed := strings.TrimSpace(res.GetDisplayName())
		if trimmed == "" {
			return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidArgument)
		}
		res.DisplayName = &trimmed
	}
	if prepared.Has(resourcemanagerv1.ProjectUpdateFields.Slug) {
		slug, err := validateSlug(res.GetSlug())
		if err != nil {
			return nil, err
		}
		res.Slug = &slug
	}
	newEtag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.projects.Update(ctx, name.Project, prepared, newEtag)
}

// DeleteProject soft-deletes a project when its parent organization is not frozen.
func (uc *ProjectUsecase) DeleteProject(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectName,
	etag string,
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanDelete, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireActiveParentOrg(ctx, name.Project, false); err != nil {
		return nil, err
	}
	newEtag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.projects.SoftDelete(ctx, name.Project, strings.TrimSpace(etag), newEtag)
}

// UndeleteProject restores a soft-deleted project when its parent organization is active and unfrozen.
func (uc *ProjectUsecase) UndeleteProject(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectName,
	etag string,
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanDelete, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireActiveParentOrg(ctx, name.Project, true); err != nil {
		return nil, err
	}
	newEtag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.projects.Undelete(ctx, name.Project, strings.TrimSpace(etag), newEtag)
}

func (uc *ProjectUsecase) requireActiveParentOrg(ctx context.Context, projectID string, includeDeleted bool) (*resourcemanagerv1.Project, error) {
	current, err := uc.projects.Get(ctx, projectID, includeDeleted)
	if err != nil {
		return nil, err
	}
	parentName, err := resourcemanagerv1.ParseOrganizationName(current.GetParent())
	if err != nil {
		return nil, err
	}
	if _, err := loadActiveUnfrozenOrg(ctx, uc.orgs, parentName.Organization); err != nil {
		return nil, err
	}
	return current, nil
}
