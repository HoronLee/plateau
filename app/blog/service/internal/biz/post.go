package biz

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	blogpostv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/post/v1"
	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
)

// SearchPostDoc is the flattened document indexed in Meilisearch for published posts.
type SearchPostDoc struct {
	ID           string   `json:"id"`
	Slug         string   `json:"slug"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary"`
	PlainText    string   `json:"plain_content"`
	CategorySlug string   `json:"category_slug"`
	CategoryName string   `json:"category_name"`
	TagSlugs     []string `json:"tag_slugs"`
	TagNames     []string `json:"tag_names"`
	AuthorSlug   string   `json:"author_slug"`
	AuthorName   string   `json:"author_name"`
	Pinned       bool     `json:"pinned"`
	PublishUnix  int64    `json:"publish_timestamp"`
}

// PostCreateParams carries normalized studio post creation inputs into PostRepo.
type PostCreateParams struct {
	ID              string
	OwnerID         string
	Slug            string
	Title           string
	ContentMarkdown string
	CoverURI        *string
	Pinned          bool
	CategoryID      *string
	TagIDs          []string
	Meta            DerivedContentMeta
	ETag            string
}

// PostRepo persists studio posts, resolves search projection documents, and serves public feeds.
type PostRepo interface {
	CreatePost(ctx context.Context, params PostCreateParams) (*blogpostv1.Post, error)
	GetPost(ctx context.Context, id string) (*blogpostv1.Post, string, error)
	ListPosts(ctx context.Context, query corecrud.ListQuery, ownerFilter string) (corecrud.ListResult[*blogpostv1.Post], error)
	UpdatePost(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*blogpostv1.Post], slugOverride string, categoryID *string, setCategory bool, tagIDs []string, setTags bool, isAdmin bool, newETag string) (*blogpostv1.Post, *SearchPostDoc, error)
	TransitionStatus(ctx context.Context, id, targetStatus, expectedETag, newETag string) (*blogpostv1.Post, *SearchPostDoc, error)
	DeletePost(ctx context.Context, id, expectedETag string) (string, error)
	ListAllPublishedSearchDocs(ctx context.Context) ([]SearchPostDoc, error)
	ListPublicPosts(ctx context.Context, req *blogpostv1.ListPublicPostsRequest) ([]*blogpostv1.PostSummary, int64, int32, int32, error)
	GetPublicPostBySlug(ctx context.Context, slug string) (*blogpostv1.GetPublicPostResponse, error)
	ListArchives(ctx context.Context, categorySlug, tagSlug string) ([]*blogpostv1.ArchiveYearGroup, int64, error)
}

// PostSearchRepo synchronizes and queries the external search engine.
type PostSearchRepo interface {
	UpsertPost(ctx context.Context, doc SearchPostDoc) error
	DeletePost(ctx context.Context, postID string) error
	ReplaceAll(ctx context.Context, docs []SearchPostDoc) error
	Search(ctx context.Context, query string, limit int32, categorySlug, tagSlug string) ([]*blogpostv1.SearchPostHit, int64, error)
}

// PostUsecase coordinates post lifecycle, per-post OpenFGA checks, search synchronization, and public reading feeds.
type PostUsecase struct {
	siteID     string
	repo       PostRepo
	roles      RoleRepo
	search     PostSearchRepo
	authorizer *openfga.Authorizer
	log        *slog.Logger
}

// NewPostUsecase constructs PostUsecase.
func NewPostUsecase(
	cfg *blogconfpb.Blog,
	repo PostRepo,
	roles RoleRepo,
	search PostSearchRepo,
	authorizer *openfga.Authorizer,
	l *slog.Logger,
) (*PostUsecase, error) {
	if repo == nil || roles == nil || search == nil || authorizer == nil {
		return nil, fmt.Errorf("blog post usecase: dependency is nil")
	}
	if l == nil {
		l = slog.Default()
	}
	return &PostUsecase{
		siteID:     resolveSiteID(cfg),
		repo:       repo,
		roles:      roles,
		search:     search,
		authorizer: authorizer,
		log:        l.With("scope", "blog/biz/post"),
	}, nil
}

func (uc *PostUsecase) ensureCanManage(ctx context.Context, actor security.Actor, postID string) error {
	allowed, err := uc.authorizer.Check(ctx, actor, RelationCanManage, PostResourceType, postID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	if !allowed {
		return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied on post %s", postID)
	}
	return nil
}

func (uc *PostUsecase) isSiteAdmin(ctx context.Context, actor security.Actor) (bool, error) {
	allowed, err := uc.authorizer.Check(ctx, actor, RelationAdmin, BlogResourceType, uc.siteID)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return allowed, nil
}

func parseCategoryRef(ref string) (*string, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := blogcategoryv1.ParseCategoryName(trimmed)
	if err != nil {
		return nil, err
	}
	return &parsed.Category, nil
}

func parseTagRefs(refs []string) ([]string, error) {
	seen := make(map[string]struct{}, len(refs))
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		parsed, err := blogtagv1.ParseTagName(strings.TrimSpace(ref))
		if err != nil {
			return nil, err
		}
		if _, dup := seen[parsed.Tag]; dup {
			continue
		}
		seen[parsed.Tag] = struct{}{}
		ids = append(ids, parsed.Tag)
	}
	return ids, nil
}

