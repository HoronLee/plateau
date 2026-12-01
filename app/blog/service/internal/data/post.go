package data

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	blogprofilev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/profile/v1"
	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/category"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/posttag"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/profile"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/tag"
	corecrud "github.com/Servora-Kit/plateau/crud"
	crudmapper "github.com/Servora-Kit/plateau/crud/mapper"
	entdriver "github.com/Servora-Kit/plateau/infra/entgo"
	entcrud "github.com/Servora-Kit/plateau/infra/entgo/crud"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type postRepo struct {
	ent        *entmodel.Client
	listFields *entcrud.ListFields[*entmodel.Post]
	mapper     *crudmapper.ResourceMapper[*blogpostv1.Post, entmodel.Post]
	catMapper  *crudmapper.ResourceMapper[*blogcategoryv1.Category, entmodel.Category]
	tagMapper  *crudmapper.ResourceMapper[*blogtagv1.Tag, entmodel.Tag]
	clear      *entcrud.ClearHelper[*entmodel.PostMutation]
}

// NewPostRepo constructs biz.PostRepo backed by ListFields, ResourceMapper, and ClearHelper.
func NewPostRepo(data *Data) (biz.PostRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog post repo: data is nil")
	}
	listFields, err := entcrud.NewListFields[*entmodel.Post](
		entcrud.Columns(post.ValidColumn),
		entcrud.Bind(blogpostv1.PostFields.PostId, post.FieldID).Filter().Order(),
		entcrud.Bind(blogpostv1.PostFields.Slug, post.FieldSlug).Filter().Order(),
		entcrud.Bind(blogpostv1.PostFields.Title, post.FieldTitle).Filter().Order(),
		entcrud.Bind(blogpostv1.PostFields.Pinned, post.FieldPinned).Filter().Order(),
		entcrud.Bind(blogpostv1.PostFields.Status, post.FieldStatus).Filter().Order().
			WithQueryConverter(postStatusQueryConverter).
			WithCursorConverter(postStatusCursorConverter),
		entcrud.Bind(blogpostv1.PostFields.PublishTime, post.FieldPublishTime).Filter().Order().Nullable(),
		entcrud.Bind(blogpostv1.PostFields.CreateTime, post.FieldCreateTime).Filter().Order(),
		entcrud.Bind(blogpostv1.PostFields.UpdateTime, post.FieldUpdateTime).Filter().Order(),
		entcrud.DefaultOrder(blogpostv1.PostFields.UpdateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](post.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		return nil, fmt.Errorf("build Post ListFields: %w", err)
	}
	mapper, err := crudmapper.NewResourceMapper[*blogpostv1.Post, entmodel.Post](
		crudmapper.WithConverters(crudmapper.TypeConverter{
			SrcType: "",
			DstType: blogpostv1.PostStatus(0),
			Fn: func(source any) (any, error) {
				s, ok := source.(string)
				if !ok {
					return nil, fmt.Errorf("post status source is %T", source)
				}
				return biz.PostStatusToProto(s), nil
			},
		}),
		crudmapper.WithFieldMapping("ID", blogpostv1.PostFields.PostId),
		crudmapper.WithFieldMapping("CoverURI", blogpostv1.PostFields.CoverUri),
		crudmapper.WithResourceName(func(po *entmodel.Post) (string, error) {
			return blogpostv1.NewPostName(po.ID).Format()
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Post ResourceMapper: %w", err)
	}
	catMapper, err := newCategoryResourceMapper()
	if err != nil {
		return nil, err
	}
	tagMapper, err := newTagResourceMapper()
	if err != nil {
		return nil, err
	}
	clearHelper, err := entcrud.NewClearHelper(
		entcrud.RenameClear[*entmodel.PostMutation](blogpostv1.PostFields.CoverUri, post.FieldCoverURI),
		entcrud.RenameClear[*entmodel.PostMutation](blogpostv1.PostFields.Category, post.FieldCategoryID),
		entcrud.ClearToValue[*entmodel.PostMutation](blogpostv1.PostFields.Summary, func(m *entmodel.PostMutation) error {
			m.SetSummary("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PostMutation](blogpostv1.PostFields.ContentMarkdown, func(m *entmodel.PostMutation) error {
			m.SetContentMarkdown("")
			return nil
		}),
		entcrud.ClearToValue[*entmodel.PostMutation](blogpostv1.PostFields.Pinned, func(m *entmodel.PostMutation) error {
			m.SetPinned(false)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("build Post ClearHelper: %w", err)
	}
	return &postRepo{
		ent:        data.ent,
		listFields: listFields,
		mapper:     mapper,
		catMapper:  catMapper,
		tagMapper:  tagMapper,
		clear:      clearHelper,
	}, nil
}

func postStatusQueryConverter(value corecrud.FilterValue) (any, error) {
	num, ok := value.EnumNumber()
	if !ok {
		return nil, fmt.Errorf("status filter requires PostStatus enum")
	}
	stored, valid := biz.PostStatusFromProto(blogpostv1.PostStatus(num))
	if !valid {
		return nil, fmt.Errorf("unsupported PostStatus filter %v", blogpostv1.PostStatus(num))
	}
	return stored, nil
}

func postStatusCursorConverter(raw any) (any, error) {
	s, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("post status cursor is %T, want string", raw)
	}
	protoStatus := biz.PostStatusToProto(s)
	if protoStatus == blogpostv1.PostStatus_POST_STATUS_UNSPECIFIED {
		return nil, fmt.Errorf("unknown stored post status %q", s)
	}
	return int32(protoStatus), nil
}

type postRelationMaps struct {
	categories map[string]*blogcategoryv1.Category
	tagsByPost map[string][]*blogtagv1.Tag
	authors    map[string]*blogprofilev1.Author
}

func (r *postRepo) loadPostRelations(ctx context.Context, rows []*entmodel.Post) (*postRelationMaps, error) {
	maps := &postRelationMaps{
		categories: make(map[string]*blogcategoryv1.Category),
		tagsByPost: make(map[string][]*blogtagv1.Tag),
		authors:    make(map[string]*blogprofilev1.Author),
	}
	if len(rows) == 0 {
		return maps, nil
	}

	postIDs := make([]string, 0, len(rows))
	catIDSet := make(map[string]struct{})
	ownerIDSet := make(map[string]struct{})
	for _, row := range rows {
		postIDs = append(postIDs, row.ID)
		if row.CategoryID != nil && *row.CategoryID != "" {
			catIDSet[*row.CategoryID] = struct{}{}
		}
		ownerIDSet[row.OwnerID] = struct{}{}
	}

	if len(catIDSet) > 0 {
		catIDs := make([]string, 0, len(catIDSet))
		for id := range catIDSet {
			catIDs = append(catIDs, id)
		}
		cats, err := r.ent.Category.Query().Where(category.IDIn(catIDs...)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, c := range cats {
			maps.categories[c.ID] = r.catMapper.ToDTO(c)
		}
	}

	links, err := r.ent.PostTag.Query().
		Where(posttag.PostIDIn(postIDs...)).
		Order(entmodel.Asc(posttag.FieldSortOrder)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(links) > 0 {
		tagIDSet := make(map[string]struct{}, len(links))
		for _, l := range links {
			tagIDSet[l.TagID] = struct{}{}
		}
		tagIDs := make([]string, 0, len(tagIDSet))
		for id := range tagIDSet {
			tagIDs = append(tagIDs, id)
		}
		tagRows, err := r.ent.Tag.Query().Where(tag.IDIn(tagIDs...)).All(ctx)
		if err != nil {
			return nil, err
		}
		tagByID := make(map[string]*blogtagv1.Tag, len(tagRows))
		for _, t := range tagRows {
			tagByID[t.ID] = r.tagMapper.ToDTO(t)
		}
		for _, l := range links {
			if t := tagByID[l.TagID]; t != nil {
				maps.tagsByPost[l.PostID] = append(maps.tagsByPost[l.PostID], t)
			}
		}
	}

	ownerIDs := make([]string, 0, len(ownerIDSet))
	for id := range ownerIDSet {
		ownerIDs = append(ownerIDs, id)
	}
	authors, err := loadAuthorsByIDs(ctx, r.ent, ownerIDs)
	if err != nil {
		return nil, err
	}
	maps.authors = authors

	return maps, nil
}

func (r *postRepo) projectPost(row *entmodel.Post, rel *postRelationMaps) *blogpostv1.Post {
	dto := r.mapper.ToDTO(row)
	if row.CategoryID != nil && *row.CategoryID != "" {
		if catName, err := blogcategoryv1.NewCategoryName(*row.CategoryID).Format(); err == nil {
			dto.Category = &catName
		}
		dto.CategoryDetail = rel.categories[*row.CategoryID]
	}
	if tags := rel.tagsByPost[row.ID]; len(tags) > 0 {
		dto.TagDetails = tags
		refs := make([]string, 0, len(tags))
		for _, t := range tags {
			refs = append(refs, t.GetName())
		}
		dto.Tags = refs
	}
	dto.Owner = resolveOwnerAuthor(rel.authors, row.OwnerID)
	return dto
}

func projectPostSummary(row *entmodel.Post, rel *postRelationMaps) *blogpostv1.PostSummary {
	cover := ""
	if row.CoverURI != nil {
		cover = *row.CoverURI
	}
	sum := &blogpostv1.PostSummary{
		PostId:             row.ID,
		Slug:               row.Slug,
		Title:              row.Title,
		Summary:            row.Summary,
		CoverUri:           cover,
		ReadingTimeMinutes: row.ReadingTimeMinutes,
		WordCount:          row.WordCount,
		Pinned:             row.Pinned,
		Tags:               rel.tagsByPost[row.ID],
		Owner:              resolveOwnerAuthor(rel.authors, row.OwnerID),
		UpdateTime:         timestamppb.New(row.UpdateTime),
	}
	if row.PublishTime != nil {
		sum.PublishTime = timestamppb.New(*row.PublishTime)
	}
	if row.CategoryID != nil {
		sum.Category = rel.categories[*row.CategoryID]
	}
	return sum
}

func buildSearchDoc(row *entmodel.Post, rel *postRelationMaps) biz.SearchPostDoc {
	doc := biz.SearchPostDoc{
		ID:        row.ID,
		Slug:      row.Slug,
		Title:     row.Title,
		Summary:   row.Summary,
		PlainText: row.PlainContent,
		Pinned:    row.Pinned,
	}
	if row.PublishTime != nil {
		doc.PublishUnix = row.PublishTime.Unix()
	} else {
		doc.PublishUnix = row.CreateTime.Unix()
	}
	if row.CategoryID != nil {
		if cat := rel.categories[*row.CategoryID]; cat != nil {
			doc.CategorySlug = cat.GetSlug()
			doc.CategoryName = cat.GetDisplayName()
		}
	}
	for _, t := range rel.tagsByPost[row.ID] {
		doc.TagSlugs = append(doc.TagSlugs, t.GetSlug())
		doc.TagNames = append(doc.TagNames, t.GetDisplayName())
	}
	if owner := rel.authors[row.OwnerID]; owner != nil {
		doc.AuthorSlug = owner.GetSlug()
		doc.AuthorName = owner.GetDisplayName()
	}
	return doc
}

func verifyTaxonomyRefs(ctx context.Context, tx *entmodel.Tx, categoryID *string, tagIDs []string) error {
	if categoryID != nil {
		exists, err := tx.Category.Query().Where(category.IDEQ(*categoryID)).Exist(ctx)
		if err != nil {
			return err
		}
		if !exists {
			return biz.ErrCategoryNotFound
		}
	}
	if len(tagIDs) > 0 {
		count, err := tx.Tag.Query().Where(tag.IDIn(tagIDs...)).Count(ctx)
		if err != nil {
			return err
		}
		if count != len(tagIDs) {
			return biz.ErrTagNotFound
		}
	}
	return nil
}

func replacePostTags(ctx context.Context, tx *entmodel.Tx, postID string, tagIDs []string) error {
	if _, err := tx.PostTag.Delete().Where(posttag.PostIDEQ(postID)).Exec(ctx); err != nil {
		return err
	}
	for idx, tagID := range tagIDs {
		if _, err := tx.PostTag.Create().
			SetPostID(postID).
			SetTagID(tagID).
			SetSortOrder(int32(idx)).
			Save(ctx); err != nil {
			return err
		}
	}
	return nil
}

func ensureActivePostSlugUnique(ctx context.Context, tx *entmodel.Tx, slug, excludePostID string) error {
	q := tx.Post.Query().Where(post.DeleteTimeIsNil(), post.SlugEQ(slug))
	if excludePostID != "" {
		q = q.Where(post.IDNEQ(excludePostID))
	}
	exists, err := q.Exist(ctx)
	if err != nil {
		return err
	}
	if exists {
		return biz.ErrSlugAlreadyExists
	}
	return nil
}

func (r *postRepo) loadPostWithSearchDoc(ctx context.Context, id string) (*blogpostv1.Post, *biz.SearchPostDoc, error) {
	row, err := r.ent.Post.Query().Where(post.IDEQ(id), post.DeleteTimeIsNil()).Only(ctx)
	if err != nil {
		return nil, nil, err
	}
	rel, err := r.loadPostRelations(ctx, []*entmodel.Post{row})
	if err != nil {
		return nil, nil, err
	}
	var searchDoc *biz.SearchPostDoc
	if row.Status == biz.PostStatusPublished {
		doc := buildSearchDoc(row, rel)
		searchDoc = &doc
	}
	return r.projectPost(row, rel), searchDoc, nil
}

func (r *postRepo) CreatePost(ctx context.Context, params biz.PostCreateParams) (*blogpostv1.Post, error) {
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		if err := ensureActivePostSlugUnique(ctx, tx, params.Slug, ""); err != nil {
			return err
		}
		if err := verifyTaxonomyRefs(ctx, tx, params.CategoryID, params.TagIDs); err != nil {
			return err
		}
		builder := tx.Post.Create().
			SetID(params.ID).
			SetOwnerID(params.OwnerID).
			SetSlug(params.Slug).
			SetTitle(params.Title).
			SetSummary(params.Meta.Summary).
			SetContentMarkdown(params.ContentMarkdown).
			SetPlainContent(params.Meta.PlainContent).
			SetWordCount(params.Meta.WordCount).
			SetReadingTimeMinutes(params.Meta.ReadingTimeMinutes).
			SetPinned(params.Pinned).
			SetStatus(biz.PostStatusDraft).
			SetNillableCategoryID(params.CategoryID).
			SetEtag(params.ETag)
		if params.CoverURI != nil && *params.CoverURI != "" {
			builder.SetCoverURI(*params.CoverURI)
		}
		created, err := builder.Save(ctx)
		if err != nil {
			return err
		}
		return replacePostTags(ctx, tx, created.ID, params.TagIDs)
	})
	if err != nil {
		return nil, err
	}
	dto, _, err := r.GetPost(ctx, params.ID)
	return dto, err
}

func (r *postRepo) GetPost(ctx context.Context, id string) (*blogpostv1.Post, string, error) {
	row, err := r.ent.Post.Query().Where(post.IDEQ(id), post.DeleteTimeIsNil()).Only(ctx)
	if err != nil {
		if entmodel.IsNotFound(err) {
			return nil, "", errors.Join(biz.ErrNotFound, err)
		}
		return nil, "", err
	}
	rel, err := r.loadPostRelations(ctx, []*entmodel.Post{row})
	if err != nil {
		return nil, "", err
	}
	return r.projectPost(row, rel), row.OwnerID, nil
}

func (r *postRepo) ListPosts(ctx context.Context, query corecrud.ListQuery, ownerFilter string) (corecrud.ListResult[*blogpostv1.Post], error) {
	q := r.ent.Post.Query()
	scope := []byte("blog.posts.v1:all")
	if ownerFilter != "" {
		q = q.Where(post.OwnerIDEQ(ownerFilter))
		scope = []byte("blog.posts.v1:owner:" + ownerFilter)
	}
	result, err := entcrud.List(ctx, q, query, r.listFields, scope)
	if err != nil {
		return corecrud.ListResult[*blogpostv1.Post]{}, err
	}
	rel, err := r.loadPostRelations(ctx, result.Items())
	if err != nil {
		return corecrud.ListResult[*blogpostv1.Post]{}, err
	}
	items := make([]*blogpostv1.Post, 0, len(result.Items()))
	for _, row := range result.Items() {
		items = append(items, r.projectPost(row, rel))
	}
	return corecrud.NewListResult(query, items, result.NextPageToken(), result.TotalSizePtr())
}

func (r *postRepo) UpdatePost(
	ctx context.Context,
	id string,
	prepared *corecrud.PreparedUpdate[*blogpostv1.Post],
	slugOverride string,
	categoryID *string,
	setCategory bool,
	tagIDs []string,
	setTags bool,
	isAdmin bool,
	newETag string,
) (*blogpostv1.Post, *biz.SearchPostDoc, error) {
	res := prepared.Resource()
	mask := prepared.WriteMask()
	expectedETag := prepared.Options().Etag

	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Post.Query().Where(post.IDEQ(id), post.DeleteTimeIsNil()).Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		if err := verifyTaxonomyRefs(ctx, tx, categoryID, tagIDs); err != nil {
			return err
		}

		builder := tx.Post.UpdateOneID(id).Where(post.DeleteTimeIsNil()).SetEtag(newETag)
		if err := r.clear.Apply(res, mask, builder.Mutation()); err != nil {
			return err
		}

		markdown := current.ContentMarkdown
		explicitSummary := current.Summary
		recomputeMeta := false

		for _, path := range mask.GetPaths() {
			switch path {
			case blogpostv1.PostFields.Slug.String():
				if slugOverride != "" && slugOverride != current.Slug {
					if err := ensureActivePostSlugUnique(ctx, tx, slugOverride, id); err != nil {
						return err
					}
					builder.SetSlug(slugOverride)
					if current.Status == biz.PostStatusPublished && !slices.Contains(current.PreviousSlugs, current.Slug) {
						prev := append(slices.Clone(current.PreviousSlugs), current.Slug)
						builder.SetPreviousSlugs(prev)
					}
				}
			case blogpostv1.PostFields.Title.String():
				if res.Title != nil {
					builder.SetTitle(res.GetTitle())
				}
			case blogpostv1.PostFields.Summary.String():
				explicitSummary = res.GetSummary()
				recomputeMeta = true
			case blogpostv1.PostFields.CoverUri.String():
				if res.CoverUri != nil && res.GetCoverUri() != "" {
					builder.SetCoverURI(res.GetCoverUri())
				} else {
					builder.ClearCoverURI()
				}
			case blogpostv1.PostFields.ContentMarkdown.String():
				markdown = res.GetContentMarkdown()
				builder.SetContentMarkdown(markdown)
				recomputeMeta = true
			case blogpostv1.PostFields.Pinned.String():
				if isAdmin && res.Pinned != nil {
					builder.SetPinned(res.GetPinned())
				}
			}
		}

		if setCategory {
			if categoryID != nil {
				builder.SetCategoryID(*categoryID)
			} else {
				builder.ClearCategoryID()
			}
		}
		if recomputeMeta {
			meta := biz.DeriveContentMeta(markdown, explicitSummary)
			builder.SetSummary(meta.Summary).
				SetPlainContent(meta.PlainContent).
				SetWordCount(meta.WordCount).
				SetReadingTimeMinutes(meta.ReadingTimeMinutes)
		}

		if _, err := builder.Save(ctx); err != nil {
			return err
		}
		if setTags {
			if err := replacePostTags(ctx, tx, id, tagIDs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return r.loadPostWithSearchDoc(ctx, id)
}

func (r *postRepo) TransitionStatus(ctx context.Context, id, targetStatus, expectedETag, newETag string) (*blogpostv1.Post, *biz.SearchPostDoc, error) {
	now := time.Now()
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Post.Query().Where(post.IDEQ(id), post.DeleteTimeIsNil()).Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		upd := tx.Post.UpdateOneID(id).Where(post.DeleteTimeIsNil()).
			SetStatus(targetStatus).
			SetEtag(newETag)
		if targetStatus == biz.PostStatusPublished && current.PublishTime == nil {
			upd.SetPublishTime(now)
		}
		_, err = upd.Save(ctx)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return r.loadPostWithSearchDoc(ctx, id)
}

func (r *postRepo) DeletePost(ctx context.Context, id, expectedETag string) (string, error) {
	var ownerID string
	err := entdriver.InTx(ctx, r.ent.Tx, func(tx *entmodel.Tx) error {
		current, err := tx.Post.Query().Where(post.IDEQ(id), post.DeleteTimeIsNil()).Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return errors.Join(biz.ErrNotFound, err)
			}
			return err
		}
		if expectedETag != "" && current.Etag != expectedETag {
			return biz.ErrEtagMismatch
		}
		ownerID = current.OwnerID
		return tx.Post.DeleteOneID(id).Exec(ctx)
	})
	return ownerID, err
}

func (r *postRepo) ListAllPublishedSearchDocs(ctx context.Context) ([]biz.SearchPostDoc, error) {
	rows, err := r.ent.Post.Query().
		Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
		All(ctx)
	if err != nil {
		return nil, err
	}
	rel, err := r.loadPostRelations(ctx, rows)
	if err != nil {
		return nil, err
	}
	docs := make([]biz.SearchPostDoc, 0, len(rows))
	for _, row := range rows {
		docs = append(docs, buildSearchDoc(row, rel))
	}
	return docs, nil
}

func (r *postRepo) applyPublicTaxonomyFilters(ctx context.Context, q *entmodel.PostQuery, categorySlug, tagSlug, authorSlug string) (*entmodel.PostQuery, bool, error) {
	if categorySlug != "" {
		cat, err := r.ent.Category.Query().Where(category.SlugEQ(categorySlug)).Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		q = q.Where(post.CategoryIDEQ(cat.ID))
	}
	if tagSlug != "" {
		tRow, err := r.ent.Tag.Query().Where(tag.SlugEQ(tagSlug)).Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		postIDs, err := r.ent.PostTag.Query().Where(posttag.TagIDEQ(tRow.ID)).Select(posttag.FieldPostID).Strings(ctx)
		if err != nil {
			return nil, false, err
		}
		if len(postIDs) == 0 {
			return nil, false, nil
		}
		q = q.Where(post.IDIn(postIDs...))
	}
	if authorSlug != "" {
		prof, err := r.ent.Profile.Query().Where(profile.SlugEQ(authorSlug)).Only(ctx)
		if err != nil {
			if entmodel.IsNotFound(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		q = q.Where(post.OwnerIDEQ(prof.ID))
	}
	return q, true, nil
}

func publicPostSortOrders(sortBy string, ascending bool) (byUpdated bool, orders []post.OrderOption) {
	byUpdated = sortBy == "update_time" || sortBy == "updated"
	primary := post.FieldPublishTime
	if byUpdated {
		primary = post.FieldUpdateTime
	}
	if ascending {
		return byUpdated, []post.OrderOption{entmodel.Asc(primary), entmodel.Asc(post.FieldCreateTime)}
	}
	return byUpdated, []post.OrderOption{entmodel.Desc(primary), entmodel.Desc(post.FieldCreateTime)}
}

func (r *postRepo) ListPublicPosts(ctx context.Context, req *blogpostv1.ListPublicPostsRequest) (*blogpostv1.ListPublicPostsResponse, error) {
	page := max(req.GetPage(), 1)
	pageSize := req.GetPageSize()
	if pageSize <= 0 {
		pageSize = 12
	} else if pageSize > 50 {
		pageSize = 50
	}

	resp := &blogpostv1.ListPublicPostsResponse{
		Page:     page,
		PageSize: pageSize,
	}

	baseQ := r.ent.Post.Query().Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil())
	isUnfiltered := req.GetCategorySlug() == "" && req.GetTagSlug() == "" && req.GetAuthorSlug() == ""
	filteredQ, matched, err := r.applyPublicTaxonomyFilters(ctx, baseQ, req.GetCategorySlug(), req.GetTagSlug(), req.GetAuthorSlug())
	if err != nil {
		return nil, err
	}
	if !matched {
		return resp, nil
	}

	total, err := filteredQ.Count(ctx)
	if err != nil {
		return nil, err
	}
	resp.TotalSize = int64(total)
	if total == 0 {
		return resp, nil
	}

	var orderOpts []post.OrderOption
	if req.GetPinnedFirst() || (isUnfiltered && !req.GetAscending() && req.GetSortBy() == "") {
		orderOpts = append(orderOpts, entmodel.Desc(post.FieldPinned))
	}
	_, timeOrders := publicPostSortOrders(req.GetSortBy(), req.GetAscending())
	orderOpts = append(orderOpts, timeOrders...)

	rows, err := filteredQ.
		Order(orderOpts...).
		Offset(int((page - 1) * pageSize)).
		Limit(int(pageSize)).
		All(ctx)
	if err != nil {
		return nil, err
	}

	var pinnedRows []*entmodel.Post
	if page == 1 && isUnfiltered {
		pinnedRows, err = r.ent.Post.Query().
			Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil(), post.PinnedEQ(true)).
			Order(entmodel.Desc(post.FieldPublishTime), entmodel.Desc(post.FieldCreateTime)).
			Limit(12).
			All(ctx)
		if err != nil {
			return nil, err
		}
	}

	allRows := slices.Concat(rows, pinnedRows)
	rel, err := r.loadPostRelations(ctx, allRows)
	if err != nil {
		return nil, err
	}
	resp.Posts = make([]*blogpostv1.PostSummary, 0, len(rows))
	for _, row := range rows {
		resp.Posts = append(resp.Posts, projectPostSummary(row, rel))
	}
	if len(pinnedRows) > 0 {
		resp.PinnedPosts = make([]*blogpostv1.PostSummary, 0, len(pinnedRows))
		for _, row := range pinnedRows {
			resp.PinnedPosts = append(resp.PinnedPosts, projectPostSummary(row, rel))
		}
	}
	return resp, nil
}

func (r *postRepo) GetPublicPostBySlug(ctx context.Context, slug string) (*blogpostv1.GetPublicPostResponse, error) {
	redirected := false
	row, err := r.ent.Post.Query().
		Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil(), post.SlugEQ(slug)).
		Only(ctx)
	if err != nil {
		if !entmodel.IsNotFound(err) {
			return nil, err
		}
		candidates, listErr := r.ent.Post.Query().
			Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil()).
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

	rel, err := r.loadPostRelations(ctx, []*entmodel.Post{row})
	if err != nil {
		return nil, err
	}

	resp := &blogpostv1.GetPublicPostResponse{
		Post:       r.projectPost(row, rel),
		Redirected: redirected,
	}

	pivot := row.CreateTime
	if row.PublishTime != nil {
		pivot = *row.PublishTime
	}

	if prevRow, err := r.ent.Post.Query().
		Where(
			post.StatusEQ(biz.PostStatusPublished),
			post.DeleteTimeIsNil(),
			post.IDNEQ(row.ID),
			post.PublishTimeLT(pivot),
		).
		Order(entmodel.Desc(post.FieldPublishTime)).
		First(ctx); err == nil {
		resp.PreviousPost = &blogpostv1.AdjacentPost{Slug: prevRow.Slug, Title: prevRow.Title}
	}
	if nextRow, err := r.ent.Post.Query().
		Where(
			post.StatusEQ(biz.PostStatusPublished),
			post.DeleteTimeIsNil(),
			post.IDNEQ(row.ID),
			post.PublishTimeGT(pivot),
		).
		Order(entmodel.Asc(post.FieldPublishTime)).
		First(ctx); err == nil {
		resp.NextPost = &blogpostv1.AdjacentPost{Slug: nextRow.Slug, Title: nextRow.Title}
	}

	return resp, nil
}

func (r *postRepo) ListArchives(ctx context.Context, req *blogpostv1.ListArchivesRequest) (*blogpostv1.ListArchivesResponse, error) {
	baseQ := r.ent.Post.Query().Where(post.StatusEQ(biz.PostStatusPublished), post.DeleteTimeIsNil())
	filteredQ, matched, err := r.applyPublicTaxonomyFilters(ctx, baseQ, req.GetCategorySlug(), req.GetTagSlug(), "")
	if err != nil {
		return nil, err
	}
	if !matched {
		return &blogpostv1.ListArchivesResponse{}, nil
	}

	byUpdated, timeOrders := publicPostSortOrders(req.GetSortBy(), req.GetAscending())
	rows, err := filteredQ.Order(timeOrders...).All(ctx)
	if err != nil {
		return nil, err
	}
	rel, err := r.loadPostRelations(ctx, rows)
	if err != nil {
		return nil, err
	}

	var groups []*blogpostv1.ArchiveYearGroup
	groupIndex := make(map[int32]int)
	for _, row := range rows {
		ts := row.CreateTime
		if byUpdated {
			ts = row.UpdateTime
		} else if row.PublishTime != nil {
			ts = *row.PublishTime
		}
		year := int32(ts.Year())
		idx, exists := groupIndex[year]
		if !exists {
			idx = len(groups)
			groupIndex[year] = idx
			groups = append(groups, &blogpostv1.ArchiveYearGroup{Year: year})
		}
		groups[idx].Posts = append(groups[idx].Posts, projectPostSummary(row, rel))
	}
	return &blogpostv1.ListArchivesResponse{
		Groups:    groups,
		TotalSize: int64(len(rows)),
	}, nil
}
