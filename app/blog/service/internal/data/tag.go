package data

import (
	"context"
	"errors"
	"fmt"

	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/posttag"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/tag"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
)

func publishedCountsByTag(ctx context.Context, client *entmodel.Client) (map[string]int64, error) {
	pubIDs, err := client.Post.Query().
		Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
		IDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(pubIDs) == 0 {
		return nil, nil
	}
	links, err := client.PostTag.Query().
		Where(posttag.PostIDIn(pubIDs...)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(links))
	for _, l := range links {
		counts[l.TagID]++
	}
	return counts, nil
}

var listTagsScope = []byte("blog.tags.v1")

type tagRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Tag]
	mapper     *crudmapper.ResourceMapper[*blogtagv1.Tag, entmodel.Tag]
}

func newTagResourceMapper() (*crudmapper.ResourceMapper[*blogtagv1.Tag, entmodel.Tag], error) {
	return crudmapper.NewResourceMapper[*blogtagv1.Tag, entmodel.Tag](
		crudmapper.WithFieldMapping("ID", blogtagv1.TagFields.TagId),
		crudmapper.WithResourceName(func(po *entmodel.Tag) (string, error) {
			return blogtagv1.NewTagName(po.ID).Format()
		}),
	)
}

// NewTagRepo constructs biz.TagRepo backed by ListFields and ResourceMapper.
func NewTagRepo(data *Data) (biz.TagRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog tag repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Tag](
		entcrud.Columns(tag.ValidColumn),
		entcrud.Bind(blogtagv1.TagFields.TagId, tag.FieldID).Filter().Order(),
		entcrud.Bind(blogtagv1.TagFields.Slug, tag.FieldSlug).Filter().Order(),
		entcrud.Bind(blogtagv1.TagFields.DisplayName, tag.FieldDisplayName).Filter().Order(),
		entcrud.Bind(blogtagv1.TagFields.CreateTime, tag.FieldCreateTime).Filter().Order(),
		entcrud.Bind(blogtagv1.TagFields.UpdateTime, tag.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(blogtagv1.TagFields.DisplayName, corecrud.OrderAscending),
		entcrud.CursorKey[string](tag.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Tag ListFields: %w", err)
	}
	mapper, err := newTagResourceMapper()
	if err != nil {
		return nil, fmt.Errorf("build Tag ResourceMapper: %w", err)
	}
	return &tagRepo{ent: data.ent, listFields: listFields, mapper: mapper}, nil
}

func (r *tagRepo) projectTags(rows []*entmodel.Tag, counts map[string]int64) []*blogtagv1.Tag {
	items := r.mapper.ToDTOs(rows)
	for i, dto := range items {
		dto.PostCount = counts[rows[i].ID]
	}
	return items
}

func (r *tagRepo) CreateTag(ctx context.Context, id, slug, displayName, etag string) (*blogtagv1.Tag, error) {
	saved, err := r.ent.Tag.Create().
		SetID(id).
		SetSlug(slug).
		SetDisplayName(displayName).
		SetEtag(etag).
		Save(ctx)
	if err != nil {
		if entmodel.IsConstraintError(err) {
			return nil, errors.Join(biz.ErrSlugAlreadyExists, err)
		}
		return nil, fmt.Errorf("create tag: %w", err)
	}
	return r.mapper.ToDTO(saved), nil
}

func (r *tagRepo) GetTag(ctx context.Context, id string) (*blogtagv1.Tag, error) {
	row, err := r.ent.Tag.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrTagNotFound, err)
		}
		return nil, err
	}
	counts, err := publishedCountsByTag(ctx, r.ent)
	if err != nil {
		return nil, err
	}
	dto := r.mapper.ToDTO(row)
	dto.PostCount = counts[id]
	return dto, nil
}

func (r *tagRepo) ListTags(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogtagv1.Tag], error) {
	result, err := entcrud.List(ctx, r.ent.Tag.Query(), query, r.listFields, listTagsScope)
	if err != nil {
		return corecrud.ListResult[*blogtagv1.Tag]{}, err
	}
	counts, err := publishedCountsByTag(ctx, r.ent)
	if err != nil {
		return corecrud.ListResult[*blogtagv1.Tag]{}, err
	}
	items := r.projectTags(result.Items(), counts)
	return corecrud.NewListResult(query, items, result.NextPageToken(), result.TotalSizePtr())
}

func (r *tagRepo) UpdateTag(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*blogtagv1.Tag], slugOverride, newETag string) (*blogtagv1.Tag, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag
	var updated *entmodel.Tag
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Tag.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrTagNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		builder := tx.Tag.UpdateOneID(id).SetEtag(newETag)
		for _, path := range mask.GetPaths() {
			switch path {
			case blogtagv1.TagFields.Slug.String():
				if slugOverride != "" {
					builder.SetSlug(slugOverride)
				}
			case blogtagv1.TagFields.DisplayName.String():
				if res.DisplayName != nil {
					builder.SetDisplayName(res.GetDisplayName())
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
	counts, err := publishedCountsByTag(ctx, r.ent)
	if err != nil {
		return nil, err
	}
	dto := r.mapper.ToDTO(updated)
	dto.PostCount = counts[id]
	return dto, nil
}

func (r *tagRepo) DeleteTag(ctx context.Context, id, expectedETag string) error {
	return entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Tag.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrTagNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		if _, err := tx.PostTag.Delete().Where(posttag.TagIDEQ(id)).Exec(ctx); err != nil {
			return err
		}
		return tx.Tag.DeleteOneID(id).Exec(ctx)
	})
}

func (r *tagRepo) ListPublicTags(ctx context.Context) ([]*blogtagv1.Tag, error) {
	rows, err := r.ent.Tag.Query().Order(entmodel.Asc(tag.FieldDisplayName)).All(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := publishedCountsByTag(ctx, r.ent)
	if err != nil {
		return nil, err
	}
	return r.projectTags(rows, counts), nil
}
