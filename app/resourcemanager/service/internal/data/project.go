package data

import (
	"context"
	"fmt"
	"time"

	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent/project"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	entgomixin "github.com/Servora-Kit/plateau/infra/entgo/mixin"
)

type projectRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Project]
	mapper     *crudmapper.ResourceMapper[*resourcemanagerv1.Project, entmodel.Project]
	clear      *entcrud.ClearHelper
}

// NewProjectRepo constructs biz.ProjectRepo backed by Ent, ListFields, ResourceMapper, and ClearHelper.
func NewProjectRepo(data *Data) (biz.ProjectRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("resourcemanager project repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Project](
		entcrud.Columns(project.ValidColumn),
		entcrud.Bind(resourcemanagerv1.ProjectFields.ProjectId, project.FieldID).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ProjectFields.Slug, project.FieldSlug).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ProjectFields.DisplayName, project.FieldDisplayName).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ProjectFields.CreateTime, project.FieldCreateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ProjectFields.UpdateTime, project.FieldUpdateTime).Filter().Order(),
		entcrud.Bind(resourcemanagerv1.ProjectFields.DeleteTime, project.FieldDeleteTime).Filter().Order().Nullable(),
		entcrud.DefaultOrder(resourcemanagerv1.ProjectFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](project.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Project ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*resourcemanagerv1.Project, entmodel.Project](
		crudmapper.WithFieldMapping("ID", resourcemanagerv1.ProjectFields.ProjectId),
		crudmapper.WithResourceName(func(po *entmodel.Project) (string, error) {
			return resourcemanagerv1.NewProjectName(po.ID).Format()
		}),
		crudmapper.WithPostToDTOHook(func(po *entmodel.Project, dto *resourcemanagerv1.Project) error {
			dto.Parent = resourcemanagerv1.NewOrganizationName(po.OrganizationID).MustFormat()
			if po.DeleteTime != nil {
				dto.State = resourcemanagerv1.ProjectState_PROJECT_STATE_DELETED
			} else {
				dto.State = resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE
			}
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Project ResourceMapper: %w", err)
	}
	clearHelper, err := entcrud.NewClearHelper()
	if err != nil {
		return nil, fmt.Errorf("build Project ClearHelper: %w", err)
	}
	return &projectRepo{
		ent:        data.ent,
		listFields: listFields,
		mapper:     mapper,
		clear:      clearHelper,
	}, nil
}

func (r *projectRepo) Create(ctx context.Context, orgID string, proj *resourcemanagerv1.Project) (*resourcemanagerv1.Project, error) {
	var saved *entmodel.Project
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		slugTaken, err := tx.Project.Query().
			Where(project.OrganizationIDEQ(orgID), project.SlugEQ(proj.GetSlug())).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if slugTaken {
			return biz.ErrSlugAlreadyExists
		}
		builder := tx.Project.Create().
			SetID(proj.GetProjectId()).
			SetOrganizationID(orgID).
			SetSlug(proj.GetSlug()).
			SetDisplayName(proj.GetDisplayName()).
			SetEtag(proj.GetEtag())
		if proj.Description != nil {
			builder.SetDescription(proj.GetDescription())
		}
		saved, err = builder.Save(ctx)
		return translateEntError(err)
	})
	if err != nil {
		return nil, err
	}
	return r.mapper.TryToDTO(saved)
}

func (r *projectRepo) HardDelete(ctx context.Context, projectID string) error {
	skipCtx := entgomixin.SkipSoftDelete(ctx)
	return translateEntError(r.ent.Project.DeleteOneID(projectID).Exec(skipCtx))
}

func (r *projectRepo) HasAnyInOrganization(ctx context.Context, orgID string, projectIDs []string, includeDeleted bool) (bool, error) {
	if len(projectIDs) == 0 {
		return false, nil
	}
	queryCtx := ctx
	if includeDeleted {
		queryCtx = entgomixin.SkipSoftDelete(ctx)
	}
	exists, err := r.ent.Project.Query().
		Where(project.OrganizationIDEQ(orgID), project.IDIn(projectIDs...)).
		Exist(queryCtx)
	if err != nil {
		return false, translateEntError(err)
	}
	return exists, nil
}

func (r *projectRepo) Get(ctx context.Context, projectID string, includeDeleted bool) (*resourcemanagerv1.Project, error) {
	queryCtx := ctx
	if includeDeleted {
		queryCtx = entgomixin.SkipSoftDelete(ctx)
	}
	po, err := r.ent.Project.Get(queryCtx, projectID)
	if err != nil {
		return nil, translateEntError(err)
	}
	return r.mapper.TryToDTO(po)
}

