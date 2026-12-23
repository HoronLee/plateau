package biz

const (
	DefaultPlatformID        = "default"
	PlatformResourceType     = "platform"
	OrganizationResourceType = "organization"
	ProjectResourceType      = "project"

	RelationPlatform                     = "platform"
	RelationOrganization                 = "organization"
	RelationFrozen                       = "frozen"
	RelationDeleted                      = "deleted"
	RelationOwner                        = "owner"
	RelationAdmin                        = "admin"
	RelationMember                       = "member"
	RelationEditor                       = "editor"
	RelationViewer                       = "viewer"
	RelationCanView                      = "can_view"
	RelationCanInspect                   = "can_inspect"
	RelationCanManage                    = "can_manage"
	RelationCanManageMembers             = "can_manage_members"
	RelationCanDelete                    = "can_delete"
	RelationCanCreateProject             = "can_create_project"
	RelationCanFreeze                    = "can_freeze"
	RelationCanEdit                      = "can_edit"
	RelationCanAdmin                     = "can_admin"
	RelationServiceReadResourceManager   = "service_read_resourcemanager"
	RelationServiceManageTenants         = "service_manage_tenants"
	RelationServiceManageServiceAccounts = "service_manage_service_accounts"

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

	ServiceAccountStateActive   = "active"
	ServiceAccountStateDisabled = "disabled"

	ServiceAccountClientIDPrefix = "sa_"
)
