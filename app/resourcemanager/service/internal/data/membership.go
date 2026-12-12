package data

import (
	"context"
	"fmt"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/organization"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/organizationmember"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/projectmember"
	"github.com/HoronLee/plateau/security"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
)

type membershipRepo struct {
	ent            *entmodel.Client
	orgListFields  *entcrud.ListFields[*entmodel.OrganizationMember]
	orgMapper      *crudmapper.ResourceMapper[*resourcemanagerv1.OrganizationMember, entmodel.OrganizationMember]
	projListFields *entcrud.ListFields[*entmodel.ProjectMember]
	projMapper     *crudmapper.ResourceMapper[*resourcemanagerv1.ProjectMember, entmodel.ProjectMember]
}

// NewMembershipRepo constructs biz.MembershipRepo backed by Ent transactional queries and CRUD mappers.
func NewMembershipRepo(data *Data) (biz.MembershipRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("resourcemanager membership repo: data is nil")
	}
	orgListFields, err := entcrud.NewListFields[*entmodel.OrganizationMember](
		entcrud.Columns(organizationmember.ValidColumn),
		entcrud.Bind(resourcemanagerv1.OrganizationMemberFields.UserId, organizationmember.FieldUserID).Filter().Order(),
		entcrud.WithEnum(
			entcrud.Bind(resourcemanagerv1.OrganizationMemberFields.Role, organizationmember.FieldRole).Filter().Order(),
			biz.OrgRoleToStorage,
			biz.OrgRoleFromStorage,
		),
		entcrud.Bind(resourcemanagerv1.OrganizationMemberFields.CreateTime, organizationmember.FieldCreateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.OrganizationMemberFields.UpdateTime, organizationmember.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(resourcemanagerv1.OrganizationMemberFields.CreateTime, corecrud.OrderAscending),
		entcrud.CursorKey[string](organizationmember.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build OrganizationMember ListFields: %w", err)
	}
	orgMapper, err := crudmapper.NewResourceMapper[*resourcemanagerv1.OrganizationMember, entmodel.OrganizationMember](
		crudmapper.WithEnum(biz.OrgRoleFromStorage),
		crudmapper.WithResourceName(func(po *entmodel.OrganizationMember) (string, error) {
			return resourcemanagerv1.NewOrganizationMemberName(po.OrganizationID, po.UserID).Format()
		}),
		crudmapper.WithPostToDTOHook(func(po *entmodel.OrganizationMember, dto *resourcemanagerv1.OrganizationMember) error {
			dto.Organization = resourcemanagerv1.NewOrganizationName(po.OrganizationID).MustFormat()
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build OrganizationMember ResourceMapper: %w", err)
	}
	projListFields, err := entcrud.NewListFields[*entmodel.ProjectMember](
		entcrud.Columns(projectmember.ValidColumn),
		entcrud.WithEnum(
			entcrud.Bind(resourcemanagerv1.ProjectMemberFields.ActorType, projectmember.FieldActorType).Filter().Order(),
			biz.MemberActorTypeToStorage,
			biz.MemberActorTypeFromStorage,
		),
		entcrud.Bind(resourcemanagerv1.ProjectMemberFields.ActorId, projectmember.FieldActorID).Filter().Order(),
		entcrud.Custom(resourcemanagerv1.ProjectMemberFields.Roles, projectmember.FieldRoles, func(
			operator corecrud.FilterOperator,
			value corecrud.FilterValue,
		) (entcrud.SelectorPredicate, error) {
			if operator != corecrud.FilterOperatorHas {
				return nil, fmt.Errorf("roles only supports the ':' has operator")
			}
			num, ok := value.EnumNumber()
			if !ok {
				return nil, fmt.Errorf("expected ProjectRole enum literal")
			}
			storedRole, convErr := biz.ProjectRoleToStorage(resourcemanagerv1.ProjectRole(num))
			if convErr != nil {
				return nil, convErr
			}
			return func(selector *entsql.Selector) *entsql.Predicate {
				return sqljson.ValueContains(selector.C(projectmember.FieldRoles), storedRole)
			}, nil
		}).Filter(),
		entcrud.Bind(resourcemanagerv1.ProjectMemberFields.CreateTime, projectmember.FieldCreateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ProjectMemberFields.UpdateTime, projectmember.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(resourcemanagerv1.ProjectMemberFields.CreateTime, corecrud.OrderAscending),
		entcrud.CursorKey[string](projectmember.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build ProjectMember ListFields: %w", err)
	}
	projMapper, err := crudmapper.NewResourceMapper[*resourcemanagerv1.ProjectMember, entmodel.ProjectMember](
		crudmapper.WithEnum(biz.MemberActorTypeFromStorage),
		crudmapper.WithConverters(crudmapper.TypeConverter{
			SrcType: []string(nil),
			DstType: []resourcemanagerv1.ProjectRole(nil),
			Fn: func(src any) (any, error) {
				raw, ok := src.([]string)
				if !ok {
					return nil, fmt.Errorf("project member roles source has type %T, want []string", src)
				}
				return biz.ProjectRolesFromStorage(raw)
			},
		}),
		crudmapper.WithResourceName(func(po *entmodel.ProjectMember) (string, error) {
			actorType, convErr := biz.MemberActorTypeFromStorage(po.ActorType)
			if convErr != nil {
				return "", convErr
			}
			memberID, fmtErr := biz.FormatProjectMemberID(actorType, po.ActorID)
			if fmtErr != nil {
				return "", fmtErr
			}
			return resourcemanagerv1.NewProjectMemberName(po.ProjectID, memberID).Format()
		}),
		crudmapper.WithPostToDTOHook(func(po *entmodel.ProjectMember, dto *resourcemanagerv1.ProjectMember) error {
			dto.Project = resourcemanagerv1.NewProjectName(po.ProjectID).MustFormat()
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build ProjectMember ResourceMapper: %w", err)
	}
	return &membershipRepo{
		ent:            data.ent,
		orgListFields:  orgListFields,
		orgMapper:      orgMapper,
		projListFields: projListFields,
		projMapper:     projMapper,
	}, nil
}

func (r *membershipRepo) ListOrganizationMembers(
	ctx context.Context,
	orgID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.OrganizationMember], error) {
	q := r.ent.OrganizationMember.Query().Where(organizationmember.OrganizationIDEQ(orgID))
	result, err := entcrud.List(ctx, q, query, r.orgListFields, []byte("resourcemanager.org_members.v1:"+orgID))
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, translateEntError(err)
	}
	items, err := r.orgMapper.TryToDTOs(result.Items())
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.OrganizationMember]{}, err
	}
	return corecrud.MapListResult(result, items), nil
}

func (r *membershipRepo) GetOrganizationMember(ctx context.Context, orgID, userID string) (*resourcemanagerv1.OrganizationMember, error) {
	po, err := r.ent.OrganizationMember.Query().
		Where(organizationmember.OrganizationIDEQ(orgID), organizationmember.UserIDEQ(userID)).
		Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.orgMapper.TryToDTO(po)
}

func (r *membershipRepo) AddOrganizationMember(
	ctx context.Context,
	orgID, userID string,
	role resourcemanagerv1.OrganizationRole,
) (*resourcemanagerv1.OrganizationMember, error) {
	roleStr, err := biz.OrgRoleToStorage(role)
	if err != nil {
		return nil, err
	}
	id, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	saved, err := r.ent.OrganizationMember.Create().
		SetID(id).
		SetOrganizationID(orgID).
		SetUserID(userID).
		SetRole(roleStr).
		Save(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.orgMapper.TryToDTO(saved)
}

func (r *membershipRepo) UpdateOrganizationMemberRole(
	ctx context.Context,
	orgID, userID string,
	role resourcemanagerv1.OrganizationRole,
) (*resourcemanagerv1.OrganizationMember, resourcemanagerv1.OrganizationRole, error) {
	roleStr, err := biz.OrgRoleToStorage(role)
	if err != nil {
		return nil, resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, err
	}
	var saved *entmodel.OrganizationMember
	var prevRole resourcemanagerv1.OrganizationRole
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		if _, err := tx.Organization.Query().Where(organization.IDEQ(orgID), entdriver.ForUpdate).Only(ctx); err != nil {
			return translateEntError(err)
		}
		current, err := tx.OrganizationMember.Query().
			Where(organizationmember.OrganizationIDEQ(orgID), organizationmember.UserIDEQ(userID)).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		prevRole, err = biz.OrgRoleFromStorage(current.Role)
		if err != nil {
			return err
		}
		if current.Role == biz.OrgRoleOwner && roleStr != biz.OrgRoleOwner {
			if err := ensureNotLastOwner(ctx, tx, orgID); err != nil {
				return err
			}
		}
		saved, err = tx.OrganizationMember.UpdateOneID(current.ID).
			SetRole(roleStr).
			SetUpdateTime(time.Now()).
			Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, err
	}
	dto, err := r.orgMapper.TryToDTO(saved)
	return dto, prevRole, err
}

func (r *membershipRepo) RemoveOrganizationMember(
	ctx context.Context,
	orgID, userID string,
) (resourcemanagerv1.OrganizationRole, []biz.RemovedProjectBinding, error) {
	humanType := string(security.ActorTypeHuman)
	var prevRole resourcemanagerv1.OrganizationRole
	var removedProjects []biz.RemovedProjectBinding
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		if _, err := tx.Organization.Query().Where(organization.IDEQ(orgID), entdriver.ForUpdate).Only(ctx); err != nil {
			return translateEntError(err)
		}
		current, err := tx.OrganizationMember.Query().
			Where(organizationmember.OrganizationIDEQ(orgID), organizationmember.UserIDEQ(userID)).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		prevRole, err = biz.OrgRoleFromStorage(current.Role)
		if err != nil {
			return err
		}
		if current.Role == biz.OrgRoleOwner {
			if err := ensureNotLastOwner(ctx, tx, orgID); err != nil {
				return err
			}
		}
		projRows, err := tx.ProjectMember.Query().
			Where(
				projectmember.OrganizationIDEQ(orgID),
				projectmember.ActorTypeEQ(humanType),
				projectmember.ActorIDEQ(userID),
			).
			All(ctx)
		if err != nil {
			return translateEntError(err)
		}
		removedProjects = make([]biz.RemovedProjectBinding, 0, len(projRows))
		for _, row := range projRows {
			projRoles, convErr := biz.ProjectRolesFromStorage(row.Roles)
			if convErr != nil {
				return convErr
			}
			removedProjects = append(removedProjects, biz.RemovedProjectBinding{
				ProjectID: row.ProjectID,
				Roles:     projRoles,
			})
		}
		if len(projRows) > 0 {
			if _, err := tx.ProjectMember.Delete().
				Where(
					projectmember.OrganizationIDEQ(orgID),
					projectmember.ActorTypeEQ(humanType),
					projectmember.ActorIDEQ(userID),
				).
				Exec(ctx); err != nil {
				return translateEntError(err)
			}
		}
		return translateEntError(tx.OrganizationMember.DeleteOneID(current.ID).Exec(ctx))
	})
	if err != nil {
		return resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_UNSPECIFIED, nil, err
	}
	return prevRole, removedProjects, nil
}

func (r *membershipRepo) RestoreOrganizationMember(
	ctx context.Context,
	orgID, userID string,
	role resourcemanagerv1.OrganizationRole,
	projects []biz.RemovedProjectBinding,
) error {
	roleStr, err := biz.OrgRoleToStorage(role)
	if err != nil {
		return err
	}
	humanType := string(security.ActorTypeHuman)
	return entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		id, err := corecrud.NewUUIDv7()
		if err != nil {
			return err
		}
		if _, err := tx.OrganizationMember.Create().
			SetID(id).
			SetOrganizationID(orgID).
			SetUserID(userID).
			SetRole(roleStr).
			Save(ctx); err != nil {
			return translateEntError(err)
		}
		for _, p := range projects {
			pRoles, err := biz.ProjectRolesToStorage(p.Roles)
			if err != nil {
				return err
			}
			pid, err := corecrud.NewUUIDv7()
			if err != nil {
				return err
			}
			if _, err := tx.ProjectMember.Create().
				SetID(pid).
				SetOrganizationID(orgID).
				SetProjectID(p.ProjectID).
				SetActorType(humanType).
				SetActorID(userID).
				SetRoles(pRoles).
				Save(ctx); err != nil {
				return translateEntError(err)
			}
		}
		return nil
	})
}

