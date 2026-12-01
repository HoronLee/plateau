package biz

import (
	"context"
	"fmt"
	"slices"
	"strings"

	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	corecrud "github.com/Servora-Kit/plateau/crud"
)

// CategoryRepo persists site categories and computes published post counts.
type CategoryRepo interface {
	CreateCategory(ctx context.Context, id, slug, displayName string, description *string, sortOrder int32, etag string) (*blogcategoryv1.Category, error)
	GetCategory(ctx context.Context, id string) (*blogcategoryv1.Category, error)
	ListCategories(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogcategoryv1.Category], error)
	UpdateCategory(ctx context.Context, id string, prepared *corecrud.PreparedUpdate[*blogcategoryv1.Category], slugOverride, newETag string) (*blogcategoryv1.Category, error)
	DeleteCategory(ctx context.Context, id, expectedETag string) error
	ListPublicCategories(ctx context.Context) ([]*blogcategoryv1.Category, error)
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

func (uc *CategoryUsecase) CreateCategory(ctx context.Context, name blogcategoryv1.CategoryName, prepared *corecrud.PreparedCreate[*blogcategoryv1.Category]) (*blogcategoryv1.Category, error) {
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
	etag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.CreateCategory(ctx, name.Category, slug, displayName, res.Description, res.GetSortOrder(), etag)
}

func (uc *CategoryUsecase) GetCategory(ctx context.Context, name blogcategoryv1.CategoryName) (*blogcategoryv1.Category, error) {
	return uc.repo.GetCategory(ctx, name.Category)
}

func (uc *CategoryUsecase) ListCategories(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*blogcategoryv1.Category], error) {
	return uc.repo.ListCategories(ctx, query)
}

func (uc *CategoryUsecase) UpdateCategory(ctx context.Context, name blogcategoryv1.CategoryName, prepared *corecrud.PreparedUpdate[*blogcategoryv1.Category]) (*blogcategoryv1.Category, error) {
	res := prepared.Resource()
	paths := prepared.WriteMask().GetPaths()
	if slices.Contains(paths, blogcategoryv1.CategoryFields.DisplayName.String()) && strings.TrimSpace(res.GetDisplayName()) == "" {
		return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidArgument)
	}
	var slugOverride string
	if slices.Contains(paths, blogcategoryv1.CategoryFields.Slug.String()) {
		slugOverride = NormalizeSlug(res.GetSlug(), "cat")
	}
	newETag, err := NewETag()
	if err != nil {
		return nil, err
	}
	return uc.repo.UpdateCategory(ctx, name.Category, prepared, slugOverride, newETag)
}

func (uc *CategoryUsecase) DeleteCategory(ctx context.Context, name blogcategoryv1.CategoryName, expectedETag string) error {
	return uc.repo.DeleteCategory(ctx, name.Category, strings.TrimSpace(expectedETag))
}

func (uc *CategoryUsecase) ListPublicCategories(ctx context.Context) ([]*blogcategoryv1.Category, error) {
	return uc.repo.ListPublicCategories(ctx)
}
