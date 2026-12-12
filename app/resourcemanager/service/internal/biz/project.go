package biz

import (
	"context"
	"errors"
	"fmt"
	"strings"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// ProjectRepo defines persistence operations for projects.
type ProjectRepo interface {
	Create(ctx context.Context, orgID string, project *resourcemanagerv1.Project) (*resourcemanagerv1.Project, error)
	HardDelete(ctx context.Context, projectID string) error
	HasAnyInOrganization(ctx context.Context, orgID string, projectIDs []string, includeDeleted bool) (bool, error)
	Get(ctx context.Context, projectID string, includeDeleted bool) (*resourcemanagerv1.Project, error)
	ListByOrganization(ctx context.Context, orgID string, query corecrud.ListQuery, allowedIDs, deletedAllowedIDs []string, showDeleted bool) (corecrud.ListResult[*resourcemanagerv1.Project], error)
	Update(ctx context.Context, projectID string, prepared corecrud.PreparedUpdate[*resourcemanagerv1.Project], newEtag string) (*resourcemanagerv1.Project, error)
	SoftDelete(ctx context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error)
	Undelete(ctx context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error)
}

// ProjectUsecase orchestrates project lifecycle, service account suspension cascades, and organization freeze inheritance checks.
type ProjectUsecase struct {
	projects        ProjectRepo
	orgs            OrganizationRepo
	serviceAccounts ServiceAccountRepo
	identityClients identityv1.OAuthClientServiceClient
	authz           AuthzRepo
	authorizer      *openfga.Authorizer
}

// NewProjectUsecase constructs ProjectUsecase.
func NewProjectUsecase(
	projects ProjectRepo,
	orgs OrganizationRepo,
	serviceAccounts ServiceAccountRepo,
	identityClients identityv1.OAuthClientServiceClient,
	authz AuthzRepo,
	authorizer *openfga.Authorizer,
) (*ProjectUsecase, error) {
	if projects == nil || orgs == nil || serviceAccounts == nil || identityClients == nil || authz == nil || authorizer == nil {
		return nil, fmt.Errorf("resourcemanager project usecase: required dependencies are nil")
	}
	return &ProjectUsecase{
		projects:        projects,
		orgs:            orgs,
		serviceAccounts: serviceAccounts,
		identityClients: identityClients,
		authz:           authz,
		authorizer:      authorizer,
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
		RelationAdmin, OrganizationResourceType, orgName.Organization,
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
	etag, err := corecrud.NewETag()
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
		_ = uc.projects.HardDelete(context.WithoutCancel(ctx), created.GetProjectId())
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
	if proj.GetDeleteTime() != nil && actor.Type != security.ActorTypeService {
		parentName, parseErr := resourcemanagerv1.ParseOrganizationName(proj.GetParent())
		if parseErr != nil {
			return nil, parseErr
		}
		canSeeDeleted, checkErr := canSeeDeletedProject(ctx, uc.authorizer, actor, name.Project, parentName.Organization)
		if checkErr != nil {
			return nil, checkErr
		}
		if !canSeeDeleted {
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
	if actor.Type == security.ActorTypeService {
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
		return uc.projects.ListByOrganization(ctx, orgName.Organization, query, nil, nil, showDeleted)
	}

	if err := requireTenantActor(actor); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}

	if actor.Type == security.ActorTypeHuman {
		if err := authorizeActor(
			ctx, uc.authorizer, actor,
			RelationCanInspect, OrganizationResourceType, orgName.Organization,
			"",
		); err != nil {
			return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
		}
	}

	allowedIDs, err := listAllowedIDs(ctx, uc.authorizer, actor, RelationCanInspect, ProjectResourceType)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	var deletedIDs []string
	if showDeleted {
		deletedIDs, err = listAllowedIDs(ctx, uc.authorizer, actor, RelationAdmin, ProjectResourceType)
		if err != nil {
			return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
		}
		if actor.Type == security.ActorTypeHuman {
			canInspectDeletedByOps, checkErr := checkRelation(ctx, uc.authorizer, actor, RelationCanFreeze, OrganizationResourceType, orgName.Organization)
			if checkErr != nil {
				return corecrud.ListResult[*resourcemanagerv1.Project]{}, checkErr
			}
			if canInspectDeletedByOps {
				deletedIDs = mergeUniqueStrings(deletedIDs, allowedIDs)
			}
		}
	}

	if actor.Type == security.ActorTypeServiceAccount {
		hasAny, hasErr := uc.projects.HasAnyInOrganization(ctx, orgName.Organization, allowedIDs, true)
		if hasErr != nil {
			return corecrud.ListResult[*resourcemanagerv1.Project]{}, hasErr
		}
		if !hasAny {
			return corecrud.ListResult[*resourcemanagerv1.Project]{}, securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied")
		}
	}

	if _, err := uc.orgs.Get(ctx, orgName.Organization, showDeleted); err != nil {
		if errors.Is(err, ErrNotFound) {
			return corecrud.ListResult[*resourcemanagerv1.Project]{}, ErrOrganizationNotFound
		}
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}

	if !showDeleted {
		if len(allowedIDs) == 0 {
			return emptyListResult[*resourcemanagerv1.Project](query)
		}
		return uc.projects.ListByOrganization(ctx, orgName.Organization, query, allowedIDs, nil, false)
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
		RelationAdmin, ProjectResourceType, name.Project,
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
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.projects.Update(ctx, name.Project, prepared, newEtag)
}

// DeleteProject soft-deletes a project when its parent organization is not frozen,
// synchronizing OpenFGA deleted wildcard tuples and suspending OAuth2 token issuance for all desired-ACTIVE service accounts under the project.
func (uc *ProjectUsecase) DeleteProject(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectName,
	etag string,
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireActiveParentOrg(ctx, name.Project, false); err != nil {
		return nil, err
	}
	activeSAs, err := uc.serviceAccounts.ListActiveByProject(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	deleted, err := uc.projects.SoftDelete(ctx, name.Project, strings.TrimSpace(etag), newEtag)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetProjectDeleted(ctx, name.Project, true); syncErr != nil {
		if rollbackEtag, etagErr := corecrud.NewETag(); etagErr == nil {
			_, _ = uc.projects.Undelete(context.WithoutCancel(ctx), name.Project, deleted.GetEtag(), rollbackEtag)
		}
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	pausedClientNames := make([]string, 0, len(activeSAs))
	for _, sa := range activeSAs {
		clientName := identityv1.NewOAuthClientName(sa.GetOauth2ClientId()).MustFormat()
		if _, disableErr := uc.identityClients.DisableOAuthClient(ctx, &identityv1.DisableOAuthClientRequest{
			Name: clientName,
		}); disableErr != nil && !identityv1.IsClientErrorReasonNotFound(disableErr) {
			cleanupCtx := context.WithoutCancel(ctx)
			for _, paused := range pausedClientNames {
				_, _ = uc.identityClients.EnableOAuthClient(cleanupCtx, &identityv1.EnableOAuthClientRequest{Name: paused})
			}
			_ = uc.authz.SetProjectDeleted(cleanupCtx, name.Project, false)
			if rollbackEtag, etagErr := corecrud.NewETag(); etagErr == nil {
				_, _ = uc.projects.Undelete(cleanupCtx, name.Project, deleted.GetEtag(), rollbackEtag)
			}
			return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, disableErr)
		}
		pausedClientNames = append(pausedClientNames, clientName)
	}
	return deleted, nil
}

// UndeleteProject restores a soft-deleted project when its parent organization is active and unfrozen,
// clearing OpenFGA deleted wildcard tuples and re-enabling OAuth2 token issuance only for service accounts whose desired state is ACTIVE.
func (uc *ProjectUsecase) UndeleteProject(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectName,
	etag string,
) (*resourcemanagerv1.Project, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := uc.requireActiveParentOrg(ctx, name.Project, true); err != nil {
		return nil, err
	}
	activeSAs, err := uc.serviceAccounts.ListActiveByProject(ctx, name.Project)
	if err != nil {
		return nil, err
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	restored, err := uc.projects.Undelete(ctx, name.Project, strings.TrimSpace(etag), newEtag)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetProjectDeleted(ctx, name.Project, false); syncErr != nil {
		if rollbackEtag, etagErr := corecrud.NewETag(); etagErr == nil {
			_, _ = uc.projects.SoftDelete(context.WithoutCancel(ctx), name.Project, restored.GetEtag(), rollbackEtag)
		}
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	resumedClientNames := make([]string, 0, len(activeSAs))
	for _, sa := range activeSAs {
		clientName := identityv1.NewOAuthClientName(sa.GetOauth2ClientId()).MustFormat()
		if _, enableErr := uc.identityClients.EnableOAuthClient(ctx, &identityv1.EnableOAuthClientRequest{
			Name: clientName,
		}); enableErr != nil && !identityv1.IsClientErrorReasonInvalidState(enableErr) {
			cleanupCtx := context.WithoutCancel(ctx)
			for _, resumed := range resumedClientNames {
				_, _ = uc.identityClients.DisableOAuthClient(cleanupCtx, &identityv1.DisableOAuthClientRequest{Name: resumed})
			}
			_ = uc.authz.SetProjectDeleted(cleanupCtx, name.Project, true)
			if rollbackEtag, etagErr := corecrud.NewETag(); etagErr == nil {
				_, _ = uc.projects.SoftDelete(cleanupCtx, name.Project, restored.GetEtag(), rollbackEtag)
			}
			return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, enableErr)
		}
		resumedClientNames = append(resumedClientNames, clientName)
	}
	return restored, nil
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

func ensureVisibleProject(
	ctx context.Context,
	projects ProjectRepo,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	projectID string,
) error {
	proj, err := projects.Get(ctx, projectID, true)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrProjectNotFound
		}
		return err
	}
	if proj.GetDeleteTime() != nil && actor.Type != security.ActorTypeService {
		parentName, parseErr := resourcemanagerv1.ParseOrganizationName(proj.GetParent())
		if parseErr != nil {
			return parseErr
		}
		canSeeDeleted, checkErr := canSeeDeletedProject(ctx, authorizer, actor, projectID, parentName.Organization)
		if checkErr != nil {
			return checkErr
		}
		if !canSeeDeleted {
			return ErrProjectNotFound
		}
	}
	return nil
}

func canSeeDeletedProject(
	ctx context.Context,
	authorizer *openfga.Authorizer,
	actor security.Actor,
	projectID, orgID string,
) (bool, error) {
	checks, err := authorizer.BatchCheck(ctx, []openfga.Request{
		{Actor: actor, Action: RelationAdmin, ResourceType: ProjectResourceType, ResourceID: projectID},
		{Actor: actor, Action: RelationCanFreeze, ResourceType: OrganizationResourceType, ResourceID: orgID},
	})
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return checks[0] || checks[1], nil
}
