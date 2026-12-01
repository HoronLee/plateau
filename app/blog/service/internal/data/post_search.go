package data

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	entmodel "github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data/ent/post"
	meilisdk "github.com/meilisearch/meilisearch-go"
)

type meiliPostSearchRepo struct {
	ent       *entmodel.Client
	postRepo  *postRepo
	meili     meilisdk.ServiceManager
	indexName string
	setupOnce sync.Once
	setupErr  error
}

// NewPostSearchRepo constructs biz.PostSearchRepo backed by Meilisearch (with local DB fallback when Meilisearch is unconfigured).
func NewPostSearchRepo(data *Data, posts biz.PostRepo) (biz.PostSearchRepo, error) {
	if data == nil || data.ent == nil {
		return nil, fmt.Errorf("blog post search repo: data is nil")
	}
	pr, ok := posts.(*postRepo)
	if !ok || pr == nil {
		return nil, fmt.Errorf("blog post search repo: incompatible PostRepo")
	}
	return &meiliPostSearchRepo{
		ent:       data.ent,
		postRepo:  pr,
		meili:     data.meili,
		indexName: data.indexPrefix + "posts",
	}, nil
}

func (r *meiliPostSearchRepo) ensureIndex(ctx context.Context) error {
	if r.meili == nil {
		return nil
	}
	r.setupOnce.Do(func() {
		_, _ = r.meili.CreateIndex(ctx, &meilisdk.IndexConfig{
			Uid:        r.indexName,
			PrimaryKey: "id",
		})
		idx := r.meili.Index(r.indexName)
		searchable := []string{"title", "summary", "tag_names", "plain_content", "author_name"}
		filterable := []any{"category_slug", "tag_slugs", "author_slug"}
		sortable := []string{"publish_timestamp", "pinned"}
		_, _ = idx.UpdateSearchableAttributes(ctx, &searchable)
		_, _ = idx.UpdateFilterableAttributes(ctx, &filterable)
		_, _ = idx.UpdateSortableAttributes(ctx, &sortable)
	})
	return r.setupErr
}

func (r *meiliPostSearchRepo) UpsertPost(ctx context.Context, doc biz.SearchPostDoc) error {
	if r.meili == nil {
		return nil
	}
	if err := r.ensureIndex(ctx); err != nil {
		return err
	}
	pk := "id"
	_, err := r.meili.Index(r.indexName).AddDocuments(ctx, []biz.SearchPostDoc{doc}, &meilisdk.DocumentOptions{
		PrimaryKey: &pk,
	})
	return err
}

func (r *meiliPostSearchRepo) DeletePost(ctx context.Context, postID string) error {
	if r.meili == nil {
		return nil
	}
	_, err := r.meili.Index(r.indexName).DeleteDocument(ctx, postID, nil)
	return err
}

func (r *meiliPostSearchRepo) ReplaceAll(ctx context.Context, docs []biz.SearchPostDoc) error {
	if r.meili == nil {
		return nil
	}
	if err := r.ensureIndex(ctx); err != nil {
		return err
	}
	idx := r.meili.Index(r.indexName)
	if _, err := idx.DeleteAllDocuments(ctx, nil); err != nil {
		return err
	}
	if len(docs) == 0 {
		return nil
	}
	pk := "id"
	_, err := idx.AddDocuments(ctx, docs, &meilisdk.DocumentOptions{
		PrimaryKey: &pk,
	})
	return err
}

type formattedMeiliHit struct {
	biz.SearchPostDoc
	Formatted struct {
		Title     string `json:"title"`
		Summary   string `json:"summary"`
		PlainText string `json:"plain_content"`
	} `json:"_formatted"`
}

