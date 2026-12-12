package biz

import (
	"context"
	"errors"
	"fmt"
	"strings"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/authz/openfga"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// OrganizationRepo defines persistence operations for organizations.
type OrganizationRepo interface {
	CreateWithOwner(ctx context.Context, org *resourcemanagerv1.Organization, ownerUserID string) (*resourcemanagerv1.Organization, error)
	HardDeleteWithMembers(ctx context.Context, orgID string) error
	Get(ctx context.Context, orgID string, includeDeleted bool) (*resourcemanagerv1.Organization, error)
	GetPersonalByOwner(ctx context.Context, ownerUserID string) (*resourcemanagerv1.Organization, error)
	List(ctx context.Context, query corecrud.ListQuery, allowedIDs, deletedAllowedIDs []string, showDeleted bool) (corecrud.ListResult[*resourcemanagerv1.Organization], error)
	Update(ctx context.Context, orgID string, prepared corecrud.PreparedUpdate[*resourcemanagerv1.Organization], newEtag string) (*resourcemanagerv1.Organization, error)
	SoftDelete(ctx context.Context, orgID, expectedEtag, newEtag string) (*resourcemanagerv1.Organization, error)
	Undelete(ctx context.Context, orgID, expectedEtag, newEtag string) (*resourcemanagerv1.Organization, error)
	SetFrozen(ctx context.Context, orgID string, frozen bool, reason, expectedEtag, newEtag string) (updated *resourcemanagerv1.Organization, prevFreezeReason string, err error)
}

// OrganizationUsecase orchestrates organization lifecycle, personal space initialization, and freeze rules.
type OrganizationUsecase struct {
	repo       OrganizationRepo
	authz      AuthzRepo
	authorizer *openfga.Authorizer
}

// NewOrganizationUsecase constructs OrganizationUsecase.
func NewOrganizationUsecase(
	repo OrganizationRepo,
	authz AuthzRepo,
	authorizer *openfga.Authorizer,
) (*OrganizationUsecase, error) {
	if repo == nil || authz == nil || authorizer == nil {
		return nil, fmt.Errorf("resourcemanager organization usecase: required dependencies are nil")
	}
	return &OrganizationUsecase{
		repo:       repo,
		authz:      authz,
		authorizer: authorizer,
	}, nil
}

// EnsurePersonalOrganization idempotently returns or creates the caller's personal organization.
func (uc *OrganizationUsecase) EnsurePersonalOrganization(
	ctx context.Context,
	actor security.Actor,
	displayName string,
) (*resourcemanagerv1.Organization, error) {
	if err := requireHumanActor(actor); err != nil {
		return nil, err
	}
	existing, err := uc.repo.GetPersonalByOwner(ctx, actor.ID)
	if err == nil {
		if syncErr := uc.authz.BindOrganization(ctx, existing.GetOrganizationId(), actor.ID); syncErr != nil {
			return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
		}
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	orgID, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	label := strings.TrimSpace(displayName)
	if label == "" {
		label = "Personal"
	}
	slug, err := NormalizeSlug("", "personal", "personal")
	if err != nil {
		return nil, err
	}
	org := &resourcemanagerv1.Organization{
		Name:           resourcemanagerv1.NewOrganizationName(orgID).MustFormat(),
		OrganizationId: orgID,
		Slug:           &slug,
		DisplayName:    &label,
		Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL,
		State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
		OwnerUserId:    actor.ID,
		Etag:           etag,
	}

	created, err := uc.repo.CreateWithOwner(ctx, org, actor.ID)
	createdNew := true
	if err != nil {
		if !errors.Is(err, ErrAlreadyExists) {
			return nil, err
		}
		// Concurrent request created the personal organization first; load and ensure OpenFGA binding.
		created, err = uc.repo.GetPersonalByOwner(ctx, actor.ID)
		if err != nil {
			return nil, err
		}
		createdNew = false
	}

	if syncErr := uc.authz.BindOrganization(ctx, created.GetOrganizationId(), actor.ID); syncErr != nil {
		if createdNew {
			_ = uc.repo.HardDeleteWithMembers(ctx, created.GetOrganizationId())
		}
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return created, nil
}

// CreateOrganization creates a collaborative team organization owned by the caller.
func (uc *OrganizationUsecase) CreateOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	prepared corecrud.PreparedCreate[*resourcemanagerv1.Organization],
) (*resourcemanagerv1.Organization, error) {
	if err := requireHumanActor(actor); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	displayName := strings.TrimSpace(res.GetDisplayName())
	if displayName == "" {
		return nil, fmt.Errorf("%w: display_name is required", ErrInvalidArgument)
	}
	slug, err := NormalizeSlug(res.GetSlug(), displayName, "org")
	if err != nil {
		return nil, err
	}
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	res.Name = name.MustFormat()
	res.OrganizationId = name.Organization
	res.Slug = &slug
	res.DisplayName = &displayName
	res.Kind = resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM
	res.State = resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE
	res.OwnerUserId = ""
	res.Etag = etag

	created, err := uc.repo.CreateWithOwner(ctx, res, actor.ID)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.BindOrganization(ctx, created.GetOrganizationId(), actor.ID); syncErr != nil {
		_ = uc.repo.HardDeleteWithMembers(ctx, created.GetOrganizationId())
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return created, nil
}

// GetOrganization returns an organization visible to the caller.
func (uc *OrganizationUsecase) GetOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
) (*resourcemanagerv1.Organization, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, OrganizationResourceType, name.Organization,
		RelationServiceReadResourceManager,
	); err != nil {
		return nil, err
	}
	org, err := uc.repo.Get(ctx, name.Organization, true)
	if err != nil {
		return nil, err
	}
	if org.GetDeleteTime() != nil && actor.Type != security.ActorTypeService {
		canSeeDeleted, err := uc.canSeeDeletedOrganization(ctx, actor, name.Organization)
		if err != nil {
			return nil, err
		}
		if !canSeeDeleted {
			return nil, ErrNotFound
		}
	}
	return org, nil
}

// ListOrganizations lists organizations visible to the caller.
func (uc *OrganizationUsecase) ListOrganizations(
	ctx context.Context,
	actor security.Actor,
	query corecrud.ListQuery,
	showDeleted bool,
) (corecrud.ListResult[*resourcemanagerv1.Organization], error) {
	if actor.Type == security.ActorTypeService {
		if err := authorizeActor(
			ctx, uc.authorizer, actor,
			"", OrganizationResourceType, "",
			RelationServiceReadResourceManager,
		); err != nil {
			return corecrud.ListResult[*resourcemanagerv1.Organization]{}, err
		}
		return uc.repo.List(ctx, query, nil, nil, showDeleted)
	}
	if err := requireTenantActor(actor); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Organization]{}, err
	}
	allowedIDs, err := listAllowedIDs(ctx, uc.authorizer, actor, RelationCanInspect, OrganizationResourceType)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Organization]{}, err
	}
	if !showDeleted {
		if len(allowedIDs) == 0 {
			return emptyListResult[*resourcemanagerv1.Organization](query)
		}
		return uc.repo.List(ctx, query, allowedIDs, nil, false)
	}
	deletedIDs, err := uc.listDeletedVisibleOrgIDs(ctx, actor)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Organization]{}, err
	}
	if len(allowedIDs) == 0 && len(deletedIDs) == 0 {
		return emptyListResult[*resourcemanagerv1.Organization](query)
	}
	return uc.repo.List(ctx, query, allowedIDs, deletedIDs, true)
}