func (r *membershipRepo) ListProjectMembers(
	ctx context.Context,
	projectID string,
	query corecrud.ListQuery,
) (corecrud.ListResult[*resourcemanagerv1.ProjectMember], error) {
	q := r.ent.ProjectMember.Query().Where(projectmember.ProjectIDEQ(projectID))
	result, err := entcrud.List(ctx, q, query, r.projListFields, []byte("resourcemanager.project_members.v2:"+projectID))
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, translateEntError(err)
	}
	items, err := r.projMapper.TryToDTOs(result.Items())
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.ProjectMember]{}, err
	}
	return corecrud.MapListResult(result, items), nil
}

func (r *membershipRepo) AddProjectMember(
	ctx context.Context,
	orgID, projectID string,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
	roles []resourcemanagerv1.ProjectRole,
) (*resourcemanagerv1.ProjectMember, error) {
	actorTypeStr, err := biz.MemberActorTypeToStorage(actorType)
	if err != nil {
		return nil, err
	}
	roleStrs, err := biz.ProjectRolesToStorage(roles)
	if err != nil {
		return nil, err
	}
	id, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	var saved *entmodel.ProjectMember
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		switch actorType {
		case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN:
			org, getErr := tx.Organization.Get(ctx, orgID)
			if getErr != nil {
				return translateEntError(getErr)
			}
			if org.Kind == biz.OrgKindPersonal {
				if org.OwnerUserID == nil || *org.OwnerUserID != actorID {
					return biz.ErrNotOrganizationMember
				}
			} else {
				isOrgMember, existErr := tx.OrganizationMember.Query().
					Where(organizationmember.OrganizationIDEQ(orgID), organizationmember.UserIDEQ(actorID)).
					Exist(ctx)
				if existErr != nil {
					return translateEntError(existErr)
				}
				if !isOrgMember {
					return biz.ErrNotOrganizationMember
				}
			}
		case resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT:
			sa, getErr := tx.ServiceAccount.Get(ctx, actorID)
			if getErr != nil {
				if entmodel.IsNotFound(getErr) {
					return biz.ErrServiceAccountNotFound
				}
				return translateEntError(getErr)
			}
			if sa.OrganizationID != orgID {
				return biz.ErrCrossOrganizationServiceAccount
			}
		}
		saved, err = tx.ProjectMember.Create().
			SetID(id).
			SetOrganizationID(orgID).
			SetProjectID(projectID).
			SetActorType(actorTypeStr).
			SetActorID(actorID).
			SetRoles(roleStrs).
			Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.projMapper.TryToDTO(saved)
}

