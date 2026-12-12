package data

import (
	"context"
	"fmt"
	"time"

	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	entmodel "github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/organization"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/organizationmember"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/project"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entdriver "github.com/Servora-Kit/servora/infra/entgo"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
	entgomixin "github.com/Servora-Kit/servora/infra/entgo/mixin"
)

var (
	listOrgsActiveScope = []byte("resourcemanager.organizations.v1:active")
	listOrgsAllScope    = []byte("resourcemanager.organizations.v1:all")
)

type organizationRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Organization]
	mapper     *crudmapper.ResourceMapper[*resourcemanagerv1.Organization, entmodel.Organization]
	clear      *entcrud.ClearHelper
}

// NewOrganizationRepo constructs biz.OrganizationRepo backed by Ent, ListFields, ResourceMapper, and ClearHelper.
func NewOrganizationRepo(data *Data) (biz.OrganizationRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("resourcemanager organization repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Organization](
		entcrud.Columns(organization.ValidColumn),
		entcrud.Bind(resourcemanagerv1.OrganizationFields.OrganizationId, organization.FieldID).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.OrganizationFields.Slug, organization.FieldSlug).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.OrganizationFields.DisplayName, organization.FieldDisplayName).Filter().Order(),
		entcrud.WithEnum(
			entcrud.Bind(resourcemanagerv1.OrganizationFields.Kind, organization.FieldKind).Filter().Order(),
			biz.OrgKindToStorage,
			biz.OrgKindFromStorage,
		),
		entcrud.WithEnum(
			entcrud.Bind(resourcemanagerv1.OrganizationFields.State, organization.FieldState).Filter().Order(),
			biz.OrgStateToStorage,
			biz.OrgStateFromStorage,
		),
		entcrud.Bind(resourcemanagerv1.OrganizationFields.CreateTime, organization.FieldCreateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.OrganizationFields.UpdateTime, organization.FieldUpdateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.OrganizationFields.DeleteTime, organization.FieldDeleteTime).Filter().Order().Nullable(),
		entcrud.DefaultOrder(resourcemanagerv1.OrganizationFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](organization.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Organization ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*resourcemanagerv1.Organization, entmodel.Organization](
		crudmapper.WithEnum(biz.OrgKindFromStorage),
		crudmapper.WithEnum(biz.OrgStateFromStorage),
		crudmapper.WithFieldMapping("ID", resourcemanagerv1.OrganizationFields.OrganizationId),
		crudmapper.WithResourceName(func(po *entmodel.Organization) (string, error) {
			return resourcemanagerv1.NewOrganizationName(po.ID).Format()
		}),
		crudmapper.WithPostToDTOHook(func(po *entmodel.Organization, dto *resourcemanagerv1.Organization) error {
			if po.DeleteTime != nil {
				dto.State = resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_DELETED
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Organization ResourceMapper: %w", err)
	}
	clearHelper, err := entcrud.NewClearHelper()
	if err != nil {
		return nil, fmt.Errorf("build Organization ClearHelper: %w", err)
	}
	return &organizationRepo{
		ent:        data.ent,
		listFields: listFields,
		mapper:     mapper,
		clear:      clearHelper,
	}, nil
}

func (r *organizationRepo) CreateWithOwner(ctx context.Context, org *resourcemanagerv1.Organization, ownerUserID string) (*resourcemanagerv1.Organization, error) {
	kindStr, err := biz.OrgKindToStorage(org.GetKind())
	if err != nil {
		return nil, err
	}
	memberID, err := corecrud.NewUUIDv7()
	if err != nil {
		return nil, err
	}
	var saved *entmodel.Organization
	err = entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		slugTaken, err := tx.Organization.Query().Where(organization.SlugEQ(org.GetSlug())).Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if slugTaken {
			return biz.ErrSlugAlreadyExists
		}
		builder := tx.Organization.Create().
			SetID(org.GetOrganizationId()).
			SetSlug(org.GetSlug()).
			SetDisplayName(org.GetDisplayName()).
			SetKind(kindStr).
			SetState(biz.OrgStateActive).
			SetEtag(org.GetEtag())
		if org.Description != nil {
			builder.SetDescription(org.GetDescription())
		}
		if org.GetKind() == resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL {
			builder.SetOwnerUserID(ownerUserID)
		}
		saved, err = builder.Save(ctx)
		if err != nil {
			return translateEntError(err)
		}
		_, err = tx.OrganizationMember.Create().
			SetID(memberID).
			SetOrganizationID(saved.ID).
			SetUserID(ownerUserID).
			SetRole(biz.OrgRoleOwner).
			Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *organizationRepo) HardDeleteWithMembers(ctx context.Context, orgID string) error {
	skipCtx := entgomixin.SkipSoftDelete(ctx)
	return entdriver.InTx(skipCtx, r.ent.Tx, func(tx *entmodel.Tx) error {
		if _, err := tx.OrganizationMember.Delete().Where(organizationmember.OrganizationIDEQ(orgID)).Exec(skipCtx); err != nil {
			return translateEntError(err)
		}
		return translateEntError(tx.Organization.DeleteOneID(orgID).Exec(skipCtx))
	})
}

func (r *organizationRepo) Get(ctx context.Context, orgID string, includeDeleted bool) (*resourcemanagerv1.Organization, error) {
	queryCtx := ctx
	if includeDeleted {
		queryCtx = entgomixin.SkipSoftDelete(ctx)
	}
	po, err := r.ent.Organization.Get(queryCtx, orgID)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTO(po)
}

func (r *organizationRepo) GetPersonalByOwner(ctx context.Context, ownerUserID string) (*resourcemanagerv1.Organization, error) {
	po, err := r.ent.Organization.Query().
		Where(
			organization.OwnerUserIDEQ(ownerUserID),
			organization.KindEQ(biz.OrgKindPersonal),
		).
		Only(ctx)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTO(po)
}

func (r *organizationRepo) List(
	ctx context.Context,
	query corecrud.ListQuery,
	allowedIDs, deletedAllowedIDs []string,
	showDeleted bool,
) (corecrud.ListResult[*resourcemanagerv1.Organization], error) {
	listCtx := ctx
	scope := listOrgsActiveScope
	q := r.ent.Organization.Query()
	if showDeleted {
		listCtx = entgomixin.SkipSoftDelete(ctx)
		scope = listOrgsAllScope
		if allowedIDs != nil || deletedAllowedIDs != nil {
			q = q.Where(organization.Or(
				organization.And(organization.DeleteTimeIsNil(), organization.IDIn(allowedIDs...)),
				organization.And(organization.DeleteTimeNotNil(), organization.IDIn(deletedAllowedIDs...)),
			))
		}
	} else if allowedIDs != nil {
		q = q.Where(organization.IDIn(allowedIDs...))
	}

	result, err := entcrud.List(listCtx, q, query, r.listFields, scope)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Organization]{}, translateEntError(err)
	}
	items, err := r.mapper.TryToDTOs(result.Items())
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Organization]{}, err
	}
	return corecrud.MapListResult(result, items), nil
}

