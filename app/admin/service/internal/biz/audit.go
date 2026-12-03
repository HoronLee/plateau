package biz

import (
	"context"
	"errors"
	"fmt"

	auditv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/v1"
)

// ErrInvalidAuditArgument indicates invalid query parameters supplied to AuditUsecase.
var ErrInvalidAuditArgument = errors.New("admin: invalid audit query argument")

// AuditEventRepo abstracts downstream audit.service EventService gRPC operations.
type AuditEventRepo interface {
	ListEvents(ctx context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error)
	GetEvent(ctx context.Context, req *auditv1.GetEventRequest) (*auditv1.Event, error)
	ListServices(ctx context.Context, req *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error)
}

// AuditUsecase orchestrates read-only platform audit event queries for platform administrators.
type AuditUsecase struct {
	repo AuditEventRepo
}

// NewAuditUsecase constructs AuditUsecase backed by AuditEventRepo.
func NewAuditUsecase(repo AuditEventRepo) (*AuditUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("admin audit usecase: repo is nil")
	}
	return &AuditUsecase{repo: repo}, nil
}

// ListEvents validates basic query constraints and delegates pagination/filtering to audit.service.
func (uc *AuditUsecase) ListEvents(ctx context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	if req.GetPageSize() < 0 {
		return nil, fmt.Errorf("%w: page_size must not be negative", ErrInvalidAuditArgument)
	}
	if req.GetStartTime() != nil {
		if err := req.GetStartTime().CheckValid(); err != nil {
			return nil, fmt.Errorf("%w: invalid start_time: %v", ErrInvalidAuditArgument, err)
		}
	}
	if req.GetEndTime() != nil {
		if err := req.GetEndTime().CheckValid(); err != nil {
			return nil, fmt.Errorf("%w: invalid end_time: %v", ErrInvalidAuditArgument, err)
		}
	}
	if req.GetStartTime() != nil && req.GetEndTime() != nil && req.GetStartTime().AsTime().After(req.GetEndTime().AsTime()) {
		return nil, fmt.Errorf("%w: start_time must not be after end_time", ErrInvalidAuditArgument)
	}
	return uc.repo.ListEvents(ctx, req)
}

// GetEvent retrieves one platform audit event by validated resource name.
func (uc *AuditUsecase) GetEvent(ctx context.Context, name auditv1.EventName) (*auditv1.Event, error) {
	formatted, err := name.Format()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidAuditArgument, err)
	}
	return uc.repo.GetEvent(ctx, &auditv1.GetEventRequest{Name: formatted})
}

// ListServices retrieves distinct producer service identifiers for human administrators.
func (uc *AuditUsecase) ListServices(ctx context.Context) ([]string, error) {
	resp, err := uc.repo.ListServices(ctx, &auditv1.ListServicesRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetServices(), nil
}
