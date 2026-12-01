package service

import (
	"context"
	"errors"
	"fmt"

	blogpagev1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/page/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// PageService adapts plateau.blog.page.v1.PageServiceServer to biz.PageUsecase.
type PageService struct {
	blogpagev1.UnimplementedPageServiceServer
	uc           *biz.PageUsecase
	plan         *corecrud.ResourcePlan[*blogpagev1.Page]
	listPreparer *corecrud.ListPreparer
}

// NewPageService constructs PageService.
func NewPageService(uc *biz.PageUsecase) (*PageService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog page service: usecase is nil")
	}
	listPreparer, err := corecrud.NewListPreparer()
	if err != nil {
		return nil, fmt.Errorf("create Page ListPreparer: %w", err)
	}
	return &PageService{
		uc:           uc,
		plan:         corecrud.MustBuildResourcePlan[*blogpagev1.Page](blogpagev1.PageCRUDDescriptor()),
		listPreparer: listPreparer,
	}, nil
}

func (s *PageService) CreatePage(ctx context.Context, req *blogpagev1.CreatePageRequest) (*blogpagev1.Page, error) {
	if req.GetPage() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "page is required")
	}
	pageID, err := resolveResourceID(req.GetPageId())
	if err != nil {
		return nil, err
	}
	name := blogpagev1.NewPageName(pageID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetPage())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreatePage(ctx, name, &prepared)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *PageService) GetPage(ctx context.Context, req *blogpagev1.GetPageRequest) (*blogpagev1.Page, error) {
	name, err := blogpagev1.ParsePageName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetPage(ctx, name)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *PageService) ListPages(ctx context.Context, req *blogpagev1.ListPagesRequest) (*blogpagev1.ListPagesResponse, error) {
	query, err := s.listPreparer.PrepareList(s.plan, corecrud.ListInput{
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
	return &blogpagev1.ListPagesResponse{
		Pages:         items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *PageService) UpdatePage(ctx context.Context, req *blogpagev1.UpdatePageRequest) (*blogpagev1.Page, error) {
	if req.GetPage() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "page is required")
	}
	name, err := blogpagev1.ParsePageName(req.GetPage().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetPage(), req.GetUpdateMask(), corecrud.UpdateOptions{
		Etag: req.GetPage().GetEtag(),
	})
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdatePage(ctx, name, &prepared)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *PageService) DeletePage(ctx context.Context, req *blogpagev1.DeletePageRequest) (*emptypb.Empty, error) {
	name, err := blogpagev1.ParsePageName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeletePage(ctx, name, req.GetEtag()); err != nil {
		return nil, pageError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *PageService) ListPublicNavPages(ctx context.Context, _ *blogpagev1.ListPublicNavPagesRequest) (*blogpagev1.ListPublicNavPagesResponse, error) {
	items, err := s.uc.ListPublicNavPages(ctx)
	if err != nil {
		return nil, pageError(ctx, err)
	}
	return &blogpagev1.ListPublicNavPagesResponse{Items: items}, nil
}

func (s *PageService) GetPublicPage(ctx context.Context, req *blogpagev1.GetPublicPageRequest) (*blogpagev1.GetPublicPageResponse, error) {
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
		return blogpagev1.ErrorPageErrorReasonNotFound("page not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogpagev1.ErrorPageErrorReasonSlugAlreadyExists("page slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrReservedSlug):
		return blogpagev1.ErrorPageErrorReasonReservedSlug("page slug conflicts with reserved blog routes").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogpagev1.ErrorPageErrorReasonEtagMismatch("page was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
