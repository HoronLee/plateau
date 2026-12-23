package biz

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	"github.com/HoronLee/plateau/security/audit"
	crudpb "github.com/Servora-Kit/servora/api/go/servora/crud/v1"
	securityauditpb "github.com/Servora-Kit/servora/api/go/servora/security/audit/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	cetypes "github.com/cloudevents/sdk-go/v2/types"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// AuditCategoryToStorage converts a Protobuf AuditCategory enum to its ClickHouse string representation.
func AuditCategoryToStorage(category securityauditpb.AuditCategory) (string, error) {
	switch category {
	case securityauditpb.AuditCategory_AUDIT_CATEGORY_UNSPECIFIED:
		return "", nil
	case securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN:
		return audit.CategoryAuthn, nil
	case securityauditpb.AuditCategory_AUDIT_CATEGORY_RESOURCE:
		return audit.CategoryResource, nil
	case securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHZ:
		return audit.CategoryAuthz, nil
	default:
		return "", ErrInvalidArgument
	}
}

// AuditCategoryFromStorage converts a stored or CloudEvents category string to its Protobuf enum.
func AuditCategoryFromStorage(raw string) (securityauditpb.AuditCategory, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case audit.CategoryAuthn:
		return securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, nil
	case audit.CategoryResource:
		return securityauditpb.AuditCategory_AUDIT_CATEGORY_RESOURCE, nil
	case audit.CategoryAuthz:
		return securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHZ, nil
	default:
		return securityauditpb.AuditCategory_AUDIT_CATEGORY_UNSPECIFIED, nil
	}
}

// ListEventsQuery carries caller-supplied list parameters before pagination token decoding.
type ListEventsQuery struct {
	StartTime    *time.Time
	EndTime      *time.Time
	Category     securityauditpb.AuditCategory
	Service      string
	EventType    string
	Operation    string
	ActorType    string
	ActorID      string
	ClientID     string
	ResourceType string
	ResourceName string
	Success      *bool
	TraceID      string
	PageSize     int
	PageToken    string
}

// EventRepo defines the persistence port owned by biz and implemented by data.
type EventRepo interface {
	SaveBatch(ctx context.Context, events []*auditv1.Event) error
	GetByID(ctx context.Context, eventID string) (*auditv1.Event, error)
	List(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error)
	ListServices(ctx context.Context) ([]string, error)
}

// EventUsecase coordinates CloudEvents ingestion projection and read-only event retrieval.
type EventUsecase struct {
	repo EventRepo
	plan *corecrud.ResourcePlan[*auditv1.Event]
	log  *slog.Logger
}

// NewEventUsecase constructs an EventUsecase.
func NewEventUsecase(repo EventRepo, l *slog.Logger) (*EventUsecase, error) {
	if repo == nil {
		return nil, fmt.Errorf("audit biz: event repository is nil")
	}
	plan, err := corecrud.BuildResourcePlan[*auditv1.Event](
		auditv1.EventCRUDDescriptor(),
		corecrud.WithPageSize(defaultPageSize, maxPageSize),
	)
	if err != nil {
		return nil, fmt.Errorf("audit biz: build Event ResourcePlan: %w", err)
	}
	if l == nil {
		l = slog.Default()
	}
	return &EventUsecase{
		repo: repo,
		plan: plan,
		log:  l.With("scope", "audit/biz/event"),
	}, nil
}