func (r *membershipRepo) UpdateProjectMemberRoles(
	ctx context.Context,
	projectID string,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
	roles []resourcemanagerv1.ProjectRole,
) (*resourcemanagerv1.ProjectMember, []resourcemanagerv1.ProjectRole, error) {
	actorTypeStr, err := biz.MemberActorTypeToStorage(actorType)
	if err != nil {
		return nil, nil, err
	}
	roleStrs, err := biz.ProjectRolesToStorage(roles)
	if err != nil {
		return nil, nil, err
	}
	var saved *entmodel.ProjectMember
	var prevRoles []resourcemanagerv1.ProjectRole
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.ProjectMember.Query().
			Where(
				projectmember.ProjectIDEQ(projectID),
				projectmember.ActorTypeEQ(actorTypeStr),
				projectmember.ActorIDEQ(actorID),
			).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		prevRoles, err = biz.ProjectRolesFromStorage(current.Roles)
		if err != nil {
			return err
		}
		saved, err = tx.ProjectMember.UpdateOneID(current.ID).
			SetRoles(roleStrs).
			SetUpdateTime(time.Now()).
			Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, nil, err
	}
	dto, err := r.projMapper.TryToDTO(saved)
	return dto, prevRoles, err
}

func (r *membershipRepo) RemoveProjectMember(
	ctx context.Context,
	projectID string,
	actorType resourcemanagerv1.MemberActorType,
	actorID string,
) ([]resourcemanagerv1.ProjectRole, error) {
	actorTypeStr, err := biz.MemberActorTypeToStorage(actorType)
	if err != nil {
		return nil, err
	}
	var prevRoles []resourcemanagerv1.ProjectRole
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.ProjectMember.Query().
			Where(
				projectmember.ProjectIDEQ(projectID),
				projectmember.ActorTypeEQ(actorTypeStr),
				projectmember.ActorIDEQ(actorID),
			).
			Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		prevRoles, err = biz.ProjectRolesFromStorage(current.Roles)
		if err != nil {
			return err
		}
		return translateEntError(tx.ProjectMember.DeleteOneID(current.ID).Exec(ctx))
	})
	if err != nil {
		return nil, err
	}
	return prevRoles, nil
}

func ensureNotLastOwner(ctx context.Context, tx *entmodel.Tx, orgID string) error {
	ownerCount, err := tx.OrganizationMember.Query().
		Where(organizationmember.OrganizationIDEQ(orgID), organizationmember.RoleEQ(biz.OrgRoleOwner)).
		Count(ctx)
	if err != nil {
		return translateEntError(err)
	}
	if ownerCount <= 1 {
		return biz.ErrLastOwnerProtected
	}
	return nil
}