func (r *projectRepo) ListByOrganization(
	ctx context.Context,
	orgID string,
	query corecrud.ListQuery,
	allowedIDs, deletedAllowedIDs []string,
	showDeleted bool,
) (corecrud.ListResult[*resourcemanagerv1.Project], error) {
	listCtx := ctx
	scope := []byte("resourcemanager.projects.v1:" + orgID + ":active")
	q := r.ent.Project.Query().Where(project.OrganizationIDEQ(orgID))
	if showDeleted {
		listCtx = entgomixin.SkipSoftDelete(ctx)
		scope = []byte("resourcemanager.projects.v1:" + orgID + ":all")
		if allowedIDs != nil || deletedAllowedIDs != nil {
			q = q.Where(project.Or(
				project.And(project.DeleteTimeIsNil(), project.IDIn(allowedIDs...)),
				project.And(project.DeleteTimeNotNil(), project.IDIn(deletedAllowedIDs...)),
			))
		}
	} else if allowedIDs != nil {
		q = q.Where(project.IDIn(allowedIDs...))
	}

	result, err := entcrud.List(listCtx, q, query, r.listFields, scope)
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, translateEntError(err)
	}
	items, err := r.mapper.TryToDTOs(result.Items())
	if err != nil {
		return corecrud.ListResult[*resourcemanagerv1.Project]{}, err
	}
	return corecrud.MapListResult(result, items), nil
}

func (r *projectRepo) Update(
	ctx context.Context,
	projectID string,
	prepared corecrud.PreparedUpdate[*resourcemanagerv1.Project],
	newEtag string,
) (*resourcemanagerv1.Project, error) {
	res := prepared.Resource()
	var saved *entmodel.Project
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Project.Query().Where(project.IDEQ(projectID), entdriver.ForUpdate).Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if expected := prepared.Etag(); expected != "" && current.Etag != expected {
			return biz.ErrEtagMismatch
		}
		if prepared.Has(resourcemanagerv1.ProjectUpdateFields.Slug) && res.GetSlug() != current.Slug {
			slugTaken, err := tx.Project.Query().
				Where(
					project.OrganizationIDEQ(current.OrganizationID),
					project.SlugEQ(res.GetSlug()),
					project.IDNEQ(projectID),
				).
				Exist(ctx)
			if err != nil {
				return translateEntError(err)
			}
			if slugTaken {
				return biz.ErrSlugAlreadyExists
			}
		}
		upd := tx.Project.UpdateOneID(projectID).
			Where(project.DeleteTimeIsNil()).
			SetEtag(newEtag).
			SetUpdateTime(time.Now())
		if err := r.clear.Apply(res, prepared.WriteMask(), upd.Mutation()); err != nil {
			return err
		}
		if prepared.Has(resourcemanagerv1.ProjectUpdateFields.DisplayName) && res.DisplayName != nil {
			upd.SetDisplayName(res.GetDisplayName())
		}
		if prepared.Has(resourcemanagerv1.ProjectUpdateFields.Slug) && res.Slug != nil {
			upd.SetSlug(res.GetSlug())
		}
		if prepared.Has(resourcemanagerv1.ProjectUpdateFields.Description) && res.Description != nil {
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

func (r *projectRepo) SoftDelete(ctx context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error) {
	var saved *entmodel.Project
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Project.Query().Where(project.IDEQ(projectID), entdriver.ForUpdate).Only(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		now := time.Now()
		saved, err = tx.Project.UpdateOneID(projectID).
			Where(project.DeleteTimeIsNil()).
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

func (r *projectRepo) Undelete(ctx context.Context, projectID, expectedEtag, newEtag string) (*resourcemanagerv1.Project, error) {
	skipCtx := entgomixin.SkipSoftDelete(ctx)
	var saved *entmodel.Project
	err := entdriver.InTx(skipCtx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Project.Query().Where(project.IDEQ(projectID), entdriver.ForUpdate).Only(skipCtx)
		if err != nil {
			return translateEntError(err)
		}
		if current.DeleteTime == nil {
			return biz.ErrInvalidState
		}
		if expectedEtag != "" && current.Etag != expectedEtag {
			return biz.ErrEtagMismatch
		}
		slugTaken, err := tx.Project.Query().
			Where(
				project.OrganizationIDEQ(current.OrganizationID),
				project.SlugEQ(current.Slug),
				project.IDNEQ(projectID),
			).
			Exist(ctx)
		if err != nil {
			return translateEntError(err)
		}
		if slugTaken {
			return biz.ErrSlugAlreadyExists
		}
		saved, err = tx.Project.UpdateOneID(projectID).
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
