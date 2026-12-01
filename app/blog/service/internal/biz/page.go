package biz

import (
	"context"
	"fmt"
	"slices"
	"strings"

	blogpagev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/page/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
)

var reservedPageSlugs = map[string]struct{}{
	"api":         {},
	"v1":          {},
	"posts":       {},
	"post":        {},
	"categories":  {},
	"category":    {},
	"tags":        {},
	"tag":         {},
	"authors":     {},
	"author":      {},
	"archives":    {},
	"archive":     {},
	"link":        {},
	"studio":      {},
	"rss.xml":     {},
	"atom.xml":    {},
	"sitemap.xml": {},
	"robots.txt":  {},
	"favicon.ico": {},
	"_nuxt":       {},
}

func isReservedPageSlug(slug string) bool {
	_, reserved := reservedPageSlugs[strings.ToLower(strings.TrimSpace(slug))]
	return reserved
}

// PageStatusToProto maps stored page status string to Protobuf enum.
func PageStatusToProto(s string) blogpagev1.PageStatus {
	switch s {
	case PageStatusDraft:
		return blogpagev1.PageStatus_PAGE_STATUS_DRAFT
	case PageStatusPublished:
		return blogpagev1.PageStatus_PAGE_STATUS_PUBLISHED
	default:
		return blogpagev1.PageStatus_PAGE_STATUS_UNSPECIFIED
	}
}

// PageStatusFromProto maps Protobuf PageStatus enum to stored string.
func PageStatusFromProto(st blogpagev1.PageStatus) (string, bool) {
	switch st {
	case blogpagev1.PageStatus_PAGE_STATUS_DRAFT:
		return PageStatusDraft, true
	case blogpagev1.PageStatus_PAGE_STATUS_PUBLISHED:
		return PageStatusPublished, true
	default:
		return "", false
	}
}

// PageCreateParams carries normalized standalone page creation inputs into PageRepo.
type PageCreateParams struct {
	ID              string
	Slug            string
	Title           string
	CoverURI        *string
	Icon            string
	ContentMarkdown string
	ShowInNav       bool
	AllowComment    bool
	SortOrder       int32
	Status          string
	Meta            DerivedContentMeta
	ETag            string
}

// PageRepo persists standalone pages and serves public navigation and slug lookups.
type PageRepo interface {
	CreatePage(ctx context.Context, params PageCreateParams) (*blogpagev1.Page, error)
	GetPage(ctx context.Context, id string) (*blogpagev1.Page, error)
	ListPages(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogpagev1.Page], error)
	UpdatePage(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*blogpagev1.Page], slugOverride, statusOverride, newETag string) (*blogpagev1.Page, error)
	DeletePage(ctx context.Context, id, expectedETag string) error
	ListPublicNavPages(ctx context.Context) ([]*blogpagev1.NavPageItem, error)
	GetPublicPageBySlug(ctx context.Context, slug string) (*blogpagev1.GetPublicPageResponse, error)
}

// PageUsecase manages standalone pages (such as /about or /links guide).
type PageUsecase struct {
	repo PageRepo
}

// NewPageUsecase constructs PageUsecase.
func NewPageUsecase(repo PageRepo) (*PageUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("blog page usecase: repo is nil")
	}
	return &PageUsecase{repo: repo}, nil
}

func normalizeAndValidatePageSlug(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: slug is required", ErrInvalidArgument)
	}
	if isReservedPageSlug(trimmed) {
		return "", ErrReservedSlug
	}
	slug := NormalizeSlug(trimmed, "page")
	if isReservedPageSlug(slug) {
		return "", ErrReservedSlug
	}
	return slug, nil
}

func (uc *PageUsecase) CreatePage(
	ctx context.Context,
	name blogpagev1.PageName,
	prepared *corecrud.PreparedCreate[*blogpagev1.Page],
) (*blogpagev1.Page, error) {
	res := prepared.Resource()
	title := strings.TrimSpace(res.GetTitle())
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalidArgument)
	}
	slug, err := normalizeAndValidatePageSlug(res.GetSlug())
	if err != nil {
		return nil, err
	}

	status := PageStatusDraft
	if res.Status != nil && res.GetStatus() != blogpagev1.PageStatus_PAGE_STATUS_UNSPECIFIED {
		mapped, ok := PageStatusFromProto(res.GetStatus())
		if !ok {
			return nil, fmt.Errorf("%w: invalid page status", ErrInvalidArgument)
		}
		status = mapped
	}

	meta := DeriveContentMeta(res.GetContentMarkdown(), res.GetSummary())
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}
	allowComment := true
	if res.AllowComment != nil {
		allowComment = res.GetAllowComment()
	}
	return uc.repo.CreatePage(ctx, PageCreateParams{
		ID:              name.Page,
		Slug:            slug,
		Title:           title,
		CoverURI:        res.CoverUri,
		Icon:            strings.TrimSpace(res.GetIcon()),
		ContentMarkdown: res.GetContentMarkdown(),
		ShowInNav:       res.GetShowInNav(),
		AllowComment:    allowComment,
		SortOrder:       res.GetSortOrder(),
		Status:          status,
		Meta:            meta,
		ETag:            etag,
	})
}

func (uc *PageUsecase) GetPage(ctx context.Context, name blogpagev1.PageName) (*blogpagev1.Page, error) {
	return uc.repo.GetPage(ctx, name.Page)
}

func (uc *PageUsecase) ListPages(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogpagev1.Page], error) {
	return uc.repo.ListPages(ctx, query)
}

func (uc *PageUsecase) UpdatePage(
	ctx context.Context,
	name blogpagev1.PageName,
	prepared *corecrud.PreparedUpdate[*blogpagev1.Page],
) (*blogpagev1.Page, error) {
	res := prepared.Resource()
	paths := prepared.WriteMask().GetPaths()
	if slices.Contains(paths, blogpagev1.PageFields.Title.String()) && strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
	}

	var slugOverride string
	if slices.Contains(paths, blogpagev1.PageFields.Slug.String()) {
		var err error
		slugOverride, err = normalizeAndValidatePageSlug(res.GetSlug())
		if err != nil {
			return nil, err
		}
	}

	var statusOverride string
	if slices.Contains(paths, blogpagev1.PageFields.Status.String()) {
		if res.Status == nil || res.GetStatus() == blogpagev1.PageStatus_PAGE_STATUS_UNSPECIFIED {
			statusOverride = PageStatusDraft
		} else {
			mapped, ok := PageStatusFromProto(res.GetStatus())
			if !ok {
				return nil, fmt.Errorf("%w: invalid page status", ErrInvalidArgument)
			}
			statusOverride = mapped
		}
	}

	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdatePage(ctx, name.Page, prepared, slugOverride, statusOverride, newETag)
}

func (uc *PageUsecase) DeletePage(ctx context.Context, name blogpagev1.PageName, expectedETag string) error {
	return uc.repo.DeletePage(ctx, name.Page, strings.TrimSpace(expectedETag))
}

func (uc *PageUsecase) ListPublicNavPages(ctx context.Context) ([]*blogpagev1.NavPageItem, error) {
	return uc.repo.ListPublicNavPages(ctx)
}

func (uc *PageUsecase) GetPublicPage(ctx context.Context, slug string) (*blogpagev1.GetPublicPageResponse, error) {
	trimmed := strings.TrimSpace(slug)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: slug is required", ErrInvalidArgument)
	}
	return uc.repo.GetPublicPageBySlug(ctx, trimmed)
}