func escapeMeiliFilterLiteral(v string) string {
	escaped := strings.ReplaceAll(v, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func (r *meiliPostSearchRepo) Search(ctx context.Context, query string, limit int32, categorySlug, tagSlug string) ([]*blogpostv1.SearchPostHit, int64, error) {
	if r.meili == nil {
		return r.fallbackDBSearch(ctx, query, limit, categorySlug, tagSlug)
	}
	if err := r.ensureIndex(ctx); err != nil {
		return nil, 0, err
	}

	var filters []string
	if categorySlug != "" {
		filters = append(filters, "category_slug = "+escapeMeiliFilterLiteral(categorySlug))
	}
	if tagSlug != "" {
		filters = append(filters, "tag_slugs = "+escapeMeiliFilterLiteral(tagSlug))
	}

	req := &meilisdk.SearchRequest{
		Limit:                 int64(limit),
		AttributesToHighlight: []string{"title", "summary", "plain_content"},
		HighlightPreTag:       "<mark>",
		HighlightPostTag:      "</mark>",
		AttributesToCrop:      []string{"plain_content"},
		CropLength:            60,
	}
	if len(filters) > 0 {
		req.Filter = strings.Join(filters, " AND ")
	}

	resp, err := r.meili.Index(r.indexName).Search(ctx, query, req)
	if err != nil {
		return nil, 0, err
	}

	hits := make([]*blogpostv1.SearchPostHit, 0, len(resp.Hits))
	for _, rawHit := range resp.Hits {
		rawBytes, err := json.Marshal(rawHit)
		if err != nil {
			continue
		}
		var item formattedMeiliHit
		if err := json.Unmarshal(rawBytes, &item); err != nil {
			continue
		}
		hlTitle := item.Formatted.Title
		if hlTitle == "" {
			hlTitle = item.Title
		}
		snippet := item.Formatted.PlainText
		if snippet == "" {
			snippet = item.Formatted.Summary
		}
		if snippet == "" {
			snippet = item.Summary
		}
		hits = append(hits, &blogpostv1.SearchPostHit{
			PostId:           item.ID,
			Slug:             item.Slug,
			Title:            item.Title,
			HighlightedTitle: hlTitle,
			Snippet:          snippet,
			CategoryName:     item.CategoryName,
			CategorySlug:     item.CategorySlug,
			TagNames:         item.TagNames,
			AuthorName:       item.AuthorName,
			AuthorSlug:       item.AuthorSlug,
			PublishUnix:      item.PublishUnix,
		})
	}
	return hits, resp.EstimatedTotalHits, nil
}

func (r *meiliPostSearchRepo) fallbackDBSearch(ctx context.Context, query string, limit int32, categorySlug, tagSlug string) ([]*blogpostv1.SearchPostHit, int64, error) {
	q := r.ent.Post.Query().Where(
		post.StatusEQ(biz.PostStatusPublished),
		post.DeleteTimeIsNil(),
		post.Or(
			post.TitleContainsFold(query),
			post.SummaryContainsFold(query),
			post.PlainContentContainsFold(query),
		),
	)
	q, matched, err := r.postRepo.applyPublicTaxonomyFilters(ctx, q, categorySlug, tagSlug, "")
	if err != nil || !matched {
		return nil, 0, err
	}

	total, err := q.Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	rows, err := q.Order(entmodel.Desc(post.FieldPublishTime), entmodel.Desc(post.FieldCreateTime)).Limit(int(limit)).All(ctx)
	if err != nil {
		return nil, 0, err
	}
	rel, err := r.postRepo.loadPostRelations(ctx, rows)
	if err != nil {
		return nil, 0, err
	}
	hits := make([]*blogpostv1.SearchPostHit, 0, len(rows))
	for _, row := range rows {
		doc := buildSearchDoc(row, rel)
		hits = append(hits, &blogpostv1.SearchPostHit{
			PostId:           doc.ID,
			Slug:             doc.Slug,
			Title:            doc.Title,
			HighlightedTitle: doc.Title,
			Snippet:          doc.Summary,
			CategoryName:     doc.CategoryName,
			CategorySlug:     doc.CategorySlug,
			TagNames:         doc.TagNames,
			AuthorName:       doc.AuthorName,
			AuthorSlug:       doc.AuthorSlug,
			PublishUnix:      doc.PublishUnix,
		})
	}
	return hits, int64(total), nil
}
