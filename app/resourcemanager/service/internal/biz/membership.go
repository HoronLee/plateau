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

// RemovedProjectBinding records a direct project membership deleted when removing an organization member,
// enabling compensation rollback if downstream OpenFGA synchronization fails.
type RemovedProjectBinding struct {
	ProjectID string
	Role      resourcemanagerv1.ProjectRole
}

// MembershipRepo defines persistence operations for organization and project memberships.
type MembershipRepo interface {
	ListOrganizationMembers(ctx context.Context, orgID string, query corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.OrganizationMember], error)
	GetOrganizationMember(ctx context.Context, orgID, userID string) (*resourcemanagerv1.OrganizationMember, error)
	AddOrganizationMember(ctx context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) (*resourcemanagerv1.OrganizationMember, error)
	UpdateOrganizationMemberRole(ctx context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole) (updated *resourcemanagerv1.OrganizationMember, previousRole resourcemanagerv1.OrganizationRole, err error)
	RemoveOrganizationMember(ctx context.Context, orgID, userID string) (previousRole resourcemanagerv1.OrganizationRole, removedProjects []RemovedProjectBinding, err error)
	RestoreOrganizationMember(ctx context.Context, orgID, userID string, role resourcemanagerv1.OrganizationRole, projects []RemovedProjectBinding) error

	ListProjectMembers(ctx context.Context, projectID string, query corecrud.ListQuery) (corecrud.ListResult[*resourcemanagerv1.ProjectMember], error)
	AddProjectMember(ctx context.Context, orgID, projectID, userID string, role resourcemanagerv1.ProjectRole) (*resourcemanagerv1.ProjectMember, error)
	UpdateProjectMemberRole(ctx context.Context, projectID, userID string, role resourcemanagerv1.ProjectRole) (updated *resourcemanagerv1.ProjectMember, previousRole resourcemanagerv1.ProjectRole, err error)
	RemoveProjectMember(ctx context.Context, projectID, userID string) (previousRole resourcemanagerv1.ProjectRole, err error)
}

// MembershipUsecase enforces organization/project membership invariants and OpenFGA tuple synchronization.
type MembershipUsecase struct {
	members    MembershipRepo
	orgs       OrganizationRepo
	projects   ProjectRepo
	authz      AuthzRepo
	authorizer *openfga.Authorizer
}

// NewMembershipUsecase constructs MembershipUsecase.
func NewMembershipUsecase(
	members MembershipRepo,
	orgs OrganizationRepo,
	projects ProjectRepo,
	authz AuthzRepo,
	authorizer *openfga.Authorizer,
) (*MembershipUsecase, error) {
	if members == nil || orgs == nil || projects == nil || authz == nil || authorizer == nil {
		return nil, fmt.Errorf("resourcemanager membership usecase: required dependencies are nil")
	}
	return &MembershipUsecase{
		members:    members,
		orgs:       orgs,
		projects:   projects,
		authz:      authz,
		authorizer: authorizer,
	}, nil
}

// ListOrganizationMembers lists direct members of an organization.
func (uc *MembershipUsecase) ListOrganizationMembers(
	ctx context.Context,
	actor security.Actor,
	orgName resourcemanagerv1.OrganizationName,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.OrganizationMember], error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, OrganizationResourceType, orgName.Organization,
		RelationServiceReadResourceManager,
	); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, err
	}
	if _, err := uc.orgs.Get(ctx, orgName.Organization, true); err != nil {
		if errors.Is(err, ErrNotFound) {
			return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, ErrOrganizationNotFound
		}
		return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, err
	}
	return uc.members.ListOrganizationMembers(ctx, orgName.Organization, query)
}

// AddOrganizationMember adds a user to an active team organization.
func (uc *MembershipUsecase) AddOrganizationMember(
	ctx context.Context,
	actor security.Actor,
	orgName resourcemanagerv1.OrganizationName,
	userID string,
	role resourcemanagerv1.OrganizationRole,
) (*resourcemanagerv1.OrganizationMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, OrganizationResourceType, orgName.Organization,
		"",
	); err != nil {
		return nil, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" || strings.Contains(userID, "/") {
		return nil, fmt.Errorf("%w: user_id is invalid", ErrInvalidArgument)
	}
	if _, err := OrgRoleToStorage(role); err != nil {
		return nil, err
	}
	if err := uc.requireMutableTeamOrg(ctx, orgName.Organization); err != nil {
		return nil, err
	}
	if role == resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER {
		if err := uc.requireOrganizationOwner(ctx, actor, orgName.Organization); err != nil {
			return nil, err
		}
	}
	member, err := uc.members.AddOrganizationMember(ctx, orgName.Organization, userID, role)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetOrganizationRole(ctx, orgName.Organization, userID, role); syncErr != nil {
		_, _, _ = uc.members.RemoveOrganizationMember(ctx, orgName.Organization, userID)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return member, nil
}

