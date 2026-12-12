package biz

import (
	"context"
	"fmt"
	"strings"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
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

// PageStatusFromStorage maps stored page status string to Protobuf enum.
func PageStatusFromStorage(s string) (blogv1.PageStatus, error) {
	switch s {
	case PageStatusDraft:
		return blogv1.PageStatus_PAGE_STATUS_DRAFT, nil
	case PageStatusPublished:
		return blogv1.PageStatus_PAGE_STATUS_PUBLISHED, nil
	default:
		return blogv1.PageStatus_PAGE_STATUS_UNSPECIFIED, fmt.Errorf("unknown stored page status %q", s)
	}
}

// PageStatusToStorage maps Protobuf PageStatus enum to stored string.
func PageStatusToStorage(st blogv1.PageStatus) (string, error) {
	switch st {
	case blogv1.PageStatus_PAGE_STATUS_DRAFT:
		return PageStatusDraft, nil
	case blogv1.PageStatus_PAGE_STATUS_PUBLISHED:
		return PageStatusPublished, nil
	default:
		return "", fmt.Errorf("%w: invalid page status", ErrInvalidArgument)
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
	CreatePage(ctx context.Context, params PageCreateParams) (*blogv1.Page, error)
	GetPage(ctx context.Context, id string) (*blogv1.Page, error)
	ListPages(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.Page], error)
	UpdatePage(ctx context.Context, id string, prepared corecrud.PreparedUpdate[*blogv1.Page], slugOverride, statusOverride, newETag string) (*blogv1.Page, error)
	DeletePage(ctx context.Context, id, expectedETag string) error
	ListPublicNavPages(ctx context.Context) ([]*blogv1.NavPageItem, error)
	GetPublicPageBySlug(ctx context.Context, slug string) (*blogv1.GetPublicPageResponse, error)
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
	name blogv1.PageName,
	prepared corecrud.PreparedCreate[*blogv1.Page],
) (*blogv1.Page, error) {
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
	if res.Status != nil && res.GetStatus() != blogv1.PageStatus_PAGE_STATUS_UNSPECIFIED {
		mapped, err := PageStatusToStorage(res.GetStatus())
		if err != nil {
			return nil, err
		}
		status = mapped
	}

	meta := DeriveContentMeta(res.GetContentMarkdown(), res.GetSummary())
	etag, err := corecrud.NewETag()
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

func (uc *PageUsecase) GetPage(ctx context.Context, name blogv1.PageName) (*blogv1.Page, error) {
	return uc.repo.GetPage(ctx, name.Page)
}

func (uc *PageUsecase) ListPages(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.Page], error) {
	return uc.repo.ListPages(ctx, query)
}

func (uc *PageUsecase) UpdatePage(
	ctx context.Context,
	name blogv1.PageName,
	prepared corecrud.PreparedUpdate[*blogv1.Page],
) (*blogv1.Page, error) {
	res := prepared.Resource()
	if prepared.Has(blogv1.PageUpdateFields.Title) && strings.TrimSpace(res.GetTitle()) == "" {
		return nil, fmt.Errorf("%w: title cannot be empty", ErrInvalidArgument)
	}

	var slugOverride string
	if prepared.Has(blogv1.PageUpdateFields.Slug) {
		var err error
		slugOverride, err = normalizeAndValidatePageSlug(res.GetSlug())
		if err != nil {
			return nil, err
		}
	}

	var statusOverride string
	if prepared.Has(blogv1.PageUpdateFields.Status) {
		if res.Status == nil || res.GetStatus() == blogv1.PageStatus_PAGE_STATUS_UNSPECIFIED {
			statusOverride = PageStatusDraft
		} else {
			mapped, err := PageStatusToStorage(res.GetStatus())
			if err != nil {
				return nil, err
			}
			statusOverride = mapped
		}
	}

	newETag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdatePage(ctx, name.Page, prepared, slugOverride, statusOverride, newETag)
}

func (uc *PageUsecase) DeletePage(ctx context.Context, name blogv1.PageName, expectedETag string) error {
	return uc.repo.DeletePage(ctx, name.Page, strings.TrimSpace(expectedETag))
}

func (uc *PageUsecase) ListPublicNavPages(ctx context.Context) ([]*blogv1.NavPageItem, error) {
	return uc.repo.ListPublicNavPages(ctx)
}

func (uc *PageUsecase) GetPublicPage(ctx context.Context, slug string) (*blogv1.GetPublicPageResponse, error) {
	trimmed := strings.TrimSpace(slug)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: slug is required", ErrInvalidArgument)
	}
	return uc.repo.GetPublicPageBySlug(ctx, trimmed)
}
