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

// PostService adapts plateau.blog.v1.PostServiceServer to biz.PostUsecase.
type PostService struct {
	blogv1.UnimplementedPostServiceServer
	uc   *biz.PostUsecase
	plan *corecrud.ResourcePlan[*blogv1.Post]
}

// NewPostService constructs PostService.
func NewPostService(uc *biz.PostUsecase) (*PostService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog post service: usecase is nil")
	}
	return &PostService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Post](blogv1.PostCRUDDescriptor()),
	}, nil
}

func (s *PostService) CreatePost(ctx context.Context, req *blogv1.CreatePostRequest) (*blogv1.Post, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetPost() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "post is required")
	}
	postID, err := resolveResourceID(req.GetPostId())
	if err != nil {
		return nil, err
	}
	name := blogv1.NewPostName(postID)
	if err := name.Validate(); err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareCreate(req.GetPost())
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreatePost(ctx, actor, name, prepared)
	if err != nil {
		return nil, postError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *PostService) GetPost(ctx context.Context, req *blogv1.GetPostRequest) (*blogv1.Post, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParsePostName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetPost(ctx, actor, name)
	if err != nil {
		return nil, postError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *PostService) ListPosts(ctx context.Context, req *blogv1.ListPostsRequest) (*blogv1.ListPostsResponse, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   "posts",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListPosts(ctx, actor, query, req.GetAllAuthors())
	if err != nil {
		return nil, postError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogv1.ListPostsResponse{
		Posts:         items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *PostService) UpdatePost(ctx context.Context, req *blogv1.UpdatePostRequest) (*blogv1.Post, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetPost() == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "post is required")
	}
	name, err := blogv1.ParsePostName(req.GetPost().GetName())
	if err != nil {
		return nil, err
	}
	prepared, err := s.plan.PrepareUpdate(req.GetPost(), req.GetUpdateMask())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdatePost(ctx, actor, name, prepared)
	if err != nil {
		return nil, postError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *PostService) PublishPost(ctx context.Context, req *blogv1.PublishPostRequest) (*blogv1.Post, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParsePostName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.PublishPost(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, postError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *PostService) ArchivePost(ctx context.Context, req *blogv1.ArchivePostRequest) (*blogv1.Post, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParsePostName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.ArchivePost(ctx, actor, name, req.GetEtag())
	if err != nil {
		return nil, postError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *PostService) DeletePost(ctx context.Context, req *blogv1.DeletePostRequest) (*emptypb.Empty, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParsePostName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeletePost(ctx, actor, name, req.GetEtag()); err != nil {
		return nil, postError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *PostService) RebuildPostIndex(ctx context.Context, _ *blogv1.RebuildPostIndexRequest) (*blogv1.RebuildPostIndexResponse, error) {
	count, err := s.uc.RebuildPostIndex(ctx)
	if err != nil {
		return nil, postError(ctx, err)
	}
	return &blogv1.RebuildPostIndexResponse{IndexedCount: count}, nil
}

func (s *PostService) ListPublicPosts(ctx context.Context, req *blogv1.ListPublicPostsRequest) (*blogv1.ListPublicPostsResponse, error) {
	res, err := s.uc.ListPublicPosts(ctx, req)
	if err != nil {
		return nil, postError(ctx, err)
	}
	return res, nil
}

func (s *PostService) GetPublicPost(ctx context.Context, req *blogv1.GetPublicPostRequest) (*blogv1.GetPublicPostResponse, error) {
	res, err := s.uc.GetPublicPost(ctx, req.GetSlug())
	if err != nil {
		return nil, postError(ctx, err)
	}
	cleanPost, err := s.plan.ToResponse(res.GetPost())
	if err != nil {
		return nil, err
	}
	res.Post = cleanPost
	return res, nil
}

func (s *PostService) ListArchives(ctx context.Context, req *blogv1.ListArchivesRequest) (*blogv1.ListArchivesResponse, error) {
	res, err := s.uc.ListArchives(ctx, req)
	if err != nil {
		return nil, postError(ctx, err)
	}
	return res, nil
}

func (s *PostService) SearchPublicPosts(ctx context.Context, req *blogv1.SearchPublicPostsRequest) (*blogv1.SearchPublicPostsResponse, error) {
	res, err := s.uc.SearchPublicPosts(ctx, req.GetQuery(), req.GetLimit(), req.GetCategorySlug(), req.GetTagSlug())
	if err != nil {
		return nil, postError(ctx, err)
	}
	return res, nil
}

func postError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return blogv1.ErrorPostErrorReasonNotFound("post not found").WithCause(err)
	case errors.Is(err, biz.ErrCategoryNotFound):
		return blogv1.ErrorPostErrorReasonCategoryNotFound("category not found").WithCause(err)
	case errors.Is(err, biz.ErrTagNotFound):
		return blogv1.ErrorPostErrorReasonTagNotFound("tag not found").WithCause(err)
	case errors.Is(err, biz.ErrSlugAlreadyExists):
		return blogv1.ErrorPostErrorReasonSlugAlreadyExists("post slug already exists").WithCause(err)
	case errors.Is(err, biz.ErrInvalidState):
		return blogv1.ErrorPostErrorReasonInvalidState("invalid post state transition").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorPostErrorReasonEtagMismatch("post was modified concurrently; refresh and retry").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogv1.ErrorPostErrorReasonDownstreamUnavailable("downstream dependency is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