// UpdateOrganizationMember updates an existing member's role in an active team organization.
func (uc *MembershipUsecase) UpdateOrganizationMember(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationMemberName,
	role resourcemanagerv1.OrganizationRole,
) (*resourcemanagerv1.OrganizationMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, OrganizationResourceType, name.Organization,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := OrgRoleToStorage(role); err != nil {
		return nil, err
	}
	if err := uc.requireMutableTeamOrg(ctx, name.Organization); err != nil {
		return nil, err
	}
	existing, err := uc.members.GetOrganizationMember(ctx, name.Organization, name.User)
	if err != nil {
		return nil, err
	}
	if existing.GetRole() == resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER ||
		role == resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER {
		if err := uc.requireOrganizationOwner(ctx, actor, name.Organization); err != nil {
			return nil, err
		}
	}
	updated, prevRole, err := uc.members.UpdateOrganizationMemberRole(ctx, name.Organization, name.User, role)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetOrganizationRole(ctx, name.Organization, name.User, role); syncErr != nil {
		_, _, _ = uc.members.UpdateOrganizationMemberRole(ctx, name.Organization, name.User, prevRole)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return updated, nil
}

// RemoveOrganizationMember removes a member from an active team organization and cleans up their project roles in it.
func (uc *MembershipUsecase) RemoveOrganizationMember(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.OrganizationMemberName,
) error {
	if err := requireHumanActor(actor); err != nil {
		return err
	}
	selfLeave := actor.ID == name.User
	if !selfLeave {
		if err := authorizeActor(
			ctx, uc.authorizer, actor,
			RelationCanManageMembers, OrganizationResourceType, name.Organization,
			"",
		); err != nil {
			return err
		}
	}
	if err := uc.requireMutableTeamOrg(ctx, name.Organization); err != nil {
		return err
	}
	existing, err := uc.members.GetOrganizationMember(ctx, name.Organization, name.User)
	if err != nil {
		return err
	}
	if !selfLeave && existing.GetRole() == resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER {
		if err := uc.requireOrganizationOwner(ctx, actor, name.Organization); err != nil {
			return err
		}
	}
	prevRole, removedProjects, err := uc.members.RemoveOrganizationMember(ctx, name.Organization, name.User)
	if err != nil {
		return err
	}
	projectIDs := make([]string, len(removedProjects))
	for i, binding := range removedProjects {
		projectIDs[i] = binding.ProjectID
	}
	if syncErr := uc.authz.RemoveOrganizationRoles(ctx, name.Organization, name.User, projectIDs); syncErr != nil {
		_ = uc.members.RestoreOrganizationMember(ctx, name.Organization, name.User, prevRole, removedProjects)
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return nil
}

// ListProjectMembers lists direct members of a project.
func (uc *MembershipUsecase) ListProjectMembers(
	ctx context.Context,
	actor security.Actor,
	projName resourcemanagerv1.ProjectName,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.ProjectMember], error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanInspect, ProjectResourceType, projName.Project,
		RelationServiceReadResourceManager,
	); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, err
	}
	if _, err := uc.projects.Get(ctx, projName.Project, true); err != nil {
		if errors.Is(err, ErrNotFound) {
			return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, ErrProjectNotFound
		}
		return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, err
	}
	return uc.members.ListProjectMembers(ctx, projName.Project, query)
}

// AddProjectMember adds an existing organization member to a project.
func (uc *MembershipUsecase) AddProjectMember(
	ctx context.Context,
	actor security.Actor,
	projName resourcemanagerv1.ProjectName,
	userID string,
	role resourcemanagerv1.ProjectRole,
) (*resourcemanagerv1.ProjectMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, ProjectResourceType, projName.Project,
		"",
	); err != nil {
		return nil, err
	}
	userID = strings.TrimSpace(userID)
	if userID == "" || strings.Contains(userID, "/") {
		return nil, fmt.Errorf("%w: user_id is invalid", ErrInvalidArgument)
	}
	if _, err := ProjectRoleToStorage(role); err != nil {
		return nil, err
	}
	orgID, err := uc.requireMutableProjectOrg(ctx, projName.Project)
	if err != nil {
		return nil, err
	}
	member, err := uc.members.AddProjectMember(ctx, orgID, projName.Project, userID, role)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetProjectRole(ctx, projName.Project, userID, role); syncErr != nil {
		_, _ = uc.members.RemoveProjectMember(ctx, projName.Project, userID)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return member, nil
}

