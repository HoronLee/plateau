package service

import (
	"context"
	"errors"
	"fmt"

	blogattachmentv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/attachment/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	corecrud "github.com/Servora-Kit/plateau/crud"
	"google.golang.org/protobuf/types/known/emptypb"
)

// AttachmentService adapts plateau.blog.attachment.v1.AttachmentServiceServer to biz.AttachmentUsecase.
type AttachmentService struct {
	blogattachmentv1.UnimplementedAttachmentServiceServer
	uc           *biz.AttachmentUsecase
	plan         *corecrud.ResourcePlan[*blogattachmentv1.Attachment]
	listPreparer *corecrud.ListPreparer
}

// NewAttachmentService constructs AttachmentService.
func NewAttachmentService(uc *biz.AttachmentUsecase) (*AttachmentService, error) {
	if uc == nil {
		return nil, fmt.Errorf("blog attachment service: usecase is nil")
	}
	listPreparer, err := corecrud.NewListPreparer()
	if err != nil {
		return nil, fmt.Errorf("create Attachment ListPreparer: %w", err)
	}
	return &AttachmentService{
		uc:           uc,
		plan:         corecrud.MustBuildResourcePlan[*blogattachmentv1.Attachment](blogattachmentv1.AttachmentCRUDDescriptor()),
		listPreparer: listPreparer,
	}, nil
}

func (s *AttachmentService) CreateUploadTicket(
	ctx context.Context,
	req *blogattachmentv1.CreateUploadTicketRequest,
) (*blogattachmentv1.CreateUploadTicketResponse, error) {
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
	req *blogattachmentv1.CompleteAttachmentUploadRequest,
) (*blogattachmentv1.Attachment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogattachmentv1.ParseAttachmentName(req.GetName())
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
	req *blogattachmentv1.GetAttachmentRequest,
) (*blogattachmentv1.Attachment, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogattachmentv1.ParseAttachmentName(req.GetName())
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
	req *blogattachmentv1.ListAttachmentsRequest,
) (*blogattachmentv1.ListAttachmentsResponse, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	query, err := s.listPreparer.PrepareList(s.plan, corecrud.ListInput{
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
	return &blogattachmentv1.ListAttachmentsResponse{
		Attachments:   items,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}

func (s *AttachmentService) DeleteAttachment(
	ctx context.Context,
	req *blogattachmentv1.DeleteAttachmentRequest,
) (*emptypb.Empty, error) {
	actor, err := requireHumanActor(ctx)
	if err != nil {
		return nil, err
	}
	name, err := blogattachmentv1.ParseAttachmentName(req.GetName())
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
		return blogattachmentv1.ErrorAttachmentErrorReasonNotFound("attachment not found").WithCause(err)
	case errors.Is(err, biz.ErrUploadNotCompleted):
		return blogattachmentv1.ErrorAttachmentErrorReasonUploadNotCompleted("attachment upload has not completed in object storage").WithCause(err)
	case errors.Is(err, biz.ErrFileTooLarge):
		return blogattachmentv1.ErrorAttachmentErrorReasonFileTooLarge("attachment exceeds maximum upload size").WithCause(err)
	case errors.Is(err, biz.ErrEtagMismatch):
		return blogattachmentv1.ErrorAttachmentErrorReasonEtagMismatch("attachment was modified concurrently; refresh and retry").WithCause(err)
	case errors.Is(err, biz.ErrDownstreamUnavailable):
		return blogattachmentv1.ErrorAttachmentErrorReasonDownstreamUnavailable("object storage is unavailable").WithCause(err)
	default:
		return localServiceError(ctx, err)
	}
}
