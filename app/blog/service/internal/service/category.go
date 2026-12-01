package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	blogcategoryv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/category/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// CategoryService adapts plateau.blog.category.v1.CategoryServiceServer to biz.CategoryUsecase.
type CategoryService struct {
	blogcategoryv1.UnimplementedCategoryServiceServer
	uc           *biz.CategoryUsecase
	plan         *corecrud.ResourcePlan[*blogcategoryv1.Category]
	listPreparer *corecrud.ListPreparer
}

// NewCategoryService constructs CategoryService.
func NewCategoryService(uc *biz.CategoryUsecase) (*CategoryService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog category service: usecase is nil")
	}
	listPreparer, err := corecrud.NewListPreparer()
	if err != nil {
		return nil, fmt.Errorf("create Category ListPreparer: %w", err)
	}
	return &CategoryService{
		uc:           uc,
		plan:         corecrud.MustBuildResourcePlan[*blogcategoryv1.Category](blogcategoryv1.CategoryCRUDDescriptor()),
		listPreparer: listPreparer,
	}, nil
}

func (s *CategoryService) CreateCategory(ctx context.Context, req *blogcategoryv1.CreateCategoryRequest) (*blogcategoryv1.Category, error) {
	if req.GetCategory() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "category is required")
	}
	id := strings.TrimSpace(req.GetCategoryId())
	if id == "" {
		var err error
		id, err = biz.NewID()
		if err != nil {
			return nil, kerrors.InternalServer("ID_GENERATION_FAILED", "failed to generate category ID").WithCause(err)
		}
	}
	name := blogcategoryv1.NewCategoryName(id)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetCategory())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateCategory(ctx, name, &prepared)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *CategoryService) GetCategory(ctx context.Context, req *blogcategoryv1.GetCategoryRequest) (*blogcategoryv1.Category, error) {
	name, err := blogcategoryv1.ParseCategoryName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetCategory(ctx, name)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *CategoryService) ListCategories(ctx context.Context, req *blogcategoryv1.ListCategoriesRequest) (*blogcategoryv1.ListCategoriesResponse, error) {
	query, err := s.listPreparer.PrepareList(s.plan, corecrud.ListInput{
		Collection:   "categories",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListCategories(ctx, query)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogcategoryv1.ListCategoriesResponse{
		Categories:    items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *CategoryService) UpdateCategory(ctx context.Context, req *blogcategoryv1.UpdateCategoryRequest) (*blogcategoryv1.Category, error) {
	if req.GetCategory() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "category is required")
	}
	name, err := blogcategoryv1.ParseCategoryName(req.GetCategory().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetCategory(), req.GetUpdateMask(), corecrud.UpdateOptions{
		Etag: req.GetCategory().GetEtag(),
	})
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateCategory(ctx, name, &prepared)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *CategoryService) DeleteCategory(ctx context.Context, req *blogcategoryv1.DeleteCategoryRequest) (*emptypb.Empty, error) {
	name, err := blogcategoryv1.ParseCategoryName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteCategory(ctx, name, req.GetEtag()); err != nil {
		return nil, categoryError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *CategoryService) ListPublicCategories(ctx context.Context, _ *blogcategoryv1.ListPublicCategoriesRequest) (*blogcategoryv1.ListPublicCategoriesResponse, error) {
	raw, err := s.uc.ListPublicCategories(ctx)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	items, err := s.plan.ToResponses(raw)
	if err != nil {
		return nil, err
	}
	return &blogcategoryv1.ListPublicCategoriesResponse{Categories: items}, nil
}

func categoryError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrCategoryNotFound), errors.Is(err, biz.ErrNotFound):
		return blogcategoryv1.ErrorCategoryErrorReasonNotFound("category not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogcategoryv1.ErrorCategoryErrorReasonSlugAlreadyExists("category slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrCategoryInUse):
		return blogcategoryv1.ErrorCategoryErrorReasonCategoryInUse("category is still referenced by posts").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogcategoryv1.ErrorCategoryErrorReasonEtagMismatch("category was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