// UpdateOrganization updates mutable metadata on an active, unfrozen organization.
func (uc *OrganizationUsecase) UpdateOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	prepared corecrud.PreparedUpdate[*resourcemanagerv1.Organization],
) (*resourcemanagerv1.Organization, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationAdmin, OrganizationResourceType, name.Organization,
		"",
	); err != nil {
		return nil, err
	}
	current, err := uc.repo.Get(ctx, name.Organization, false)
	if err != nil {
		return nil, err
	}
	if current.GetState() == resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN {
		return nil, ErrOrganizationFrozen
	}
	res := prepared.Resource()
	if prepared.Has(resourcemanagerv1.OrganizationUpdateFields.DisplayName) {
		trimmed := strings.TrimSpace(res.GetDisplayName())
		if trimmed == "" {
			return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidArgument)
		}
		res.DisplayName = &trimmed
	}
	if prepared.Has(resourcemanagerv1.OrganizationUpdateFields.Slug) {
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
	return uc.repo.Update(ctx, name.Organization, prepared, newEtag)
}

// DeleteOrganization soft-deletes an active team organization with no active projects.
func (uc *OrganizationUsecase) DeleteOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	etag string,
) (*resourcemanagerv1.Organization, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationOwner, OrganizationResourceType, name.Organization,
		"",
	); err != nil {
		return nil, err
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.SoftDelete(ctx, name.Organization, strings.TrimSpace(etag), newEtag)
}

// UndeleteOrganization restores a soft-deleted organization when its slug remains available.
func (uc *OrganizationUsecase) UndeleteOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	etag string,
) (*resourcemanagerv1.Organization, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationOwner, OrganizationResourceType, name.Organization,
		"",
	); err != nil {
		return nil, err
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.Undelete(ctx, name.Organization, strings.TrimSpace(etag), newEtag)
}

// FreezeOrganization marks an active organization as frozen by platform operations.
func (uc *OrganizationUsecase) FreezeOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	reason, etag string,
) (*resourcemanagerv1.Organization, error) {
	return uc.changeFrozenState(ctx, actor, name, true, strings.TrimSpace(reason), etag)
}

