package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	blogpagev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/page/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/page"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
)

var listPagesScope = []byte("blog.pages.v1")

type pageRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Page]
	mapper     *crudmapper.ResourceMapper[*blogpagev1.Page, entmodel.Page]
	clear      *entcrud.ClearHelper[*entmodel.PageMutation]
}

// NewPageRepo constructs biz.PageRepo backed by ListFields, ResourceMapper, and ClearHelper.
func NewPageRepo(data *Data) (biz.PageRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog page repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Page](
		entcrud.Columns(page.ValidColumn),
		entcrud.Bind(blogpagev1.PageFields.PageId, page.FieldID).Filter().Order(),
		entcrud.Bind(blogpagev1.PageFields.Slug, page.FieldSlug).Filter().Order(),
		entcrud.Bind(blogpagev1.PageFields.Title, page.FieldTitle).Filter().Order(),
		entcrud.Bind(blogpagev1.PageFields.ShowInNav, page.FieldShowInNav).Filter().Order(),
		entcrud.Bind(blogpagev1.PageFields.SortOrder, page.FieldSortOrder).Filter().Order(),
		entcrud.Bind(blogpagev1.PageFields.Status, page.FieldStatus).Filter().Order().
			WithQueryConverter(pageStatusQueryConverter).
			WithCursorConverter(pageStatusCursorConverter),
		entcrud.Bind(blogpagev1.PageFields.PublishTime, page.FieldPublishTime).Filter().Order().Nullable(),
		entcrud.Bind(blogpagev1.PageFields.CreateTime, page.FieldCreateTime).Filter().Order(),
		entcrud.Bind(blogpagev1.PageFields.UpdateTime, page.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(blogpagev1.PageFields.SortOrder, corecrud.OrderAscending),
		entcrud.CursorKey[string](page.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Page ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*blogpagev1.Page, entmodel.Page](
		crudmapper.WithConverters(crudmapper.TypeConverter{
			SrcType: "",
			DstType: (*blogpagev1.PageStatus)(nil),
			Fn: func(source any) (any, error) {
				s, ok := source.(string)
				if !ok {
					return nil, fmt.Errorf("page status source is %T", source)
				}
				st := biz.PageStatusToProto(s)
				return &st, nil
			},
		}),
		crudmapper.WithFieldMapping("ID", blogpagev1.PageFields.PageId),
		crudmapper.WithFieldMapping("CoverURI", blogpagev1.PageFields.CoverUri),
		crudmapper.WithResourceName(func(po *entmodel.Page) (string, error) {
			return blogpagev1.NewPageName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Page ResourceMapper: %w", err)
	}
	clearHelper, err := entcrud.NewClearHelper(
		entcrud.RenameClear[*entmodel.PageMutation](blogpagev1.PageFields.CoverUri, page.FieldCoverURI),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.Summary, func(m *entmodel.PageMutation) error {
			m.SetSummary("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.Icon, func(m *entmodel.PageMutation) error {
			m.SetIcon("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.ContentMarkdown, func(m *entmodel.PageMutation) error {
			m.SetContentMarkdown("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.ShowInNav, func(m *entmodel.PageMutation) error {
			m.SetShowInNav(false)
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.AllowComment, func(m *entmodel.PageMutation) error {
			m.SetAllowComment(true)
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.SortOrder, func(m *entmodel.PageMutation) error {
			m.SetSortOrder(0)
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PageMutation](blogpagev1.PageFields.Status, func(m *entmodel.PageMutation) error {
			m.SetStatus(biz.PageStatusDraft)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Page ClearHelper: %w", err)
	}
	return &pageRepo{
		ent:        data.ent,
		listFields: listFields,
		mapper:     mapper,
		clear:      clearHelper,
	}, nil
}

func pageStatusQueryConverter(value corecrud.FilterValue) (any, error) {
	num, ok := value.EnumNumber()
	if !ok {
		return nil, fmt.Errorf("status filter requires PageStatus enum")
	}
	stored, valid := biz.PageStatusFromProto(blogpagev1.PageStatus(num))
	if !valid {
		return nil, fmt.Errorf("unsupported PageStatus filter %v", blogpagev1.PageStatus(num))
	}
	return stored, nil
}

func pageStatusCursorConverter(raw any) (any, error) {
	s, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("page status cursor is %T, want string", raw)
	}
	protoStatus := biz.PageStatusToProto(s)
	if protoStatus == blogpagev1.PageStatus_PAGE_STATUS_UNSPECIFIED {
		return nil, fmt.Errorf("unknown stored page status %q", s)
	}
	return int32(protoStatus), nil
}

func (r *pageRepo) CreatePage(ctx context.Context, params biz.PageCreateParams) (*blogpagev1.Page, error) {
	builder := r.ent.Page.Create().
		SetID(params.ID).
		SetSlug(params.Slug).
		SetTitle(params.Title).
		SetSummary(params.Meta.Summary).
		SetIcon(params.Icon).
		SetContentMarkdown(params.ContentMarkdown).
		SetPlainContent(params.Meta.PlainContent).
		SetWordCount(params.Meta.WordCount).
		SetReadingTimeMinutes(params.Meta.ReadingTimeMinutes).
		SetShowInNav(params.ShowInNav).
		SetAllowComment(params.AllowComment).
		SetSortOrder(params.SortOrder).
		SetStatus(params.Status).
		SetEtag(params.ETag)
	if params.CoverURI != nil && *params.CoverURI != "" {
		builder.SetCoverURI(*params.CoverURI)
	}
	if params.Status == biz.PageStatusPublished {
		builder.SetPublishTime(time.Now())
	}
	saved, err := builder.Save(ctx)
	if err != nil {
		if entmodel.IsConstraintError(err) {
			return nil, errors.Join(biz.ErrSlugAlreadyExists, err)
		}
		return nil, fmt.Errorf("create page: %w", err)
	}
	return r.mapper.ToDTO(saved), nil
}

func (r *pageRepo) GetPage(ctx context.Context, id string) (*blogpagev1.Page, error) {
	row, err := r.ent.Page.Get(ctx, id)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, errors.Join(biz.ErrNotFound, err)
		}
		return nil, err
	}
	return r.mapper.ToDTO(row), nil
}

func (r *pageRepo) ListPages(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogpagev1.Page], error) {
	result, err := entcrud.List(ctx, r.ent.Page.Query(), query, r.listFields, listPagesScope)
	if err != nil {
		return corecrud.ListResult[*blogpagev1.Page]{}, err
	}
	return corecrud.NewListResult(query, r.mapper.ToDTOs(result.Items()), result.NextPageToken(), result.TotalSizePtr())
}

func (r *pageRepo) UpdatePage(
	ctx context.Context,
	id string,
	prepared *corecrud.PreparedUpdate[*blogpagev1.Page],
	slugOverride, statusOverride, newETag string,
) (*blogpagev1.Page, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag

	var updated *entmodel.Page
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Page.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}

		builder := tx.Page.UpdateOneID(id).SetEtag(newETag)
		if err := r.clear.Apply(res, mask, builder.Mutation()); err != nil {
			return err
		}

		markdown := current.ContentMarkdown
		explicitSummary := current.Summary
		recomputeMeta := false

		for _, path := range mask.GetPaths() {
			switch path {
			case blogpagev1.PageFields.Slug.String():
				if slugOverride != "" && slugOverride != current.Slug {
					builder.SetSlug(slugOverride)
					if current.Status == biz.PageStatusPublished && !slices.Contains(current.PreviousSlugs, current.Slug) {
						prev := append(slices.Clone(current.PreviousSlugs), current.Slug)
						builder.SetPreviousSlugs(prev)
					}
				}
			case blogpagev1.PageFields.Title.String():
				if res.Title != nil {
					builder.SetTitle(res.GetTitle())
				}
			case blogpagev1.PageFields.Summary.String():
				explicitSummary = res.GetSummary()
				recomputeMeta = true
			case blogpagev1.PageFields.CoverUri.String():
				if res.CoverUri != nil && res.GetCoverUri() != "" {
					builder.SetCoverURI(res.GetCoverUri())
				} else {
					builder.ClearCoverURI()
				}
			case blogpagev1.PageFields.Icon.String():
				if res.Icon != nil {
					builder.SetIcon(res.GetIcon())
				}
			case blogpagev1.PageFields.ContentMarkdown.String():
				markdown = res.GetContentMarkdown()
				builder.SetContentMarkdown(markdown)
				recomputeMeta = true
			case blogpagev1.PageFields.ShowInNav.String():
				if res.ShowInNav != nil {
					builder.SetShowInNav(res.GetShowInNav())
				}
			case blogpagev1.PageFields.AllowComment.String():
				if res.AllowComment != nil {
					builder.SetAllowComment(res.GetAllowComment())
				}
			case blogpagev1.PageFields.SortOrder.String():
				if res.SortOrder != nil {
					builder.SetSortOrder(res.GetSortOrder())
				}
			case blogpagev1.PageFields.Status.String():
				if statusOverride != "" {
					builder.SetStatus(statusOverride)
					if statusOverride == biz.PageStatusPublished && current.PublishTime == nil {
						builder.SetPublishTime(time.Now())
					}
				}
			}
		}

		if recomputeMeta {
			meta := biz.DeriveContentMeta(markdown, explicitSummary)
			builder.SetSummary(meta.Summary).
				SetPlainContent(meta.PlainContent).
				SetWordCount(meta.WordCount).
				SetReadingTimeMinutes(meta.ReadingTimeMinutes)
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
	return r.mapper.ToDTO(updated), nil
}

func (r *pageRepo) DeletePage(ctx context.Context, id, expectedETag string) error {
	return entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Page.Get(ctx, id)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		return tx.Page.DeleteOneID(id).Exec(ctx)
	})
}

func (r *pageRepo) ListPublicNavPages(ctx context.Context) ([]*blogpagev1.NavPageItem, error) {
	rows, err := r.ent.Page.Query().
		Where(page.StatusEQ(biz.PageStatusPublished), page.ShowInNavEQ(true)).
		Order(entmodel.Asc(page.FieldSortOrder), entmodel.Asc(page.FieldCreateTime)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*blogpagev1.NavPageItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, &blogpagev1.NavPageItem{
			Slug:      row.Slug,
			Title:     row.Title,
			Icon:      row.Icon,
			SortOrder: row.SortOrder,
		})
	}
	return items, nil
}

func (r *pageRepo) GetPublicPageBySlug(ctx context.Context, slug string) (*blogpagev1.GetPublicPageResponse, error) {
	redirected := false
	row, err := r.ent.Page.Query().
		Where(page.StatusEQ(biz.PageStatusPublished), page.SlugEQ(slug)).
		Only(ctx)
	if err != nil {
		if !entmodel.IsNotFound(err) {
			return nil, err
		}
		candidates, listErr := r.ent.Page.Query().
			Where(page.StatusEQ(biz.PageStatusPublished)).
			All(ctx)
		if listErr != nil {
			return nil, listErr
		}
		for _, c := range candidates {
			if slices.Contains(c.PreviousSlugs, slug) {
				row = c
				redirected = true
				break
			}
		}
		if row == nil {
			return nil, biz.ErrNotFound
		}
	}
	return &blogpagev1.GetPublicPageResponse{
		Page:       r.mapper.ToDTO(row),
		Redirected: redirected,
	}, nil
}
