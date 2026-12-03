package service

import (
	"context"
	"errors"
	"fmt"

	blogv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"google.golang.org/protobuf/types/known/emptypb"
)

// AttachmentService adapts plateau.blog.v1.AttachmentServiceServer to biz.AttachmentUsecase.
type AttachmentService struct {
	blogv1.UnimplementedAttachmentServiceServer
	uc   *biz.AttachmentUsecase
	plan *corecrud.ResourcePlan[*blogv1.Attachment]
}

// NewAttachmentService constructs AttachmentService.
func NewAttachmentService(uc *biz.AttachmentUsecase) (*AttachmentService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog attachment service: usecase is nil")
	}
	return &AttachmentService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*blogv1.Attachment](blogv1.AttachmentCRUDDescriptor()),
	}, nil
}

func (s *AttachmentService) CreateUploadTicket(
	ctx context.Context,
	req *blogv1.CreateUploadTicketRequest,
) (*blogv1.CreateUploadTicketResponse, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := s.uc.CreateUploadTicket(ctx, actor, req)
	if err != nil {
		return nil, attachmentError(ctx, err)
	}
	clean, err := s.plan.ToResponse(resp.GetAttachment())
	if err != nil {
		return nil, err
	}
	resp.Attachment = clean
	return resp, nil
}

func (s *AttachmentService) CompleteAttachmentUpload(
	ctx context.Context,
	req *blogv1.CompleteAttachmentUploadRequest,
) (*blogv1.Attachment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParseAttachmentName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.CompleteAttachmentUpload(ctx, actor, name)
	if err != nil {
		return nil, attachmentError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *AttachmentService) GetAttachment(
	ctx context.Context,
	req *blogv1.GetAttachmentRequest,
) (*blogv1.Attachment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParseAttachmentName(req.GetName())
	if err != nil {
		return nil, err
	}
	res, err := s.uc.GetAttachment(ctx, actor, name)
	if err != nil {
		return nil, attachmentError(ctx, err)
	}
	return s.plan.ToResponse(res)
}

func (s *AttachmentService) ListAttachments(
	ctx context.Context,
	req *blogv1.ListAttachmentsRequest,
) (*blogv1.ListAttachmentsResponse, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	query, err := s.plan.PrepareList(corecrud.ListInput{
		Collection:   "attachments",
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}
	result, err := s.uc.ListAttachments(ctx, actor, query, req.GetAllAuthors())
	if err != nil {
		return nil, attachmentError(ctx, err)
	}
	items, err := s.plan.ToResponses(result.Items())
	if err != nil {
		return nil, err
	}
	return &blogv1.ListAttachmentsResponse{
		Attachments:   items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *AttachmentService) DeleteAttachment(
	ctx context.Context,
	req *blogv1.DeleteAttachmentRequest,
) (*emptypb.Empty, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogv1.ParseAttachmentName(req.GetName())
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteAttachment(ctx, actor, name, req.GetEtag()); err != nil {
		return nil, attachmentError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func attachmentError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return blogv1.ErrorAttachmentErrorReasonNotFound("attachment not found").WithCause(err)
	case errors.Is(err, biz.ErrUploadNotCompleted):
		return blogv1.ErrorAttachmentErrorReasonUploadNotCompleted("attachment upload has not completed in object storage").WithCause(err)
	case errors.Is(err, biz.ErrFileTooLarge):
		return blogv1.ErrorAttachmentErrorReasonFileTooLarge("attachment exceeds maximum upload size").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogv1.ErrorAttachmentErrorReasonEtagMismatch("attachment was modified concurrently; refresh and retry").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogv1.ErrorAttachmentErrorReasonDownstreamUnavailable("object storage is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