func (r *organizationRepo) Update(
	ctx context.Context,
	orgID string,
	prepared corecrud.PreparedUpdate[*resourcemanagerv1.Organization],
	newEtag string,
) (*resourcemanagerv1.Organization, error) {
	res := prepared.Resource()
	var saved *entmodel.Organization
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Organization.Query().Where(organization.IDEQ(orgID), entdriver.ForUpdate).Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if current.State == biz.OrgStateFrozen {
			return biz.ErrOrganizationFrozen
		}
		if expected := prepared.Etag(); expected != "" && current.Etag != expected {
			return biz.ErrEtagMismatch
		}
		if prepared.Has(resourcemanagerv1.OrganizationUpdateFields.Slug) && res.GetSlug() != current.Slug {
			slugTaken, err := tx.Organization.Query().
				Where(organization.SlugEQ(res.GetSlug()), organization.IDNEQ(orgID)).
				Exist(ctx)
			if err != nil {
				return translateEntError(err)
			}
			if slugTaken {
				return biz.ErrSlugAlreadyExists
			}
		}
		upd := tx.Organization.UpdateOneID(orgID).
			Where(organization.DeleteTimeIsNil()).
			SetEtag(newEtag).
			SetUpdateTime(time.Now())
		if err := r.clear.Apply(res, prepared.WriteMask(), upd.Mutation()); err != nil {
			return err
		}
		if prepared.Has(resourcemanagerv1.OrganizationUpdateFields.DisplayName) && res.DisplayName != nil {
			upd.SetDisplayName(res.GetDisplayName())
		}
		if prepared.Has(resourcemanagerv1.OrganizationUpdateFields.Slug) && res.Slug != nil {
			upd.SetSlug(res.GetSlug())
		}
		if prepared.Has(resourcemanagerv1.OrganizationUpdateFields.Description) && res.Description != nil {
			upd.SetDescription(res.GetDescription())
		}
		saved, err = upd.Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *organizationRepo) SoftDelete(ctx context.Context, orgID, expectedEtag, newEtag string) (*resourcemanagerv1.Organization, error) {
	var saved *entmodel.Organization
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Organization.Query().Where(organization.IDEQ(orgID), entdriver.ForUpdate).Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if current.Kind == biz.OrgKindPersonal {
			return biz.ErrPersonalImmutable
		}
		if current.State == biz.OrgStateFrozen {
			return biz.ErrOrganizationFrozen
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		hasProjects, err := tx.Project.Query().Where(project.OrganizationIDEQ(orgID)).Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if hasProjects {
			return biz.ErrHasActiveProjects
		}
		now := time.Now()
		saved, err = tx.Organization.UpdateOneID(orgID).
			Where(organization.DeleteTimeIsNil()).
			SetDeleteTime(now).
			SetUpdateTime(now).
			SetEtag(newEtag).
			Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *organizationRepo) Undelete(ctx context.Context, orgID, expectedEtag, newEtag string) (*resourcemanagerv1.Organization, error) {
	skipCtx := entgomixin.SkipSoftDelete(ctx)
	var saved *entmodel.Organization
	err := entdriver.InTx(skipCtx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Organization.Query().Where(organization.IDEQ(orgID), entdriver.ForUpdate).Only(skipCtx)
		if err != nil {
			return translateEntError(err)
		}
		if current.DeleteTime == nil {
			return biz.ErrInvalidState
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		// Check active slug conflict using non-skipped ctx.
		slugTaken, err := tx.Organization.Query().
			Where(organization.SlugEQ(current.Slug), organization.IDNEQ(orgID)).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if slugTaken {
			return biz.ErrSlugAlreadyExists
		}
		saved, err = tx.Organization.UpdateOneID(orgID).
			ClearDeleteTime().
			SetUpdateTime(time.Now()).
			SetEtag(newEtag).
			Save(skipCtx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *organizationRepo) SetFrozen(ctx context.Context, orgID string, frozen bool, reason, expectedEtag, newEtag string) (*resourcemanagerv1.Organization, string, error) {
	var (
		saved      *entmodel.Organization
		prevReason string
	)
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Organization.Query().Where(organization.IDEQ(orgID), entdriver.ForUpdate).Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		if current.FreezeReason != nil {
			prevReason = *current.FreezeReason
		}
		upd := tx.Organization.UpdateOneID(orgID).
			Where(organization.DeleteTimeIsNil()).
			SetEtag(newEtag).
			SetUpdateTime(time.Now())
		if frozen {
			if current.State != biz.OrgStateActive {
				return biz.ErrInvalidState
			}
			upd.SetState(biz.OrgStateFrozen)
			if reason != "" {
				upd.SetFreezeReason(reason)
			} else {
				upd.ClearFreezeReason()
			}
		} else {
			if current.State != biz.OrgStateFrozen {
				return biz.ErrInvalidState
			}
			upd.SetState(biz.OrgStateActive).ClearFreezeReason()
		}
		saved, err = upd.Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, "", err
	}
	dto, err := r.mapper.TryToDTO(saved)
	if err != nil {
		return nil, "", err
	}
	return dto, prevReason, nil
}
