package biz

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	crudv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/crud/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
)

const userLookupBatchSize = 50

// RemovedProjectBinding records a direct human project membership deleted when removing an organization member,
// enabling compensation rollback if downstream OpenFGA synchronization fails.
type RemovedProjectBinding struct {
	ProjectID string
	Roles     []resourcemanagerv1.ProjectRole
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
	AddProjectMember(ctx context.Context, orgID, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string, roles []resourcemanagerv1.ProjectRole) (*resourcemanagerv1.ProjectMember, error)
	UpdateProjectMemberRoles(ctx context.Context, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string, roles []resourcemanagerv1.ProjectRole) (updated *resourcemanagerv1.ProjectMember, previousRoles []resourcemanagerv1.ProjectRole, err error)
	RemoveProjectMember(ctx context.Context, projectID string, actorType resourcemanagerv1.MemberActorType, actorID string) (previousRoles []resourcemanagerv1.ProjectRole, err error)
}

// MembershipUsecase enforces organization/project membership invariants, OpenFGA tuple synchronization, and member display enrichment.
type MembershipUsecase struct {
	members         MembershipRepo
	orgs            OrganizationRepo
	projects        ProjectRepo
	serviceAccounts ServiceAccountRepo
	identityUsers   identityv1.UserServiceClient
	authz           AuthzRepo
	authorizer      *openfga.Authorizer
}

// NewMembershipUsecase constructs MembershipUsecase.
func NewMembershipUsecase(
	members MembershipRepo,
	orgs OrganizationRepo,
	projects ProjectRepo,
	serviceAccounts ServiceAccountRepo,
	identityUsers identityv1.UserServiceClient,
	authz AuthzRepo,
	authorizer *openfga.Authorizer,
) (*MembershipUsecase, error) {
	if members == nil || orgs == nil || projects == nil || serviceAccounts == nil || identityUsers == nil || authz == nil || authorizer == nil {
		return nil, fmt.Errorf("resourcemanager membership usecase: required dependencies are nil")
	}
	return &MembershipUsecase{
		members:         members,
		orgs:            orgs,
		projects:        projects,
		serviceAccounts: serviceAccounts,
		identityUsers:   identityUsers,
		authz:           authz,
		authorizer:      authorizer,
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
	res, err := uc.members.ListOrganizationMembers(ctx, orgName.Organization, query)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, err
	}
	uc.enrichOrganizationMembers(ctx, res.Items())
	return res, nil
}

// AddOrganizationMember adds a user (identified by user_id or exact email) to an active team organization.
func (uc *MembershipUsecase) AddOrganizationMember(
	ctx context.Context,
	actor security.Actor,
	orgName resourcemanagerv1.OrganizationName,
	userID string,
	rawEmail string,
	role resourcemanagerv1.OrganizationRole,
) (*resourcemanagerv1.OrganizationMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, OrganizationResourceType, orgName.Organization,
		"",
	); err != nil {
		return nil, err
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

	userID = strings.TrimSpace(userID)
	trimmedEmail := strings.TrimSpace(rawEmail)
	if userID == "" && trimmedEmail == "" {
		return nil, fmt.Errorf("%w: either user_id or email is required", ErrInvalidArgument)
	}

	var matchedUser *identityv1.User
	if trimmedEmail != "" {
		canonicalEmail := security.NormalizeEmail(trimmedEmail)
		if canonicalEmail == "" || !strings.Contains(canonicalEmail, "@") {
			return nil, fmt.Errorf("%w: email is invalid", ErrInvalidArgument)
		}
		resolved, err := uc.lookupActiveUserByEmail(ctx, canonicalEmail)
		if err != nil {
			return nil, err
		}
		if userID != "" && userID != resolved.GetUserId() {
			return nil, fmt.Errorf("%w: user_id and email do not refer to the same user", ErrInvalidArgument)
		}
		userID = resolved.GetUserId()
		matchedUser = resolved
	}
	if !validActorIdentifier(userID) {
		return nil, fmt.Errorf("%w: user_id is invalid", ErrInvalidArgument)
	}

	member, err := uc.members.AddOrganizationMember(ctx, orgName.Organization, userID, role)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetOrganizationRole(ctx, orgName.Organization, userID, role); syncErr != nil {
		_, _, _ = uc.members.RemoveOrganizationMember(context.WithoutCancel(ctx), orgName.Organization, userID)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	if matchedUser != nil {
		member.Email, member.DisplayName, member.AvatarUri = userDisplayFields(matchedUser)
	} else {
		uc.enrichOrganizationMembers(ctx, []*resourcemanagerv1.OrganizationMember{member})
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
		_, _, _ = uc.members.UpdateOrganizationMemberRole(context.WithoutCancel(ctx), name.Organization, name.User, prevRole)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	uc.enrichOrganizationMembers(ctx, []*resourcemanagerv1.OrganizationMember{updated})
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
		_ = uc.members.RestoreOrganizationMember(context.WithoutCancel(ctx), name.Organization, name.User, prevRole, removedProjects)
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
	if err := ensureVisibleProject(ctx, uc.projects, uc.authorizer, actor, projName.Project); err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, err
	}
	res, err := uc.members.ListProjectMembers(ctx, projName.Project, query)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, err
	}
	uc.enrichProjectMembers(ctx, res.Items())
	return res, nil
}

