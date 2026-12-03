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

// PageService adapts plateau.blog.v1.PageServiceServer to biz.PageUsecase.
type PageService struct {
	blogv1.UnimplementedPageServiceServer
	uc   *biz.PageUsecase
	plan *corecrud.ResourcePlan[*blogv1.Page]
}

// NewPageService constructs PageService.
func NewPageService(uc *biz.PageUsecase) (*PageService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog page service: usecase is nil")
	}
	return &PageService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Page](blogv1.PageCRUDDescriptor()),
	}, nil
}

func (s *PageService) CreatePage(ctx context.Context, req *blogv1.CreatePageRequest) (*blogv1.Page, error) {
	if req.GetPage() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "page is required")
	}
	pageID, err := resolveResourceID(req.GetPageId())
	if err != nil {
		return nil, err
	}
	name := blogv1.NewPageName(pageID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetPage())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreatePage(ctx, name, prepared)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *PageService) GetPage(ctx context.Context, req *blogv1.GetPageRequest) (*blogv1.Page, error) {
	name, err := blogv1.ParsePageName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetPage(ctx, name)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *PageService) ListPages(ctx context.Context, req *blogv1.ListPagesRequest) (*blogv1.ListPagesResponse, error) {
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   "pages",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListPages(ctx, query)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogv1.ListPagesResponse{
		Pages:         items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *PageService) UpdatePage(ctx context.Context, req *blogv1.UpdatePageRequest) (*blogv1.Page, error) {
	if req.GetPage() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "page is required")
	}
	name, err := blogv1.ParsePageName(req.GetPage().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetPage(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdatePage(ctx, name, prepared)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *PageService) DeletePage(ctx context.Context, req *blogv1.DeletePageRequest) (*emptypb.Empty, error) {
	name, err := blogv1.ParsePageName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeletePage(ctx, name, req.GetEtag()); err != nil {
		return nil, pageError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *PageService) ListPublicNavPages(ctx context.Context, _ *blogv1.ListPublicNavPagesRequest) (*blogv1.ListPublicNavPagesResponse, error) {
	items, err := s.uc.ListPublicNavPages(ctx)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return &blogv1.ListPublicNavPagesResponse{Items: items}, nil
}

func (s *PageService) GetPublicPage(ctx context.Context, req *blogv1.GetPublicPageRequest) (*blogv1.GetPublicPageResponse, error) {
	res, err := s.uc.GetPublicPage(ctx, req.GetSlug())
	if err != nil {
		return nil, pageError(ctx, err)
	}
	clean, err := s.plan.ToResponse(res.GetPage())
	if err != nil {
		return nil, err
	}
	res.Page = clean
	return res, nil
}

func pageError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return blogv1.ErrorPageErrorReasonNotFound("page not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogv1.ErrorPageErrorReasonSlugAlreadyExists("page slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrReservedSlug):
		return blogv1.ErrorPageErrorReasonReservedSlug("page slug conflicts with reserved blog routes").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorPageErrorReasonEtagMismatch("page was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
