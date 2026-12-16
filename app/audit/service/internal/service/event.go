package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	"github.com/HoronLee/plateau/app/audit/service/internal/biz"
	corecrud "github.com/Servora-Kit/servora/crud"
	cloudevents "github.com/cloudevents/sdk-go/v2"
)

// EventService adapts gRPC EventService calls and inbound NATS JetStream batches to biz.EventUsecase.
type EventService struct {
	auditv1.UnimplementedEventServiceServer

	uc   *biz.EventUsecase
	plan *corecrud.ResourcePlan[*auditv1.Event]
}

// NewEventService constructs an EventService.
func NewEventService(uc *biz.EventUsecase) (*EventService, error) {
	if uc == nil {
		return nil, fmt.Errorf("audit service: event usecase is nil")
	}
	return &EventService{
		uc:   uc,
		plan: corecrud.MustBuildResourcePlan[*auditv1.Event](auditv1.EventCRUDDescriptor()),
	}, nil
}

// IngestEvents forwards decoded CloudEvents batches from the NATS transport server to the domain usecase.
func (s *EventService) IngestEvents(ctx context.Context, events []cloudevents.Event) error {
	return s.uc.IngestEvents(ctx, events)
}

// GetEvent retrieves a single platform audit event by canonical resource name ("events/{event}").
func (s *EventService) GetEvent(ctx context.Context, req *auditv1.GetEventRequest) (*auditv1.Event, error) {
	if req == nil {
		return nil, auditv1.ErrorEventErrorReasonInvalidArgument("request is required")
	}
	parsed, err := auditv1.ParseEventName(strings.TrimSpace(req.GetName()))
	if err != nil || strings.TrimSpace(parsed.Event) == "" {
		return nil, auditv1.ErrorEventErrorReasonInvalidArgument("invalid event resource name")
	}

	ev, err := s.uc.GetEvent(ctx, parsed.Event)
	if err != nil {
		return nil, eventError(err)
	}
	clean, err := s.plan.ToResponse(ev)
	if err != nil {
		return nil, eventError(err)
	}
	return clean, nil
}

// ListEvents returns a filtered page of platform audit events.
func (s *EventService) ListEvents(ctx context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	if req == nil {
		req = &auditv1.ListEventsRequest{}
	}

	query := biz.ListEventsQuery{
		Category:     req.GetCategory(),
		Service:      req.GetService(),
		EventType:    req.GetEventType(),
		Operation:    req.GetOperation(),
		ActorType:    req.GetActorType(),
		ActorID:      req.GetActorId(),
		ClientID:     req.GetClientId(),
		ResourceType: req.GetResourceType(),
		ResourceName: req.GetResourceName(),
		TraceID:      req.GetTraceId(),
		PageSize:     int(req.GetPageSize()),
		PageToken:    req.GetPageToken(),
	}
	if ts := req.GetStartTime(); ts != nil {
		if !ts.IsValid() {
			return nil, auditv1.ErrorEventErrorReasonInvalidArgument("invalid start_time")
		}
		t := ts.AsTime()
		query.StartTime = &t
	}
	if ts := req.GetEndTime(); ts != nil {
		if !ts.IsValid() {
			return nil, auditv1.ErrorEventErrorReasonInvalidArgument("invalid end_time")
		}
		t := ts.AsTime()
		query.EndTime = &t
	}
	if req.Success != nil {
		v := req.GetSuccess()
		query.Success = &v
	}

	items, nextToken, err := s.uc.ListEvents(ctx, query)
	if err != nil {
		return nil, eventError(err)
	}
	cleanItems, err := s.plan.ToResponses(items)
	if err != nil {
		return nil, eventError(err)
	}

	return &auditv1.ListEventsResponse{
		Events:        cleanItems,
		NextPageToken: nextToken,
	}, nil
}

// ListServices returns distinct producer service identifiers observed in audit storage.
func (s *EventService) ListServices(ctx context.Context, _ *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error) {
	services, err := s.uc.ListServices(ctx)
	if err != nil {
		return nil, eventError(err)
	}
	return &auditv1.ListServicesResponse{Services: services}, nil
}

func eventError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	switch {
	case errors.Is(err, biz.ErrEventNotFound):
		return auditv1.ErrorEventErrorReasonNotFound("audit event not found").WithCause(err)
	case errors.Is(err, biz.ErrInvalidPageToken):
		return auditv1.ErrorEventErrorReasonInvalidPageToken("invalid page token").WithCause(err)
	case errors.Is(err, biz.ErrInvalidArgument):
		return auditv1.ErrorEventErrorReasonInvalidArgument("invalid request argument").WithCause(err)
	case errors.Is(err, biz.ErrStorageUnavailable):
		return auditv1.ErrorEventErrorReasonStorageUnavailable("audit storage unavailable").WithCause(err)
	default:
		return auditv1.ErrorEventErrorReasonUnspecified("internal server error").WithCause(err)
	}
}