// IngestEvents validates required CloudEvents v1.0 attributes, normalizes extensions
// and payloads, drops malformed events with structured diagnostics, and persists valid events.
func (uc *EventUsecase) IngestEvents(ctx context.Context, rawEvents []cloudevents.Event) error {
	if len(rawEvents) == 0 {
		return nil
	}

	valid := make([]*auditv1.Event, 0, len(rawEvents))
	for i := range rawEvents {
		ev := &rawEvents[i]
		eventID := strings.TrimSpace(ev.ID())
		eventType := strings.TrimSpace(ev.Type())
		service := strings.TrimSpace(ev.Source())
		if eventID == "" || eventType == "" || service == "" || ev.Time().IsZero() {
			uc.log.WarnContext(ctx, "dropping cloud event missing required attributes",
				"event_id", eventID,
				"event_type", eventType,
				"source", service,
				"has_time", !ev.Time().IsZero(),
			)
			continue
		}

		cat, _ := AuditCategoryFromStorage(extString(ev, audit.ExtCategory))

		errorCode := strings.TrimSpace(extString(ev, audit.ExtErrorCode))
		errorMessage := strings.TrimSpace(extString(ev, audit.ExtErrorMessage))
		outcome := strings.ToLower(strings.TrimSpace(extString(ev, audit.ExtOutcome)))
		success := errorCode == "" && errorMessage == ""
		switch outcome {
		case audit.OutcomeSuccess:
			success = true
		case audit.OutcomeFailure:
			success = false
		}

		var traceID string
		if tp := strings.ToLower(strings.TrimSpace(extString(ev, audit.ExtTraceParent))); len(tp) == 55 &&
			tp[2] == '-' && tp[35] == '-' && tp[52] == '-' && tp[:2] != "ff" {
			if tid, err := trace.TraceIDFromHex(tp[3:35]); err == nil {
				if _, spanErr := trace.SpanIDFromHex(tp[36:52]); spanErr == nil {
					traceID = tid.String()
				}
			}
		}
		if traceID == "" {
			traceID = strings.ToLower(strings.TrimSpace(extString(ev, "traceid")))
		}

		detailJSON := "{}"
		if raw := ev.Data(); len(bytes.TrimSpace(raw)) > 0 {
			ct := strings.ToLower(strings.TrimSpace(ev.DataContentType()))
			if base, _, found := strings.Cut(ct, ";"); found {
				ct = strings.TrimSpace(base)
			}
			encoded := false
			if ct == "" || ct == cloudevents.ApplicationJSON || strings.HasSuffix(ct, "+json") {
				if json.Valid(raw) {
					var compact bytes.Buffer
					if err := json.Compact(&compact, raw); err == nil && compact.Len() > 0 {
						if compact.Bytes()[0] == '{' {
							detailJSON = compact.String()
							encoded = true
						} else if wrapped, err := json.Marshal(struct {
							Value json.RawMessage `json:"value"`
						}{Value: compact.Bytes()}); err == nil {
							detailJSON = string(wrapped)
							encoded = true
						}
					}
				}
			}
			if !encoded {
				if envelope, err := json.Marshal(struct {
					ContentType string `json:"_content_type"`
					DataSchema  string `json:"_dataschema"`
					Base64      string `json:"_base64"`
				}{
					ContentType: strings.TrimSpace(ev.DataContentType()),
					DataSchema:  strings.TrimSpace(ev.DataSchema()),
					Base64:      base64.StdEncoding.EncodeToString(raw),
				}); err == nil {
					detailJSON = string(envelope)
				}
			}
		}

		name, err := auditv1.NewEventName(eventID).Format()
		if err != nil {
			uc.log.WarnContext(ctx, "dropping cloud event with invalid resource segment id",
				"event_id", eventID,
				"event_type", eventType,
				"source", service,
			)
			continue
		}

		valid = append(valid, &auditv1.Event{
			Name:         name,
			EventId:      eventID,
			EventType:    eventType,
			Category:     cat,
			OccurredTime: timestamppb.New(ev.Time().UTC().Truncate(time.Microsecond)),
			Service:      service,
			Operation:    strings.TrimSpace(ev.Subject()),
			ActorType:    strings.TrimSpace(extString(ev, audit.ExtActorType)),
			ActorId:      strings.TrimSpace(extString(ev, audit.ExtActorID)),
			ClientId:     strings.TrimSpace(extString(ev, audit.ExtClientID)),
			ResourceType: strings.TrimSpace(extString(ev, audit.ExtResourceType)),
			ResourceName: strings.TrimSpace(extString(ev, audit.ExtResourceName)),
			Success:      success,
			ErrorCode:    errorCode,
			ErrorMessage: errorMessage,
			TraceId:      traceID,
			RequestId:    strings.TrimSpace(extString(ev, audit.ExtRequestID)),
			ClientIp:     strings.TrimSpace(extString(ev, audit.ExtClientIP)),
			UserAgent:    strings.TrimSpace(extString(ev, audit.ExtUserAgent)),
			DetailJson:   detailJSON,
		})
	}

	if len(valid) == 0 {
		return nil
	}
	return uc.repo.SaveBatch(ctx, valid)
}

