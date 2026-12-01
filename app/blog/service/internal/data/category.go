package data

import (
	"context"
	"errors"
	"fmt"

	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/category"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
)

func publishedCountsByCategory(ctx context.Context, client *entmodel.Client) (map[string]int64, error) {
	rows, err := client.Post.Query().
		Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil(), post.CategoryIDNotNil()).
		Select(post.FieldCategoryID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		if r.CategoryID != nil {
			counts[*r.CategoryID]++
		}
	}
	return counts, nil
}

var listCategoriesScope = []byte("blog.categories.v1")

type categoryRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Category]
	mapper     *crudmapper.ResourceMapper[*blogcategoryv1.Category, entmodel.Category]
	clear      *entcrud.ClearHelper[*entmodel.CategoryMutation]
}

func newCategoryResourceMapper() (*crudmapper.ResourceMapper[*blogcategoryv1.Category, entmodel.Category], error) {
	return crudmapper.NewResourceMapper[*blogcategoryv1.Category, entmodel.Category](
		crudmapper.WithFieldMapping("ID", blogcategoryv1.CategoryFields.CategoryId),
		crudmapper.WithResourceName(func(po *entmodel.Category) (string, error) {
			return blogcategoryv1.NewCategoryName(po.ID).Format()
		}),
	)
}

// NewCategoryRepo constructs biz.CategoryRepo backed by ListFields, ResourceMapper, and ClearHelper.
func NewCategoryRepo(data *Data) (biz.CategoryRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog category repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Category](
		entcrud.Columns(category.ValidColumn),
		entcrud.Bind(blogcategoryv1.CategoryFields.CategoryId, category.FieldID).Filter().Order(),
		entcrud.Bind(blogcategoryv1.CategoryFields.Slug, category.FieldSlug).Filter().Order(),
		entcrud.Bind(blogcategoryv1.CategoryFields.DisplayName, category.FieldDisplayName).Filter().Order(),
		entcrud.Bind(blogcategoryv1.CategoryFields.SortOrder, category.FieldSortOrder).Filter().Order(),
		entcrud.Bind(blogcategoryv1.CategoryFields.CreateTime, category.FieldCreateTime).Filter().Order(),
		entcrud.Bind(blogcategoryv1.CategoryFields.UpdateTime, category.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(blogcategoryv1.CategoryFields.SortOrder, corecrud.OrderAscending),
		entcrud.CursorKey[string](category.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Category ListFields: %w", err)
	}
	mapper, err := newCategoryResourceMapper()
	if err != nil {
		return nil, fmt.Errorf("build Category ResourceMapper: %w", err)
	}
	clear, err := entcrud.NewClearHelper(
		entcrud.ClearToValue[*entmodel.CategoryMutation](blogcategoryv1.CategoryFields.SortOrder, func(m *entmodel.CategoryMutation) error {
			m.SetSortOrder(0)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Category ClearHelper: %w", err)
	}
	return &categoryRepo{
		ent:        data.ent,
		listFields: listFields,
		mapper:     mapper,
		clear:      clear,
	}, nil
}

func (r *categoryRepo) projectCategories(rows []*entmodel.Category, counts map[string]int64) []*blogcategoryv1.Category {
	items := r.mapper.ToDTOs(rows)
	for i, dto := range items {
		dto.PostCount = counts[rows[i].ID]
	}
	return items
}

func (r *categoryRepo) CreateCategory(ctx context.Context, id, slug, displayName string, description *string, sortOrder int32, etag string) (*blogcategoryv1.Category, error) {
	builder := r.ent.Category.Create().
		SetID(id).
		SetSlug(slug).
		SetDisplayName(displayName).
		SetSortOrder(sortOrder).
		SetNillableDescription(description).
		SetEtag(etag)
	saved, err := builder.Save(ctx)
	if err != nil {
		if entmodel.IsConstraintError(err) {
			return nil, errors.Join(biz.ErrSlugAlreadyExists, err)
		}
		return nil, fmt.Errorf("create category: %w", err)
	}
	return r.mapper.ToDTO(saved), nil
}

func (r *categoryRepo) GetCategory(ctx context.Context, id string) (*blogcategoryv1.Category, error) {
	row, err := r.ent.Category.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrCategoryNotFound, err)
		}
		return nil, err
	}
	count, err := r.ent.Post.Query().Where(post.CategoryIDEQ(id), post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).Count(ctx)
	if err != nil {
		return nil, err
	}
	dto := r.mapper.ToDTO(row)
	dto.PostCount = int64(count)
	return dto, nil
}

func (r *categoryRepo) ListCategories(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogcategoryv1.Category], error) {
	result, err := entcrud.List(ctx, r.ent.Category.Query(), query, r.listFields, listCategoriesScope)
	if err != nil {
		return corecrud.ListResult[*blogcategoryv1.Category]{}, err
	}
	counts, err := publishedCountsByCategory(ctx, r.ent)
	if err != nil {
		return corecrud.ListResult[*blogcategoryv1.Category]{}, err
	}
	items := r.projectCategories(result.Items(), counts)
	return corecrud.NewListResult(query, items, result.NextPageToken(), result.TotalSizePtr())
}

func (r *categoryRepo) UpdateCategory(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*blogcategoryv1.Category], slugOverride, newETag string) (*blogcategoryv1.Category, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag
	var updated *entmodel.Category
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Category.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrCategoryNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		builder := tx.Category.UpdateOneID(id).SetEtag(newETag)
		if err := r.clear.Apply(res, mask, builder.Mutation()); err != nil {
			return err
		}
		for _, path := range mask.GetPaths() {
			switch path {
			case blogcategoryv1.CategoryFields.Slug.String():
				if slugOverride != "" {
					builder.SetSlug(slugOverride)
				}
			case blogcategoryv1.CategoryFields.DisplayName.String():
				if res.DisplayName != nil {
					builder.SetDisplayName(res.GetDisplayName())
				}
			case blogcategoryv1.CategoryFields.Description.String():
				if res.Description != nil {
					builder.SetDescription(res.GetDescription())
				}
			case blogcategoryv1.CategoryFields.SortOrder.String():
				if res.SortOrder != nil {
					builder.SetSortOrder(res.GetSortOrder())
				}
			}
		}
		saved, err := builder.Save(ctx)
		if err != nil {
			if entmodel.IsConstraintError(err) {
				return errors.Join(biz.ErrSlugAlreadyExists, err)
			}
			return err
		}
		updated = saved
		return nil
	})
	if err != nil {
		return nil, err
	}
	count, err := r.ent.Post.Query().Where(post.CategoryIDEQ(id), post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).Count(ctx)
	if err != nil {
		return nil, err
	}
	dto := r.mapper.ToDTO(updated)
	dto.PostCount = int64(count)
	return dto, nil
}

func (r *categoryRepo) DeleteCategory(ctx context.Context, id, expectedETag string) error {
	return entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Category.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrCategoryNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		inUse, err := tx.Post.Query().Where(post.CategoryIDEQ(id), post.DeleteTimeIsNil()).Exist(ctx)
		if err != nil {
			return err
		}
		if inUse {
			return biz.ErrCategoryInUse
		}
		return tx.Category.DeleteOneID(id).Exec(ctx)
	})
}

func (r *categoryRepo) ListPublicCategories(ctx context.Context) ([]*blogcategoryv1.Category, error) {
	rows, err := r.ent.Category.Query().Order(entmodel.Asc(category.FieldSortOrder), entmodel.Asc(category.FieldCreateTime)).All(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := publishedCountsByCategory(ctx, r.ent)
	if err != nil {
		return nil, err
	}
	return r.projectCategories(rows, counts), nil
}
