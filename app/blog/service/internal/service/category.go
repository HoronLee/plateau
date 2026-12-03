package service

import (
	"context"
	"errors"
	"fmt"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// CategoryService adapts plateau.blog.v1.CategoryServiceServer to biz.CategoryUsecase.
type CategoryService struct {
	blogv1.UnimplementedCategoryServiceServer
	uc   *biz.CategoryUsecase
	plan *corecrud.ResourcePlan[*blogv1.Category]
}

// NewCategoryService constructs CategoryService.
func NewCategoryService(uc *biz.CategoryUsecase) (*CategoryService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog category service: usecase is nil")
	}
	return &CategoryService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Category](blogv1.CategoryCRUDDescriptor()),
	}, nil
}

func (s *CategoryService) CreateCategory(ctx context.Context, req *blogv1.CreateCategoryRequest) (*blogv1.Category, error) {
	if req.GetCategory() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "category is required")
	}
	id, err := resolveResourceID(req.GetCategoryId())
	if err != nil {
		return nil, err
	}
	name := blogv1.NewCategoryName(id)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetCategory())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateCategory(ctx, name, prepared)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *CategoryService) GetCategory(ctx context.Context, req *blogv1.GetCategoryRequest) (*blogv1.Category, error) {
	name, err := blogv1.ParseCategoryName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetCategory(ctx, name)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *CategoryService) ListCategories(ctx context.Context, req *blogv1.ListCategoriesRequest) (*blogv1.ListCategoriesResponse, error) {
	query, err := s.plan.PrepareList(corecrud.ListInput{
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
	return &blogv1.ListCategoriesResponse{
		Categories:    items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *CategoryService) UpdateCategory(ctx context.Context, req *blogv1.UpdateCategoryRequest) (*blogv1.Category, error) {
	if req.GetCategory() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "category is required")
	}
	name, err := blogv1.ParseCategoryName(req.GetCategory().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetCategory(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateCategory(ctx, name, prepared)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *CategoryService) DeleteCategory(ctx context.Context, req *blogv1.DeleteCategoryRequest) (*emptypb.Empty, error) {
	name, err := blogv1.ParseCategoryName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteCategory(ctx, name, req.GetEtag()); err != nil {
		return nil, categoryError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *CategoryService) ListPublicCategories(ctx context.Context, _ *blogv1.ListPublicCategoriesRequest) (*blogv1.ListPublicCategoriesResponse, error) {
	raw, err := s.uc.ListPublicCategories(ctx)
	if err != nil {
		return nil, categoryError(ctx, err)
	}
	items, err := s.plan.ToResponses(raw)
	if err != nil {
		return nil, err
	}
	return &blogv1.ListPublicCategoriesResponse{Categories: items}, nil
}

func categoryError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrCategoryNotFound), errors.Is(err, biz.ErrNotFound):
		return blogv1.ErrorCategoryErrorReasonNotFound("category not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogv1.ErrorCategoryErrorReasonSlugAlreadyExists("category slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrCategoryInUse):
		return blogv1.ErrorCategoryErrorReasonCategoryInUse("category is still referenced by posts").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorCategoryErrorReasonEtagMismatch("category was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
