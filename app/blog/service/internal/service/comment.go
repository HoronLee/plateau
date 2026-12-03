package service

import (
	"context"
	"errors"
	"fmt"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"github.com/Servora-Kit/plateau/security"
	"google.golang.org/protobuf/types/known/emptypb"
)

// CommentService adapts plateau.blog.v1.CommentServiceServer to biz.CommentUsecase.
type CommentService struct {
	blogv1.UnimplementedCommentServiceServer
	uc   *biz.CommentUsecase
	plan *corecrud.ResourcePlan[*blogv1.Comment]
}

// NewCommentService constructs CommentService.
func NewCommentService(uc *biz.CommentUsecase) (*CommentService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog comment service: usecase is nil")
	}
	return &CommentService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Comment](blogv1.CommentCRUDDescriptor()),
	}, nil
}

func (s *CommentService) ListPublicComments(
	ctx context.Context,
	req *blogv1.ListPublicCommentsRequest,
) (*blogv1.ListPublicCommentsResponse, error) {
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
	req *blogv1.SubmitCommentRequest,
) (*blogv1.Comment, error) {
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
	req *blogv1.SubmitAnonymousCommentRequest,
) (*blogv1.Comment, error) {
	_, clientIP, _ := security.ClientMetaFromContext(ctx)
	created, err := s.uc.SubmitAnonymousComment(ctx, clientIP, req)
	if err != nil {
		return nil, commentError(ctx, err)
	}
	return s.plan.ToResponse(created)
}

func (s *CommentService) DeleteComment(
	ctx context.Context,
	req *blogv1.DeleteCommentRequest,
) (*emptypb.Empty, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParseCommentName(req.GetName())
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
	req *blogv1.SetCommentPinnedRequest,
) (*blogv1.Comment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParseCommentName(req.GetName())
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
	req *blogv1.ListStudioCommentsRequest,
) (*blogv1.ListStudioCommentsResponse, error) {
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
		return blogv1.ErrorCommentErrorReasonNotFound("comment not found").WithCause(err)
	case errors.Is(err, biz.ErrTargetNotFound):
		return blogv1.ErrorCommentErrorReasonTargetNotFound("comment target not found").WithCause(err)
	case errors.Is(err, biz.ErrCommentsDisabled):
		return blogv1.ErrorCommentErrorReasonCommentsDisabled("comments are disabled on this page").WithCause(err)
	case errors.Is(err, biz.ErrAnonymousDisabled):
		return blogv1.ErrorCommentErrorReasonAnonymousDisabled("anonymous comments are disabled").WithCause(err)
	case errors.Is(err, biz.ErrRateLimited):
		return blogv1.ErrorCommentErrorReasonRateLimited("too many comments submitted; please wait and try again").WithCause(err)
	case errors.Is(err, biz.ErrInvalidParent):
		return blogv1.ErrorCommentErrorReasonInvalidParent("parent comment does not exist on this target").WithCause(err)
	case errors.Is(err, biz.ErrSpamRejected):
		return blogv1.ErrorCommentErrorReasonSpamRejected("comment submission rejected").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogv1.ErrorCommentErrorReasonDownstreamUnavailable("downstream dependency is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
