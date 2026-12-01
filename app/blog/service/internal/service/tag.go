package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	blogtagv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/tag/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/protobuf/types/known/emptypb"
)

// TagService adapts plateau.blog.tag.v1.TagServiceServer to biz.TagUsecase.
type TagService struct {
	blogtagv1.UnimplementedTagServiceServer
	uc           *biz.TagUsecase
	plan         *corecrud.ResourcePlan[*blogtagv1.Tag]
	listPreparer *corecrud.ListPreparer
}

// NewTagService constructs TagService.
func NewTagService(uc *biz.TagUsecase) (*TagService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog tag service: usecase is nil")
	}
	listPreparer, err := corecrud.NewListPreparer()
	if err != nil {
		return nil, fmt.Errorf("create Tag ListPreparer: %w", err)
	}
	return &TagService{
		uc:           uc,
		plan:         corecrud.MustBuildResourcePlan[*blogtagv1.Tag](blogtagv1.TagCRUDDescriptor()),
		listPreparer: listPreparer,
	}, nil
}

func (s *TagService) CreateTag(ctx context.Context, req *blogtagv1.CreateTagRequest) (*blogtagv1.Tag, error) {
	if req.GetTag() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "tag is required")
	}
	id := strings.TrimSpace(req.GetTagId())
	if id == "" {
		var err error
		id, err = biz.NewID()
		if err != nil {
			return nil, kerrors.InternalServer("ID_GENERATION_FAILED", "failed to generate tag ID").WithCause(err)
		}
	}
	name := blogtagv1.NewTagName(id)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetTag())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateTag(ctx, name, &prepared)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *TagService) GetTag(ctx context.Context, req *blogtagv1.GetTagRequest) (*blogtagv1.Tag, error) {
	name, err := blogtagv1.ParseTagName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetTag(ctx, name)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *TagService) ListTags(ctx context.Context, req *blogtagv1.ListTagsRequest) (*blogtagv1.ListTagsResponse, error) {
	query, err := s.listPreparer.PrepareList(s.plan, corecrud.ListInput{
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
	return &blogtagv1.ListTagsResponse{
		Tags:          items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *TagService) UpdateTag(ctx context.Context, req *blogtagv1.UpdateTagRequest) (*blogtagv1.Tag, error) {
	if req.GetTag() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "tag is required")
	}
	name, err := blogtagv1.ParseTagName(req.GetTag().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetTag(), req.GetUpdateMask(), corecrud.UpdateOptions{
		Etag: req.GetTag().GetEtag(),
	})
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateTag(ctx, name, &prepared)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *TagService) DeleteTag(ctx context.Context, req *blogtagv1.DeleteTagRequest) (*emptypb.Empty, error) {
	name, err := blogtagv1.ParseTagName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteTag(ctx, name, req.GetEtag()); err != nil {
		return nil, tagError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *TagService) ListPublicTags(ctx context.Context, _ *blogtagv1.ListPublicTagsRequest) (*blogtagv1.ListPublicTagsResponse, error) {
	raw, err := s.uc.ListPublicTags(ctx)
	if err != nil {
		return nil, tagError(ctx, err)
	}
	items, err := s.plan.ToResponses(raw)
	if err != nil {
		return nil, err
	}
	return &blogtagv1.ListPublicTagsResponse{Tags: items}, nil
}

func tagError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrTagNotFound), errors.Is(err, biz.ErrNotFound):
		return blogtagv1.ErrorTagErrorReasonNotFound("tag not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogtagv1.ErrorTagErrorReasonSlugAlreadyExists("tag slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogtagv1.ErrorTagErrorReasonEtagMismatch("tag was modified concurrently; refresh and retry").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
