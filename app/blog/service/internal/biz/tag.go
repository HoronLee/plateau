package biz

import (
	"context"
	"fmt"
	"slices"
	"strings"

	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
)

// TagRepo persists site tags and computes published post counts.
type TagRepo interface {
	CreateTag(ctx context.Context, id, slug, displayName, etag string) (*blogtagv1.Tag, error)
	GetTag(ctx context.Context, id string) (*blogtagv1.Tag, error)
	ListTags(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogtagv1.Tag], error)
	UpdateTag(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*blogtagv1.Tag], slugOverride, newETag string) (*blogtagv1.Tag, error)
	DeleteTag(ctx context.Context, id, expectedETag string) error
	ListPublicTags(ctx context.Context) ([]*blogtagv1.Tag, error)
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

func (uc *TagUsecase) CreateTag(ctx context.Context, name blogtagv1.TagName, prepared *corecrud.PreparedCreate[*blogtagv1.Tag]) (*blogtagv1.Tag, error) {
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
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateTag(ctx, name.Tag, slug, displayName, etag)
}

func (uc *TagUsecase) GetTag(ctx context.Context, name blogtagv1.TagName) (*blogtagv1.Tag, error) {
	return uc.repo.GetTag(ctx, name.Tag)
}

func (uc *TagUsecase) ListTags(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogtagv1.Tag], error) {
	return uc.repo.ListTags(ctx, query)
}

func (uc *TagUsecase) UpdateTag(ctx context.Context, name blogtagv1.TagName, prepared *corecrud.PreparedUpdate[*blogtagv1.Tag]) (*blogtagv1.Tag, error) {
	res := prepared.Resource()
	paths := prepared.WriteMask().GetPaths()
	if slices.Contains(paths, blogtagv1.TagFields.DisplayName.String()) && strings.TrimSpace(res.GetDisplayName()) == "" {
		return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidArgument)
	}
	var slugOverride string
	if slices.Contains(paths, blogtagv1.TagFields.Slug.String()) {
		slugOverride = NormalizeSlug(res.GetSlug(), "tag")
	}
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateTag(ctx, name.Tag, prepared, slugOverride, newETag)
}

func (uc *TagUsecase) DeleteTag(ctx context.Context, name blogtagv1.TagName, expectedETag string) error {
	return uc.repo.DeleteTag(ctx, name.Tag, strings.TrimSpace(expectedETag))
}

func (uc *TagUsecase) ListPublicTags(ctx context.Context) ([]*blogtagv1.Tag, error) {
	return uc.repo.ListPublicTags(ctx)
}