// AddProjectMember binds an eligible human or same-organization service account to a project with one or more roles.
func (uc *MembershipUsecase) AddProjectMember(
	ctx context.Context,
	actor security.Actor,
	projName resourcemanagerv1.ProjectName,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
	roles []resourcemanagerv1.ProjectRole,
) (*resourcemanagerv1.ProjectMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, ProjectResourceType, projName.Project,
		"",
	); err != nil {
		return nil, err
	}
	actorID = strings.TrimSpace(actorID)
	if _, err := FormatProjectMemberID(actorType, actorID); err != nil {
		return nil, err
	}
	normalizedRoles, err := NormalizeProjectRoles(roles)
	if err != nil {
		return nil, err
	}
	orgID, err := uc.requireActiveUnfrozenProjectOrg(ctx, projName.Project)
	if err != nil {
		return nil, err
	}
	member, err := uc.members.AddProjectMember(ctx, orgID, projName.Project, actorType, actorID, normalizedRoles)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetProjectRoles(ctx, projName.Project, actorType, actorID, normalizedRoles); syncErr != nil {
		_, _ = uc.members.RemoveProjectMember(context.WithoutCancel(ctx), projName.Project, actorType, actorID)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	uc.enrichProjectMembers(ctx, []*resourcemanagerv1.ProjectMember{member})
	return member, nil
}

// UpdateProjectMember replaces an existing project member's assigned roles.
func (uc *MembershipUsecase) UpdateProjectMember(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectMemberName,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
	roles []resourcemanagerv1.ProjectRole,
) (*resourcemanagerv1.ProjectMember, error) {
	if err := authorizeActor(
		ctx, uc.authorizer, actor,
		RelationCanManageMembers, ProjectResourceType, name.Project,
		"",
	); err != nil {
		return nil, err
	}
	normalizedRoles, err := NormalizeProjectRoles(roles)
	if err != nil {
		return nil, err
	}
	if _, err := uc.requireActiveUnfrozenProjectOrg(ctx, name.Project); err != nil {
		return nil, err
	}
	updated, prevRoles, err := uc.members.UpdateProjectMemberRoles(ctx, name.Project, actorType, actorID, normalizedRoles)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.authz.SetProjectRoles(ctx, name.Project, actorType, actorID, normalizedRoles); syncErr != nil {
		_, _, _ = uc.members.UpdateProjectMemberRoles(context.WithoutCancel(ctx), name.Project, actorType, actorID, prevRoles)
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, syncErr)
	}
	uc.enrichProjectMembers(ctx, []*resourcemanagerv1.ProjectMember{updated})
	return updated, nil
}

