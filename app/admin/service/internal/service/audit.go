package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	adminauditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/audit/v1"
	auditeventpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/event/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	terrors "github.com/Servora-Kit/plateau/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// AuditService implements plateau.admin.audit.v1.AuditServiceHTTPServer.
type AuditService struct {
	adminauditpb.UnimplementedAuditServiceServer
	uc *biz.AuditUsecase
}

// NewAuditService constructs AuditService backed by AuditUsecase.
func NewAuditService(uc *biz.AuditUsecase) (*AuditService, error) {
	if uc == nil {
		return nil, fmt.Errorf("admin audit service: usecase is nil")
	}
	return &AuditService{uc: uc}, nil
}

func (s *AuditService) ListEvents(ctx context.Context, req *adminauditpb.ListEventsRequest) (*adminauditpb.ListEventsResponse, error) {
	var success *bool
	if req != nil {
		success = req.Success
	}
	resp, err := s.uc.ListEvents(ctx, &auditeventpb.ListEventsRequest{
		StartTime:    req.GetStartTime(),
		EndTime:      req.GetEndTime(),
		Category:     req.GetCategory(),
		Service:      req.GetService(),
		EventType:    req.GetEventType(),
		Operation:    req.GetOperation(),
		ActorType:    req.GetActorType(),
		ActorId:      req.GetActorId(),
		ClientId:     req.GetClientId(),
		ResourceType: req.GetResourceType(),
		ResourceName: req.GetResourceName(),
		Success:      success,
		TraceId:      req.GetTraceId(),
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
	})
	if err != nil {
		return nil, auditError(ctx, err)
	}
	return &adminauditpb.ListEventsResponse{
		Events:        resp.GetEvents(),
		NextPageToken: resp.GetNextPageToken(),
	}, nil
}

func (s *AuditService) GetEvent(ctx context.Context, req *adminauditpb.GetEventRequest) (*auditeventpb.Event, error) {
	name, err := auditeventpb.ParseEventName(req.GetName())
	if err != nil {
		return nil, auditError(ctx, err)
	}
	ev, err := s.uc.GetEvent(ctx, name)
	if err != nil {
		return nil, auditError(ctx, err)
	}
	return ev, nil
}

func (s *AuditService) ListServices(ctx context.Context, _ *adminauditpb.ListServicesRequest) (*adminauditpb.ListServicesResponse, error) {
	services, err := s.uc.ListServices(ctx)
	if err != nil {
		return nil, auditError(ctx, err)
	}
	return &adminauditpb.ListServicesResponse{Services: services}, nil
}

func auditError(ctx context.Context, err error) error {
	return terrors.Map(
		ctx,
		err,
		adminauditpb.ErrorAdminAuditErrorReasonDownstreamUnavailable("downstream audit service is temporarily unavailable"),
		func(err error, se *kerrors.Error) *kerrors.Error {
			switch {
			case auditeventpb.IsEventErrorReasonNotFound(err):
				return adminauditpb.ErrorAdminAuditErrorReasonEventNotFound("audit event not found")
			case auditeventpb.IsEventErrorReasonInvalidPageToken(err):
				return adminauditpb.ErrorAdminAuditErrorReasonInvalidPageToken("invalid page_token")
			case errors.Is(err, biz.ErrInvalidAuditArgument):
				msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), biz.ErrInvalidAuditArgument.Error()+":"))
				if msg == "" || msg == biz.ErrInvalidAuditArgument.Error() {
					msg = "invalid audit query argument"
				}
				return adminauditpb.ErrorAdminAuditErrorReasonInvalidArgument("%s", msg)
			case auditeventpb.IsEventErrorReasonInvalidArgument(err),
				se.Code == 400:
				return adminauditpb.ErrorAdminAuditErrorReasonInvalidArgument("%s", terrors.Message(se, "invalid audit query argument"))
			default:
				return nil
			}
		},
	)
}