func (uc *PostUsecase) CreatePost(ctx context.Context, actor security.Actor, name blogpostv1.PostName, prepared *corecrud.PreparedCreate[*blogpostv1.Post]) (*blogpostv1.Post, error) {
	res := prepared.Resource()
	title := strings.TrimSpace(res.GetTitle())
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalidArgument)
	}

	slugSource := res.GetSlug()
	if strings.TrimSpace(slugSource) == "" {
		slugSource = title
	}
	slug := NormalizeSlug(slugSource, "post")

	pinned := res.GetPinned()
	if pinned {
		admin, err := uc.isSiteAdmin(ctx, actor)
		if err != nil {
			return nil, err
		}
		if !admin {
			pinned = false
		}
	}

	categoryID, err := parseCategoryRef(res.GetCategory())
	if err != nil {
		return nil, err
	}
	tagIDs, err := parseTagRefs(res.GetTags())
	if err != nil {
		return nil, err
	}

	meta := DeriveContentMeta(res.GetContentMarkdown(), res.GetSummary())
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}

	if err := uc.roles.BindPostOwner(ctx, uc.siteID, name.Post, actor.ID); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	created, err := uc.repo.CreatePost(ctx, PostCreateParams{
		ID:              name.Post,
		OwnerID:         actor.ID,
		Slug:            slug,
		Title:           title,
		ContentMarkdown: res.GetContentMarkdown(),
		CoverURI:        res.CoverUri,
		Pinned:          pinned,
		CategoryID:      categoryID,
		TagIDs:          tagIDs,
		Meta:            meta,
		ETag:            etag,
	})
	if err != nil {
		_ = uc.roles.UnbindPost(ctx, uc.siteID, name.Post, actor.ID)
		return nil, err
	}
	return created, nil
}

func (uc *PostUsecase) GetPost(ctx context.Context, actor security.Actor, name blogpostv1.PostName) (*blogpostv1.Post, error) {
	if err := uc.ensureCanManage(ctx, actor, name.Post); err != nil {
		return nil, err
	}
	post, _, err := uc.repo.GetPost(ctx, name.Post)
	return post, err
}

func (uc *PostUsecase) ListPosts(ctx context.Context, actor security.Actor, query corecrud.ListQuery, allAuthors bool) (corecrud.ListResult[*blogpostv1.Post], error) {
	ownerFilter := actor.ID
	if allAuthors {
		admin, err := uc.isSiteAdmin(ctx, actor)
		if err != nil {
			return corecrud.ListResult[*blogpostv1.Post]{}, err
		}
		if admin {
			ownerFilter = ""
		}
	}
	return uc.repo.ListPosts(ctx, query, ownerFilter)
}

func (uc *PostUsecase) UpdatePost(ctx context.Context, actor security.Actor, name blogpostv1.PostName, prepared *corecrud.PreparedUpdate[*blogpostv1.Post]) (*blogpostv1.Post, error) {
	if err := uc.ensureCanManage(ctx, actor, name.Post); err != nil {
		return nil, err
	}
	res := prepared.Resource()
	paths := prepared.WriteMask().GetPaths()
	if slices.Contains(paths, blogpostv1.PostFields.Title.String()) && strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
	}
	var slugOverride string
	if slices.Contains(paths, blogpostv1.PostFields.Slug.String()) {
		slugOverride = NormalizeSlug(res.GetSlug(), "post")
	}

	var categoryID *string
	setCategory := slices.Contains(paths, blogpostv1.PostFields.Category.String())
	if setCategory && res.Category != nil {
		var err error
		categoryID, err = parseCategoryRef(res.GetCategory())
		if err != nil {
			return nil, err
		}
	}

	var tagIDs []string
	setTags := slices.Contains(paths, blogpostv1.PostFields.Tags.String())
	if setTags {
		var err error
		tagIDs, err = parseTagRefs(res.GetTags())
		if err != nil {
			return nil, err
		}
	}

	admin, err := uc.isSiteAdmin(ctx, actor)
	if err != nil {
		return nil, err
	}

	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	updated, searchDoc, err := uc.repo.UpdatePost(ctx, name.Post, prepared, slugOverride, categoryID, setCategory, tagIDs, setTags, admin, newETag)
	if err != nil {
		return nil, err
	}
	if searchDoc != nil {
		if syncErr := uc.search.UpsertPost(ctx, *searchDoc); syncErr != nil {
			uc.log.WarnContext(ctx, "sync updated published post to Meilisearch failed", "post_id", name.Post, "err", syncErr)
		}
	}
	return updated, nil
}