// RemoveProjectMember removes a direct member binding from a project.
func (uc *MembershipUsecase) RemoveProjectMember(
	ctx context.Context,
	actor security.Actor,
	name resourcemanagerv1.ProjectMemberName,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
) error {
	selfLeave := actor.Type == security.ActorTypeHuman &&
		actorType == resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN &&
		actor.ID == actorID
	if !selfLeave {
		if err := authorizeActor(
			ctx, uc.authorizer, actor,
			RelationCanManageMembers, ProjectResourceType, name.Project,
			"",
		); err != nil {
			return err
		}
	}
	orgID, err := uc.requireActiveUnfrozenProjectOrg(ctx, name.Project)
	if err != nil {
		return err
	}
	prevRoles, err := uc.members.RemoveProjectMember(ctx, name.Project, actorType, actorID)
	if err != nil {
		return err
	}
	if syncErr := uc.authz.RemoveProjectRoles(ctx, actorType, actorID, name.Project); syncErr != nil {
		_, _ = uc.members.AddProjectMember(context.WithoutCancel(ctx), orgID, name.Project, actorType, actorID, prevRoles)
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

func (uc *MembershipUsecase) requireActiveUnfrozenProjectOrg(ctx context.Context, projectID string) (string, error) {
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
	if _, err := loadActiveUnfrozenOrg(ctx, uc.orgs, parentName.Organization); err != nil {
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

func (uc *MembershipUsecase) lookupActiveUserByEmail(ctx context.Context, canonicalEmail string) (*identityv1.User, error) {
	resp, err := uc.identityUsers.ListUsers(ctx, &identityv1.ListUsersRequest{
		PageSize: 2,
		Filter:   "email = " + strconv.Quote(canonicalEmail),
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	for _, u := range resp.GetUsers() {
		if security.NormalizeEmail(u.GetEmail()) == canonicalEmail &&
			u.GetStatus() == identityv1.UserStatus_USER_STATUS_ACTIVE &&
			u.GetDeleteTime() == nil {
			return u, nil
		}
	}
	return nil, ErrUserNotFound
}

func (uc *MembershipUsecase) enrichOrganizationMembers(ctx context.Context, items []*resourcemanagerv1.OrganizationMember) {
	if len(items) == 0 {
		return
	}
	userIDs := make([]string, 0, len(items))
	for _, m := range items {
		if id := strings.TrimSpace(m.GetUserId()); id != "" {
			userIDs = append(userIDs, id)
		}
	}
	usersByID := uc.resolveUsersByIDs(ctx, userIDs)
	for _, m := range items {
		if u, ok := usersByID[m.GetUserId()]; ok {
			m.Email, m.DisplayName, m.AvatarUri = userDisplayFields(u)
		}
	}
}

func (uc *MembershipUsecase) enrichProjectMembers(ctx context.Context, items []*resourcemanagerv1.ProjectMember) {
	if len(items) == 0 {
		return
	}
	var (
		userIDs []string
		saIDs   []string
	)
	for _, m := range items {
		id := strings.TrimSpace(m.GetActorId())
		if id == "" {
			continue
		}
		switch m.GetActorType() {
		case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN:
			userIDs = append(userIDs, id)
		case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT:
			saIDs = append(saIDs, id)
		}
	}
	usersByID := uc.resolveUsersByIDs(ctx, userIDs)

	var saByID map[string]*resourcemanagerv1.ServiceAccount
	if len(saIDs) > 0 {
		slices.Sort(saIDs)
		saIDs = slices.Compact(saIDs)
		if accounts, err := uc.serviceAccounts.ListByIDs(ctx, saIDs); err == nil {
			saByID = make(map[string]*resourcemanagerv1.ServiceAccount, len(accounts))
			for _, sa := range accounts {
				saByID[sa.GetServiceAccountId()] = sa
			}
		}
	}

	for _, m := range items {
		switch m.GetActorType() {
		case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN:
			if u, ok := usersByID[m.GetActorId()]; ok {
				m.Email, m.DisplayName, m.AvatarUri = userDisplayFields(u)
			}
		case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT:
			if sa, ok := saByID[m.GetActorId()]; ok {
				m.ServiceAccountId = sa.GetAccountId()
				m.DisplayName = strings.TrimSpace(sa.GetDisplayName())
			}
		}
	}
}

func (uc *MembershipUsecase) resolveUsersByIDs(ctx context.Context, rawIDs []string) map[string]*identityv1.User {
	if len(rawIDs) == 0 {
		return nil
	}
	ids := slices.Clone(rawIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)

	resolved := make(map[string]*identityv1.User, len(ids))
	for chunk := range slices.Chunk(ids, userLookupBatchSize) {
		clauses := make([]string, len(chunk))
		for i, id := range chunk {
			clauses[i] = "user_id = " + strconv.Quote(id)
		}
		resp, err := uc.identityUsers.ListUsers(ctx, &identityv1.ListUsersRequest{
			PageSize:    int32(len(chunk)),
			Filter:      strings.Join(clauses, " OR "),
			ShowDeleted: true,
		})
		if err != nil {
			continue
		}
		for _, u := range resp.GetUsers() {
			resolved[u.GetUserId()] = u
		}
	}
	return resolved
}

func userDisplayFields(u *identityv1.User) (email, displayName, avatarURI string) {
	email = strings.TrimSpace(u.GetEmail())
	profile := u.GetProfile()
	displayName = cmp.Or(
		strings.TrimSpace(profile.GetName()),
		strings.TrimSpace(profile.GetNickname()),
		strings.TrimSpace(profile.GetPreferredUsername()),
	)
	avatarURI = strings.TrimSpace(profile.GetPicture())
	return email, displayName, avatarURI
}

func validActorIdentifier(id string) bool {
	if id == "" || id == "*" || strings.ContainsAny(id, "/#:") {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) == -1
}

// MemberActorTypeToStorage converts MemberActorType to the canonical security.ActorType storage string.
func MemberActorTypeToStorage(actorType resourcemanagerv1.MemberActorType) (string, error) {
	switch actorType {
	case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN:
		return string(security.ActorTypeHuman), nil
	case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT:
		return string(security.ActorTypeServiceAccount), nil
	default:
		return "", fmt.Errorf("%w: unsupported member actor_type %v", ErrInvalidArgument, actorType)
	}
}

// MemberActorTypeFromStorage converts a stored actor_type string to MemberActorType.
func MemberActorTypeFromStorage(raw string) (resourcemanagerv1.MemberActorType, error) {
	switch security.ActorType(raw) {
	case security.ActorTypeHuman:
		return resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN, nil
	case security.ActorTypeServiceAccount:
		return resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, nil
	default:
		return resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_UNSPECIFIED, fmt.Errorf("unknown stored member actor_type %q", raw)
	}
}

// MemberOpenFGASubject maps a project member's actor_type and actor_id to its canonical OpenFGA subject.
func MemberOpenFGASubject(actorType resourcemanagerv1.MemberActorType, actorID string) (string, error) {
	storedType, err := MemberActorTypeToStorage(actorType)
	if err != nil {
		return "", err
	}
	if !validActorIdentifier(actorID) {
		return "", fmt.Errorf("%w: actor_id is invalid", ErrInvalidArgument)
	}
	return openfga.DefaultSubject(security.Actor{
		Type: security.ActorType(storedType),
		ID:   actorID,
	})
}

// FormatProjectMemberID builds the colon-free composite `{member}` segment (`human-<id>` or `service_account-<id>`).
func FormatProjectMemberID(actorType resourcemanagerv1.MemberActorType, actorID string) (string, error) {
	prefix, err := MemberActorTypeToStorage(actorType)
	if err != nil {
		return "", err
	}
	if !validActorIdentifier(actorID) {
		return "", fmt.Errorf("%w: actor_id is invalid", ErrInvalidArgument)
	}
	return prefix + "-" + actorID, nil
}

// ParseProjectMemberID parses a composite `{member}` segment (`human-<id>` or `service_account-<id>`).
func ParseProjectMemberID(member string) (resourcemanagerv1.MemberActorType, string, error) {
	humanPrefix := string(security.ActorTypeHuman) + "-"
	saPrefix := string(security.ActorTypeServiceAccount) + "-"

	var (
		actorType resourcemanagerv1.MemberActorType
		actorID   string
	)
	switch {
	case strings.HasPrefix(member, humanPrefix):
		actorType = resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN
		actorID = strings.TrimPrefix(member, humanPrefix)
	case strings.HasPrefix(member, saPrefix):
		actorType = resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT
		actorID = strings.TrimPrefix(member, saPrefix)
	default:
		return resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_UNSPECIFIED, "",
			crudv1.ErrorCrudErrorReasonInvalidResourceName("invalid ProjectMember member segment %q", member)
	}
	if !validActorIdentifier(actorID) {
		return resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_UNSPECIFIED, "",
			crudv1.ErrorCrudErrorReasonInvalidResourceName("invalid ProjectMember member segment %q", member)
	}
	return actorType, actorID, nil
}

// NormalizeProjectRoles validates, deduplicates, and stably sorts ProjectRole values in enum order.
func NormalizeProjectRoles(roles []resourcemanagerv1.ProjectRole) ([]resourcemanagerv1.ProjectRole, error) {
	if len(roles) == 0 {
		return nil, fmt.Errorf("%w: at least one project role is required", ErrInvalidArgument)
	}
	normalized := slices.Clone(roles)
	for _, r := range normalized {
		if _, err := ProjectRoleToStorage(r); err != nil {
			return nil, err
		}
	}
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}

// ProjectRolesToStorage validates, deduplicates, sorts, and converts ProjectRole values to stored relation strings.
func ProjectRolesToStorage(roles []resourcemanagerv1.ProjectRole) ([]string, error) {
	normalized, err := NormalizeProjectRoles(roles)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(normalized))
	for i, r := range normalized {
		s, convErr := ProjectRoleToStorage(r)
		if convErr != nil {
			return nil, convErr
		}
		out[i] = s
	}
	return out, nil
}

// ProjectRolesFromStorage converts stored relation strings back into stably ordered ProjectRole values.
func ProjectRolesFromStorage(raw []string) ([]resourcemanagerv1.ProjectRole, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("stored project member roles are empty")
	}
	out := make([]resourcemanagerv1.ProjectRole, len(raw))
	for i, item := range raw {
		role, err := ProjectRoleFromStorage(item)
		if err != nil {
			return nil, err
		}
		out[i] = role
	}
	return NormalizeProjectRoles(out)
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