// GetEvent retrieves one audit event by bare event_id.
func (uc *EventUsecase) GetEvent(ctx context.Context, eventID string) (*auditv1.Event, error) {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return nil, ErrInvalidArgument
	}
	return uc.repo.GetByID(ctx, eventID)
}

// ListEvents validates query filters, verifies page_token integrity, and fetches one page.
func (uc *EventUsecase) ListEvents(ctx context.Context, q ListEventsQuery) ([]*auditv1.Event, string, error) {
	if q.PageSize < 0 {
		return nil, "", ErrInvalidArgument
	}
	if _, err := AuditCategoryToStorage(q.Category); err != nil {
		return nil, "", err
	}

	var startTime, endTime *time.Time
	if q.StartTime != nil {
		t := q.StartTime.UTC().Truncate(time.Microsecond)
		startTime = &t
	}
	if q.EndTime != nil {
		t := q.EndTime.UTC().Truncate(time.Microsecond)
		endTime = &t
	}
	if startTime != nil && endTime != nil && startTime.After(*endTime) {
		return nil, "", ErrInvalidArgument
	}

	listQuery, err := uc.plan.PrepareList(corecrud.ListInput{
		Collection: "events",
		Filter:     buildEventFilter(q, startTime, endTime),
		PageSize:   int32(q.PageSize),
		PageToken:  strings.TrimSpace(q.PageToken),
	})
	if err != nil {
		if crudpb.IsCrudErrorReasonInvalidPageToken(err) {
			return nil, "", fmt.Errorf("%w: %w", ErrInvalidPageToken, err)
		}
		return nil, "", fmt.Errorf("%w: %w", ErrInvalidArgument, err)
	}

	res, err := uc.repo.List(ctx, listQuery)
	if err != nil {
		if crudpb.IsCrudErrorReasonInvalidPageToken(err) {
			return nil, "", fmt.Errorf("%w: %w", ErrInvalidPageToken, err)
		}
		return nil, "", err
	}
	return res.Items(), res.NextPageToken(), nil
}

func buildEventFilter(q ListEventsQuery, startTime, endTime *time.Time) string {
	clauses := make([]string, 0, 13)
	if startTime != nil {
		clauses = append(clauses, "occurred_time >= "+strconv.Quote(startTime.Format(time.RFC3339Nano)))
	}
	if endTime != nil {
		clauses = append(clauses, "occurred_time <= "+strconv.Quote(endTime.Format(time.RFC3339Nano)))
	}
	if q.Category != securityauditpb.AuditCategory_AUDIT_CATEGORY_UNSPECIFIED {
		clauses = append(clauses, "category = "+q.Category.String())
	}
	appendExactString := func(field, val string) {
		if val = strings.TrimSpace(val); val != "" {
			clauses = append(clauses, field+" = "+quoteExactFilterString(val))
		}
	}
	appendExactString("service", q.Service)
	appendExactString("event_type", q.EventType)
	appendExactString("operation", q.Operation)
	appendExactString("actor_type", q.ActorType)
	appendExactString("actor_id", q.ActorID)
	appendExactString("client_id", q.ClientID)
	appendExactString("resource_type", q.ResourceType)
	appendExactString("resource_name", q.ResourceName)
	if q.Success != nil {
		clauses = append(clauses, "success = "+strconv.FormatBool(*q.Success))
	}
	appendExactString("trace_id", strings.ToLower(q.TraceID))
	return strings.Join(clauses, " AND ")
}

func quoteExactFilterString(raw string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `*`, `\*`).Replace(raw)
	return strconv.Quote(escaped)
}

// ListServices returns distinct non-empty producer service identifiers observed in storage.
func (uc *EventUsecase) ListServices(ctx context.Context) ([]string, error) {
	return uc.repo.ListServices(ctx)
}

func extString(ev *cloudevents.Event, key string) string {
	val, err := ev.Context.GetExtension(key)
	if err != nil || val == nil {
		return ""
	}
	s, err := cetypes.ToString(val)
	if err != nil {
		return fmt.Sprint(val)
	}
	return s
}
