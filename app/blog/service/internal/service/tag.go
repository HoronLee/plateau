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

// TagService adapts plateau.blog.v1.TagServiceServer to biz.TagUsecase.
type TagService struct {
	blogv1.UnimplementedTagServiceServer
	uc   *biz.TagUsecase
	plan *corecrud.ResourcePlan[*blogv1.Tag]
}

// NewTagService constructs TagService.
func NewTagService(uc *biz.TagUsecase) (*TagService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog tag service: usecase is nil")
	}
	return &TagService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Tag](blogv1.TagCRUDDescriptor()),
	}, nil
}

func (s *TagService) CreateTag(ctx context.Context, req *blogv1.CreateTagRequest) (*blogv1.Tag, error) {
	if req.GetTag() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "tag is required")
	}
	id, err := resolveResourceID(req.GetTagId())
	if err != nil {
		return nil, err
	}
	name := blogv1.NewTagName(id)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetTag())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateTag(ctx, name, prepared)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *TagService) GetTag(ctx context.Context, req *blogv1.GetTagRequest) (*blogv1.Tag, error) {
	name, err := blogv1.ParseTagName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetTag(ctx, name)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *TagService) ListTags(ctx context.Context, req *blogv1.ListTagsRequest) (*blogv1.ListTagsResponse, error) {
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   "tags",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListTags(ctx, query)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogv1.ListTagsResponse{
		Tags:          items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *TagService) UpdateTag(ctx context.Context, req *blogv1.UpdateTagRequest) (*blogv1.Tag, error) {
	if req.GetTag() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "tag is required")
	}
	name, err := blogv1.ParseTagName(req.GetTag().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetTag(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateTag(ctx, name, prepared)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *TagService) DeleteTag(ctx context.Context, req *blogv1.DeleteTagRequest) (*emptypb.Empty, error) {
	name, err := blogv1.ParseTagName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteTag(ctx, name, req.GetEtag()); err != nil {
		return nil, tagError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *TagService) ListPublicTags(ctx context.Context, _ *blogv1.ListPublicTagsRequest) (*blogv1.ListPublicTagsResponse, error) {
	raw, err := s.uc.ListPublicTags(ctx)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	items, err := s.plan.ToResponses(raw)
	if err != nil {
		return nil, err
	}
	return &blogv1.ListPublicTagsResponse{Tags: items}, nil
}

func tagError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrTagNotFound), errors.Is(err, biz.ErrNotFound):
		return blogv1.ErrorTagErrorReasonNotFound("tag not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogv1.ErrorTagErrorReasonSlugAlreadyExists("tag slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorTagErrorReasonEtagMismatch("tag was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
