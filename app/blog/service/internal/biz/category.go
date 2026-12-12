package biz

import (
	"context"
	"fmt"
	"strings"

	blogv1 "github.com/HoronLee/plateau/api/gen/go/plateau/blog/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
)

// CategoryRepo persists site categories and computes published post counts.
type CategoryRepo interface {
	CreateCategory(ctx context.Context, id, slug, displayName string, description *string, sortOrder int32, etag string) (*blogv1.Category, error)
	GetCategory(ctx context.Context, id string) (*blogv1.Category, error)
	ListCategories(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.Category], error)
	UpdateCategory(ctx context.Context, id string, prepared corecrud.PreparedUpdate[*blogv1.Category], slugOverride, newETag string) (*blogv1.Category, error)
	DeleteCategory(ctx context.Context, id, expectedETag string) error
	ListPublicCategories(ctx context.Context) ([]*blogv1.Category, error)
}

// CategoryUsecase manages studio categories and public category listings.
type CategoryUsecase struct {
	repo CategoryRepo
}

// NewCategoryUsecase constructs CategoryUsecase.
func NewCategoryUsecase(repo CategoryRepo) (*CategoryUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("blog category usecase: repo is nil")
	}
	return &CategoryUsecase{repo: repo}, nil
}

func (uc *CategoryUsecase) CreateCategory(ctx context.Context, name blogv1.CategoryName, prepared corecrud.PreparedCreate[*blogv1.Category]) (*blogv1.Category, error) {
	res := prepared.Resource()
	displayName := strings.TrimSpace(res.GetDisplayName())
	if displayName == "" {
		return nil, fmt.Errorf("%w: display_name is required", ErrInvalidArgument)
	}
	slugSource := res.GetSlug()
	if strings.TrimSpace(slugSource) == "" {
		slugSource = displayName
	}
	slug := NormalizeSlug(slugSource, "cat")
	etag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateCategory(ctx, name.Category, slug, displayName, res.Description, res.GetSortOrder(), etag)
}

func (uc *CategoryUsecase) GetCategory(ctx context.Context, name blogv1.CategoryName) (*blogv1.Category, error) {
	return uc.repo.GetCategory(ctx, name.Category)
}

func (uc *CategoryUsecase) ListCategories(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogv1.Category], error) {
	return uc.repo.ListCategories(ctx, query)
}

func (uc *CategoryUsecase) UpdateCategory(ctx context.Context, name blogv1.CategoryName, prepared corecrud.PreparedUpdate[*blogv1.Category]) (*blogv1.Category, error) {
	res := prepared.Resource()
	if prepared.Has(blogv1.CategoryUpdateFields.DisplayName) && strings.TrimSpace(res.GetDisplayName()) == "" {
		return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidArgument)
	}
	var slugOverride string
	if prepared.Has(blogv1.CategoryUpdateFields.Slug) {
		slugOverride = NormalizeSlug(res.GetSlug(), "cat")
	}
	newETag, err := corecrud.NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateCategory(ctx, name.Category, prepared, slugOverride, newETag)
}

func (uc *CategoryUsecase) DeleteCategory(ctx context.Context, name blogv1.CategoryName, expectedETag string) error {
	return uc.repo.DeleteCategory(ctx, name.Category, strings.TrimSpace(expectedETag))
}

func (uc *CategoryUsecase) ListPublicCategories(ctx context.Context) ([]*blogv1.Category, error) {
	return uc.repo.ListPublicCategories(ctx)
}
