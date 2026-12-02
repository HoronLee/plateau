package service

import (
	"context"
	"errors"
	"fmt"

	blogcommentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/comment/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"google.golang.org/protobuf/types/known/emptypb"
)

// CommentService adapts plateau.blog.comment.v1.CommentServiceServer to biz.CommentUsecase.
type CommentService struct {
	blogcommentv1.UnimplementedCommentServiceServer
	uc   *biz.CommentUsecase
	plan *corecrud.ResourcePlan[*blogcommentv1.Comment]
}

// NewCommentService constructs CommentService.
func NewCommentService(uc *biz.CommentUsecase) (*CommentService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog comment service: usecase is nil")
	}
	return &CommentService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogcommentv1.Comment](blogcommentv1.CommentCRUDDescriptor()),
	}, nil
}

func (s *CommentService) ListPublicComments(
	ctx context.Context,
	req *blogcommentv1.ListPublicCommentsRequest,
) (*blogcommentv1.ListPublicCommentsResponse, error) {
	res, err := s.uc.ListPublicComments(ctx, req)
	if err != nil {
		return nil, commentError(ctx, err)
	}
	items, err := s.plan.ToResponses(res.GetComments())
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if len(item.GetReplies()) > 0 {
			replies, err := s.plan.ToResponses(item.GetReplies())
			if err != nil {
				return nil, err
			}
			item.Replies = replies
		}
	}
	res.Comments = items
	return res, nil
}

func (s *CommentService) SubmitComment(
	ctx context.Context,
	req *blogcommentv1.SubmitCommentRequest,
) (*blogcommentv1.Comment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	_, clientIP, _ := security.ClientMetaFromContext(ctx)
	created, err := s.uc.SubmitComment(ctx, actor, clientIP, req)
	if err != nil {
		return nil, commentError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *CommentService) SubmitAnonymousComment(
	ctx context.Context,
	req *blogcommentv1.SubmitAnonymousCommentRequest,
) (*blogcommentv1.Comment, error) {
	_, clientIP, _ := security.ClientMetaFromContext(ctx)
	created, err := s.uc.SubmitAnonymousComment(ctx, clientIP, req)
	if err != nil {
		return nil, commentError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *CommentService) DeleteComment(
	ctx context.Context,
	req *blogcommentv1.DeleteCommentRequest,
) (*emptypb.Empty, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogcommentv1.ParseCommentName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteComment(ctx, actor, name); err != nil {
		return nil, commentError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func (s *CommentService) SetCommentPinned(
	ctx context.Context,
	req *blogcommentv1.SetCommentPinnedRequest,
) (*blogcommentv1.Comment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogcommentv1.ParseCommentName(req.GetName())
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.SetCommentPinned(ctx, actor, name, req.GetPinned())
	if err != nil {
		return nil, commentError(ctx, err)
	}
	return s.plan.ToResponse(updated)
}

func (s *CommentService) ListStudioComments(
	ctx context.Context,
	req *blogcommentv1.ListStudioCommentsRequest,
) (*blogcommentv1.ListStudioCommentsResponse, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.uc.ListStudioComments(ctx, actor, req)
	if err != nil {
		return nil, commentError(ctx, err)
	}
	for _, sc := range res.GetComments() {
		if sc.GetComment() != nil {
			clean, err := s.plan.ToResponse(sc.GetComment())
			if err != nil {
				return nil, err
			}
			sc.Comment = clean
		}
	}
	return res, nil
}

func commentError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return blogcommentv1.ErrorCommentErrorReasonNotFound("comment not found").WithCause(err)
	case errors.Is(err, biz.ErrTargetNotFound):
		return blogcommentv1.ErrorCommentErrorReasonTargetNotFound("comment target not found").WithCause(err)
	case errors.Is(err, biz.ErrCommentsDisabled):
		return blogcommentv1.ErrorCommentErrorReasonCommentsDisabled("comments are disabled on this page").WithCause(err)
	case errors.Is(err, biz.ErrAnonymousDisabled):
		return blogcommentv1.ErrorCommentErrorReasonAnonymousDisabled("anonymous comments are disabled").WithCause(err)
	case errors.Is(err, biz.ErrRateLimited):
		return blogcommentv1.ErrorCommentErrorReasonRateLimited("too many comments submitted; please wait and try again").WithCause(err)
	case errors.Is(err, biz.ErrInvalidParent):
		return blogcommentv1.ErrorCommentErrorReasonInvalidParent("parent comment does not exist on this target").WithCause(err)
	case errors.Is(err, biz.ErrSpamRejected):
		return blogcommentv1.ErrorCommentErrorReasonSpamRejected("comment submission rejected").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogcommentv1.ErrorCommentErrorReasonDownstreamUnavailable("downstream dependency is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
