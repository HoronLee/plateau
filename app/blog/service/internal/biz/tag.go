package biz

import (
	"context"
	"fmt"
	"strings"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// TagRepo persists site tags and computes published post counts.
type TagRepo interface {
	CreateTag(ctx context.Context, id, slug, displayName, etag string) (*blogv1.Tag, error)
	GetTag(ctx context.Context, id string) (*blogv1.Tag, error)
	ListTags(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.Tag], error)
	UpdateTag(ctx context.Context, id string, prepared corecrud.PreparedUpdate[*blogv1.Tag], slugOverride, newETag string) (*blogv1.Tag, error)
	DeleteTag(ctx context.Context, id, expectedETag string) error
	ListPublicTags(ctx context.Context) ([]*blogv1.Tag, error)
}

// TagUsecase manages studio tags and public tag listings.
type TagUsecase struct {
	repo TagRepo
}

// NewTagUsecase constructs TagUsecase.
func NewTagUsecase(repo TagRepo) (*TagUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("blog tag usecase: repo is nil")
	}
	return &TagUsecase{repo: repo}, nil
}

func (uc *TagUsecase) CreateTag(ctx context.Context, name blogv1.TagName, prepared corecrud.PreparedCreate[*blogv1.Tag]) (*blogv1.Tag, error) {
	res := prepared.Resource()
	displayName := strings.TrimSpace(res.GetDisplayName())
	if displayName == "" {
		return nil, fmt.Errorf("%w: display_name is required", ErrInvalidArgument)
	}
	slugSource := res.GetSlug()
	if strings.TrimSpace(slugSource) == "" {
		slugSource = displayName
	}
	slug := NormalizeSlug(slugSource, "tag")
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateTag(ctx, name.Tag, slug, displayName, etag)
}

func (uc *TagUsecase) GetTag(ctx context.Context, name blogv1.TagName) (*blogv1.Tag, error) {
	return uc.repo.GetTag(ctx, name.Tag)
}

func (uc *TagUsecase) ListTags(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.Tag], error) {
	return uc.repo.ListTags(ctx, query)
}

func (uc *TagUsecase) UpdateTag(ctx context.Context, name blogv1.TagName, prepared corecrud.PreparedUpdate[*blogv1.Tag]) (*blogv1.Tag, error) {
	res := prepared.Resource()
	if prepared.Has(blogv1.TagUpdateFields.DisplayName) && strings.TrimSpace(res.GetDisplayName()) == "" {
		return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidArgument)
	}
	var slugOverride string
	if prepared.Has(blogv1.TagUpdateFields.Slug) {
		slugOverride = NormalizeSlug(res.GetSlug(), "tag")
	}
	newETag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateTag(ctx, name.Tag, prepared, slugOverride, newETag)
}

func (uc *TagUsecase) DeleteTag(ctx context.Context, name blogv1.TagName, expectedETag string) error {
	return uc.repo.DeleteTag(ctx, name.Tag, strings.TrimSpace(expectedETag))
}

func (uc *TagUsecase) ListPublicTags(ctx context.Context) ([]*blogv1.Tag, error) {
	return uc.repo.ListPublicTags(ctx)
}