// UnfreezeOrganization restores a frozen organization to active state by platform operations.
func (uc *OrganizationUsecase) UnfreezeOrganization(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	etag string,
) (*resourcemanagerv1.Organization, error) {
	return uc.changeFrozenState(ctx, actor, name, false, "", etag)
}

func (uc *OrganizationUsecase) changeFrozenState(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationName,
	frozen bool,
	reason, etag string,
) (*resourcemanagerv1.Organization, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanFreeze, OrganizationResourceType, name.Organization,
		RelationServiceManageTenants,
	); err != nil {
		return nil, err
	}
	newEtag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	updated, prevReason, err := uc.repo.SetFrozen(ctx, name.Organization, frozen, reason, strings.TrimSpace(etag), newEtag)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetOrganizationFrozen(ctx, name.Organization, frozen); syncErr != nil {
		rollbackReason := ""
		if !frozen {
			rollbackReason = prevReason
		}
		if rollbackEtag, etagErr := corecrud.NewETag(); etagErr == nil {
			_, _, _ = uc.repo.SetFrozen(context.WithoutCancel(ctx), name.Organization, !frozen, rollbackReason, updated.GetEtag(), rollbackEtag)
		}
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return updated, nil
}

func (uc *OrganizationUsecase) canSeeDeletedOrganization(ctx context.Context, actor security.Actor, orgID string) (bool, error) {
	checks, err := uc.authorizer.BatchCheck(ctx, []openfga.Request{
		{Actor: actor, Action: RelationOwner, ResourceType: OrganizationResourceType, ResourceID: orgID},
		{Actor: actor, Action: RelationCanFreeze, ResourceType: OrganizationResourceType, ResourceID: orgID},
	})
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return checks[0] || checks[1], nil
}

func (uc *OrganizationUsecase) listDeletedVisibleOrgIDs(ctx context.Context, actor security.Actor) ([]string, error) {
	owned, err := listAllowedIDs(ctx, uc.authorizer, actor, RelationOwner, OrganizationResourceType)
	if err != nil {
		return nil, err
	}
	freezable, err := listAllowedIDs(ctx, uc.authorizer, actor, RelationCanFreeze, OrganizationResourceType)
	if err != nil {
		return nil, err
	}
	return mergeUniqueStrings(owned, freezable), nil
}

func mergeUniqueStrings(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, v := range list {
			if _, ok := seen[v]; ok {
				continue
			}
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func emptyListResult[T any](query corecrud.ListQuery) (corecrud.ListResult[T], error) {
	var total *int64
	if query.IncludeTotal() {
		zero := int64(0)
		total = &zero
	}
	return corecrud.NewListResult(query, []T{}, "", total)
}

// OrgKindToStorage converts OrganizationKind to its storage string.
func OrgKindToStorage(kind resourcemanagerv1.OrganizationKind) (string, error) {
	switch kind {
	case resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL:
		return OrgKindPersonal, nil
	case resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM:
		return OrgKindTeam, nil
	default:
		return "", fmt.Errorf("%w: unsupported organization kind %v", ErrInvalidArgument, kind)
	}
}

// OrgKindFromStorage converts a stored kind string to OrganizationKind.
func OrgKindFromStorage(raw string) (resourcemanagerv1.OrganizationKind, error) {
	switch raw {
	case OrgKindPersonal:
		return resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL, nil
	case OrgKindTeam:
		return resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM, nil
	default:
		return resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_UNSPECIFIED, fmt.Errorf("unknown stored organization kind %q", raw)
	}
}

// OrgStateToStorage converts OrganizationState to its storage string.
func OrgStateToStorage(state resourcemanagerv1.OrganizationState) (string, error) {
	switch state {
	case resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE:
		return OrgStateActive, nil
	case resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN:
		return OrgStateFrozen, nil
	default:
		return "", fmt.Errorf("%w: unsupported stored organization state %v", ErrInvalidArgument, state)
	}
}

// OrgStateFromStorage converts a stored state string to OrganizationState.
func OrgStateFromStorage(raw string) (resourcemanagerv1.OrganizationState, error) {
	switch raw {
	case OrgStateActive:
		return resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE, nil
	case OrgStateFrozen:
		return resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN, nil
	default:
		return resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_UNSPECIFIED, fmt.Errorf("unknown stored organization state %q", raw)
	}
}

func loadActiveUnfrozenOrg(ctx context.Context, orgs OrganizationRepo, orgID string) (*resourcemanagerv1.Organization, error) {
	org, err := orgs.Get(ctx, orgID, false)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, ErrOrganizationNotFound
		}
		return nil, err
	}
	if org.GetState() == resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN {
		return nil, ErrOrganizationFrozen
	}
	return org, nil
}