func (uc *PostUsecase) PublishPost(ctx context.Context, actor security.Actor, name blogpostv1.PostName, expectedETag string) (*blogpostv1.Post, error) {
	if err := uc.ensureCanManage(ctx, actor, name.Post); err != nil {
		return nil, err
	}
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	post, searchDoc, err := uc.repo.TransitionStatus(ctx, name.Post, PostStatusPublished, strings.TrimSpace(expectedETag), newETag)
	if err != nil {
		return nil, err
	}
	if searchDoc != nil {
		if syncErr := uc.search.UpsertPost(ctx, *searchDoc); syncErr != nil {
			uc.log.WarnContext(ctx, "sync published post to Meilisearch failed", "post_id", name.Post, "err", syncErr)
		}
	}
	return post, nil
}

func (uc *PostUsecase) ArchivePost(ctx context.Context, actor security.Actor, name blogpostv1.PostName, expectedETag string) (*blogpostv1.Post, error) {
	if err := uc.ensureCanManage(ctx, actor, name.Post); err != nil {
		return nil, err
	}
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	post, _, err := uc.repo.TransitionStatus(ctx, name.Post, PostStatusArchived, strings.TrimSpace(expectedETag), newETag)
	if err != nil {
		return nil, err
	}
	if syncErr := uc.search.DeletePost(ctx, name.Post); syncErr != nil {
		uc.log.WarnContext(ctx, "remove archived post from Meilisearch failed", "post_id", name.Post, "err", syncErr)
	}
	return post, nil
}

func (uc *PostUsecase) DeletePost(ctx context.Context, actor security.Actor, name blogpostv1.PostName, expectedETag string) error {
	if err := uc.ensureCanManage(ctx, actor, name.Post); err != nil {
		return err
	}
	ownerID, err := uc.repo.DeletePost(ctx, name.Post, strings.TrimSpace(expectedETag))
	if err != nil {
		return err
	}
	if syncErr := uc.search.DeletePost(ctx, name.Post); syncErr != nil {
		uc.log.WarnContext(ctx, "remove deleted post from Meilisearch failed", "post_id", name.Post, "err", syncErr)
	}
	if fgaErr := uc.roles.UnbindPost(ctx, uc.siteID, name.Post, ownerID); fgaErr != nil {
		uc.log.WarnContext(ctx, "unbind deleted post OpenFGA tuples failed", "post_id", name.Post, "err", fgaErr)
	}
	return nil
}

func (uc *PostUsecase) RebuildPostIndex(ctx context.Context) (int64, error) {
	docs, err := uc.repo.ListAllPublishedSearchDocs(ctx)
	if err != nil {
		return 0, err
	}
	if err := uc.search.ReplaceAll(ctx, docs); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return int64(len(docs)), nil
}

func (uc *PostUsecase) ListPublicPosts(ctx context.Context, req *blogpostv1.ListPublicPostsRequest) (*blogpostv1.ListPublicPostsResponse, error) {
	items, total, page, pageSize, err := uc.repo.ListPublicPosts(ctx, req)
	if err != nil {
		return nil, err
	}
	return &blogpostv1.ListPublicPostsResponse{
		Posts:     items,
		TotalSize: total,
		Page:      page,
		PageSize:  pageSize,
	}, nil
}

func (uc *PostUsecase) GetPublicPost(ctx context.Context, slug string) (*blogpostv1.GetPublicPostResponse, error) {
	trimmed := strings.TrimSpace(slug)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: slug is required", ErrInvalidArgument)
	}
	return uc.repo.GetPublicPostBySlug(ctx, trimmed)
}

func (uc *PostUsecase) ListArchives(ctx context.Context, categorySlug, tagSlug string) (*blogpostv1.ListArchivesResponse, error) {
	groups, total, err := uc.repo.ListArchives(ctx, strings.TrimSpace(categorySlug), strings.TrimSpace(tagSlug))
	if err != nil {
		return nil, err
	}
	return &blogpostv1.ListArchivesResponse{
		Groups:    groups,
		TotalSize: total,
	}, nil
}

func (uc *PostUsecase) SearchPublicPosts(ctx context.Context, query string, limit int32, categorySlug, tagSlug string) (*blogpostv1.SearchPublicPostsResponse, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return &blogpostv1.SearchPublicPostsResponse{}, nil
	}
	if limit <= 0 {
		limit = 20
	} else if limit > 50 {
		limit = 50
	}
	hits, total, err := uc.search.Search(ctx, trimmed, limit, strings.TrimSpace(categorySlug), strings.TrimSpace(tagSlug))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDownstreamUnavailable, err)
	}
	return &blogpostv1.SearchPublicPostsResponse{
		Hits:           hits,
		EstimatedTotal: total,
	}, nil
}
