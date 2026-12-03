// Package biz implements domain use cases, authorization policies, and repository contracts for resourcemanager.service.
package biz

import (
	"errors"

	"github.com/google/wire"
)

// ProviderSet wires all ResourceManager domain use cases.
var ProviderSet = wire.NewSet(
	NewOrganizationUsecase,
	NewProjectUsecase,
	NewMembershipUsecase,
)

const (
	DefaultPlatformID        = "default"
	PlatformResourceType     = "platform"
	OrganizationResourceType = "organization"
	ProjectResourceType      = "project"

	RelationPlatform                   = "platform"
	RelationOrganization               = "organization"
	RelationOwner                      = "owner"
	RelationAdmin                      = "admin"
	RelationMember                     = "member"
	RelationEditor                     = "editor"
	RelationViewer                     = "viewer"
	RelationCanView                    = "can_view"
	RelationCanInspect                 = "can_inspect"
	RelationCanManage                  = "can_manage"
	RelationCanManageMembers           = "can_manage_members"
	RelationCanDelete                  = "can_delete"
	RelationCanCreateProject           = "can_create_project"
	RelationCanFreeze                  = "can_freeze"
	RelationCanEdit                    = "can_edit"
	RelationCanAdmin                   = "can_admin"
	RelationServiceReadResourceManager = "service_read_resourcemanager"
	RelationServiceManageTenants       = "service_manage_tenants"

	OrgKindPersonal = "personal"
	OrgKindTeam     = "team"

	OrgStateActive = "active"
	OrgStateFrozen = "frozen"

	OrgRoleOwner  = "owner"
	OrgRoleAdmin  = "admin"
	OrgRoleMember = "member"

	ProjectRoleAdmin  = "admin"
	ProjectRoleEditor = "editor"
	ProjectRoleViewer = "viewer"
)

var (
	ErrNotFound              = errors.New("resource not found")
	ErrOrganizationNotFound  = errors.New("organization not found")
	ErrProjectNotFound       = errors.New("project not found")
	ErrAlreadyExists         = errors.New("resource already exists")
	ErrSlugAlreadyExists     = errors.New("slug already exists")
	ErrEtagMismatch          = errors.New("etag mismatch")
	ErrInvalidState          = errors.New("invalid state transition")
	ErrOrganizationFrozen    = errors.New("organization is frozen")
	ErrPersonalImmutable     = errors.New("personal organization does not allow this operation")
	ErrHasActiveProjects     = errors.New("organization still has active projects")
	ErrLastOwnerProtected    = errors.New("organization must retain at least one owner")
	ErrNotOrganizationMember = errors.New("user must be an organization member first")
	ErrOwnerRoleRestricted   = errors.New("only organization owners can grant or modify owner roles")
	ErrInvalidArgument       = errors.New("invalid argument")
	ErrDownstreamUnavailable = errors.New("downstream dependency unavailable")
)