// UpdateProjectMember updates an existing project member's role.
func (uc *MembershipUsecase) UpdateProjectMember(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectMemberName,
	role resourcemanagerv1.ProjectRole,
) (*resourcemanagerv1.ProjectMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	if _, err := ProjectRoleToStorage(role); err != nil {
		return nil, err
	}
	if _, err := uc.requireMutableProjectOrg(ctx, name.Project); err != nil {
		return nil, err
	}
	updated, prevRole, err := uc.members.UpdateProjectMemberRole(ctx, name.Project, name.User, role)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetProjectRole(ctx, name.Project, name.User, role); syncErr != nil {
		_, _, _ = uc.members.UpdateProjectMemberRole(ctx, name.Project, name.User, prevRole)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return updated, nil
}

// RemoveProjectMember removes a direct member binding from a project.
func (uc *MembershipUsecase) RemoveProjectMember(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectMemberName,
) error {
	if err := requireHumanActor(actor); err != nil {
		return err
	}
	if actor.ID != name.User {
		if err := authorizeActor(
			ctx, uc.authorizer, actor,
			RelationCanManageMembers, ProjectResourceType, name.Project,
			"",
		); err != nil {
			return err
		}
	}
	orgID, err := uc.requireMutableProjectOrg(ctx, name.Project)
	if err != nil {
		return err
	}
	prevRole, err := uc.members.RemoveProjectMember(ctx, name.Project, name.User)
	if err != nil {
		return err
	}
	if syncErr := uc.authz.RemoveProjectRoles(ctx, name.Project, name.User); syncErr != nil {
		_, _ = uc.members.AddProjectMember(ctx, orgID, name.Project, name.User, prevRole)
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	return nil
}

func (uc *MembershipUsecase) requireMutableTeamOrg(ctx context.Context, orgID string) error {
	org, err := loadActiveUnfrozenOrg(ctx, uc.orgs, orgID)
	if err != nil {
		return err
	}
	if org.GetKind() == resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL {
		return ErrPersonalImmutable
	}
	return nil
}

func (uc *MembershipUsecase) requireMutableProjectOrg(ctx context.Context, projectID string) (string, error) {
	proj, err := uc.projects.Get(ctx, projectID, false)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", ErrProjectNotFound
		}
		return "", err
	}
	parentName, err := resourcemanagerv1.ParseOrganizationName(proj.GetParent())
	if err != nil {
		return "", err
	}
	if err := uc.requireMutableTeamOrg(ctx, parentName.Organization); err != nil {
		return "", err
	}
	return parentName.Organization, nil
}

func (uc *MembershipUsecase) requireOrganizationOwner(ctx context.Context, actor security.Actor, orgID string) error {
	isOwner, err := checkRelation(ctx, uc.authorizer, actor, RelationOwner, OrganizationResourceType, orgID)
	if err != nil {
		return err
	}
	if !isOwner {
		return ErrOwnerRoleRestricted
	}
	return nil
}

// OrgRoleToStorage converts OrganizationRole to its storage and OpenFGA relation name.
func OrgRoleToStorage(role resourcemanagerv1.OrganizationRole) (string, error) {
	switch role {
	case resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER:
		return OrgRoleOwner, nil
	case resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN:
		return OrgRoleAdmin, nil
	case resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER:
		return OrgRoleMember, nil
	default:
		return "", fmt.Errorf("%w: unsupported organization role %v", ErrInvalidArgument, role)
	}
}

// OrgRoleFromStorage converts a stored role string to OrganizationRole.
func OrgRoleFromStorage(raw string) (resourcemanagerv1.OrganizationRole, error) {
	switch raw {
	case OrgRoleOwner:
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER, nil
	case OrgRoleAdmin:
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN, nil
	case OrgRoleMember:
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER, nil
	default:
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, fmt.Errorf("unknown stored organization role %q", raw)
	}
}

// ProjectRoleToStorage converts ProjectRole to its storage and OpenFGA relation name.
func ProjectRoleToStorage(role resourcemanagerv1.ProjectRole) (string, error) {
	switch role {
	case resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN:
		return ProjectRoleAdmin, nil
	case resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR:
		return ProjectRoleEditor, nil
	case resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER:
		return ProjectRoleViewer, nil
	default:
		return "", fmt.Errorf("%w: unsupported project role %v", ErrInvalidArgument, role)
	}
}

// ProjectRoleFromStorage converts a stored role string to ProjectRole.
func ProjectRoleFromStorage(raw string) (resourcemanagerv1.ProjectRole, error) {
	switch raw {
	case ProjectRoleAdmin:
		return resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN, nil
	case ProjectRoleEditor:
		return resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR, nil
	case ProjectRoleViewer:
		return resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER, nil
	default:
		return resourcemanagerv1.ProjectRole_PROJECT_ROLE_UNSPECIFIED, fmt.Errorf("unknown stored project role %q", raw)
	}
}
