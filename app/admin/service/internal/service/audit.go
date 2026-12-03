package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	auditv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	terrors "github.com/Servora-Kit/plateau/transport/errors"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

// AuditService implements plateau.admin.v1.AuditServiceHTTPServer.
type AuditService struct {
	adminv1.UnimplementedAuditServiceServer
	uc *biz.AuditUsecase
}

// NewAuditService constructs AuditService backed by AuditUsecase.
func NewAuditService(uc *biz.AuditUsecase) (*AuditService, error) {
	if uc == nil {
		return nil, fmt.Errorf("admin audit service: usecase is nil")
	}
	return &AuditService{uc: uc}, nil
}

func (s *AuditService) ListEvents(ctx context.Context, req *adminv1.ListEventsRequest) (*adminv1.ListEventsResponse, error) {
	var success *bool
	if req != nil {
		success = req.Success
	}
	resp, err := s.uc.ListEvents(ctx, &auditv1.ListEventsRequest{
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
	return &adminv1.ListEventsResponse{
		Events:        resp.GetEvents(),
		NextPageToken: resp.GetNextPageToken(),
	}, nil
}

func (s *AuditService) GetEvent(ctx context.Context, req *adminv1.GetEventRequest) (*auditv1.Event, error) {
	name, err := auditv1.ParseEventName(req.GetName())
	if err != nil {
		return nil, auditError(ctx, err)
	}
	ev, err := s.uc.GetEvent(ctx, name)
	if err != nil {
		return nil, auditError(ctx, err)
	}
	return ev, nil
}

func (s *AuditService) ListServices(ctx context.Context, _ *adminv1.ListServicesRequest) (*adminv1.ListServicesResponse, error) {
	services, err := s.uc.ListServices(ctx)
	if err != nil {
		return nil, auditError(ctx, err)
	}
	return &adminv1.ListServicesResponse{Services: services}, nil
}

func auditError(ctx context.Context, err error) error {
	return terrors.Map(
		ctx,
		err,
		adminv1.ErrorAdminAuditErrorReasonDownstreamUnavailable("downstream audit service is temporarily unavailable"),
		func(err error, se *kerrors.Error) *kerrors.Error {
			switch {
			case auditv1.IsEventErrorReasonNotFound(err):
				return adminv1.ErrorAdminAuditErrorReasonEventNotFound("audit event not found")
			case auditv1.IsEventErrorReasonInvalidPageToken(err):
				return adminv1.ErrorAdminAuditErrorReasonInvalidPageToken("invalid page_token")
			case errors.Is(err, biz.ErrInvalidAuditArgument):
				msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), biz.ErrInvalidAuditArgument.Error()+":"))
				if msg == "" || msg == biz.ErrInvalidAuditArgument.Error() {
					msg = "invalid audit query argument"
				}
				return adminv1.ErrorAdminAuditErrorReasonInvalidArgument("%s", msg)
			case auditv1.IsEventErrorReasonInvalidArgument(err),
				se.Code == 400:
				return adminv1.ErrorAdminAuditErrorReasonInvalidArgument("%s", terrors.Message(se, "invalid audit query argument"))
			default:
				return nil
			}
		},
	)
}
