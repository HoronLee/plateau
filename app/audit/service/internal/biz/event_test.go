package biz

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	"github.com/HoronLee/plateau/security/audit"
	securityauditpb "github.com/Servora-Kit/servora/api/go/servora/security/audit/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	slicecrud "github.com/Servora-Kit/servora/crud/slice"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeEventRepo struct {
	saved      []*auditv1.Event
	saveErr    error
	byID       map[string]*auditv1.Event
	events     []*auditv1.Event
	listFields *slicecrud.ListFields[*auditv1.Event]
	saveCalled int
	services   []string
}

func newFakeEventListFields(t *testing.T) *slicecrud.ListFields[*auditv1.Event] {
	t.Helper()
	fields, err := slicecrud.NewListFields[*auditv1.Event](
		slicecrud.Bind(auditv1.EventFields.OccurredTime, func(ev *auditv1.Event) *timestamppb.Timestamp { return ev.GetOccurredTime() }).Filter().Order(),
		slicecrud.Bind(auditv1.EventFields.EventId, func(ev *auditv1.Event) string { return ev.GetEventId() }).Filter().Order(),
		slicecrud.Bind(auditv1.EventFields.Category, func(ev *auditv1.Event) securityauditpb.AuditCategory { return ev.GetCategory() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.Service, func(ev *auditv1.Event) string { return ev.GetService() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.EventType, func(ev *auditv1.Event) string { return ev.GetEventType() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.Operation, func(ev *auditv1.Event) string { return ev.GetOperation() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.ActorType, func(ev *auditv1.Event) string { return ev.GetActorType() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.ActorId, func(ev *auditv1.Event) string { return ev.GetActorId() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.ClientId, func(ev *auditv1.Event) string { return ev.GetClientId() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.ResourceType, func(ev *auditv1.Event) string { return ev.GetResourceType() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.ResourceName, func(ev *auditv1.Event) string { return ev.GetResourceName() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.Success, func(ev *auditv1.Event) bool { return ev.GetSuccess() }).Filter(),
		slicecrud.Bind(auditv1.EventFields.TraceId, func(ev *auditv1.Event) string { return ev.GetTraceId() }).Filter(),
		slicecrud.DefaultOrder[*auditv1.Event](auditv1.EventFields.OccurredTime, corecrud.OrderDescending),
		slicecrud.CursorKey("event_id", corecrud.OrderDescending, func(ev *auditv1.Event) string { return ev.GetEventId() }),
	)
	if err != nil {
		t.Fatalf("NewListFields() error = %v", err)
	}
	return fields
}

func (f *fakeEventRepo) SaveBatch(_ context.Context, events []*auditv1.Event) error {
	f.saveCalled++
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, events...)
	return nil
}

func (f *fakeEventRepo) GetByID(_ context.Context, eventID string) (*auditv1.Event, error) {
	ev, ok := f.byID[eventID]
	if !ok {
		return nil, ErrEventNotFound
	}
	return ev, nil
}

func (f *fakeEventRepo) List(_ context.Context, query corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error) {
	if f.listFields != nil {
		return slicecrud.List(f.events, query, f.listFields, nil)
	}
	return corecrud.NewListResult(query, []*auditv1.Event{}, "", nil)
}

func (f *fakeEventRepo) ListServices(_ context.Context) ([]string, error) {
	return f.services, nil
}

func TestIngestEventsNormalizationAndPoisonIsolation(t *testing.T) {
	repo := &fakeEventRepo{}
	uc, err := NewEventUsecase(repo, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewEventUsecase() error = %v", err)
	}

	now := time.Date(2026, 11, 24, 10, 0, 0, 123456789, time.UTC)

	evAdmin := cloudevents.NewEvent()
	evAdmin.SetID("ev-admin-1")
	evAdmin.SetType(audit.DefaultRPCEventType)
	evAdmin.SetSource("admin.service")
	evAdmin.SetSubject("/plateau.admin.v1.UserService/DisableUser")
	evAdmin.SetTime(now)
	evAdmin.SetExtension(audit.ExtCategory, "resource")
	evAdmin.SetExtension(audit.ExtActorType, "human")
	evAdmin.SetExtension(audit.ExtActorID, "user-1")
	evAdmin.SetExtension(audit.ExtResourceType, "identity.plateau.dev/User")
	evAdmin.SetExtension(audit.ExtResourceName, "users/user-2")
	evAdmin.SetExtension(audit.ExtOutcome, audit.OutcomeSuccess)
	evAdmin.SetExtension(audit.ExtTraceParent, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if err := evAdmin.SetData(cloudevents.ApplicationJSON, []byte(` { "name" : "users/user-2" } `)); err != nil {
		t.Fatalf("SetData: %v", err)
	}

	evIdentity := cloudevents.NewEvent()
	evIdentity.SetID("ev-identity-1")
	evIdentity.SetType(audit.DefaultRPCEventType)
	evIdentity.SetSource("identity.service")
	evIdentity.SetSubject("/plateau.identity.v1.UserService/DisableUser")
	evIdentity.SetTime(now.Add(5 * time.Millisecond))
	evIdentity.SetExtension(audit.ExtCategory, "custom_unknown")
	evIdentity.SetExtension(audit.ExtActorType, "service")
	evIdentity.SetExtension(audit.ExtActorID, "admin")
	evIdentity.SetExtension(audit.ExtOutcome, audit.OutcomeFailure)
	evIdentity.SetExtension(audit.ExtErrorCode, "USER_ERROR_REASON_NOT_FOUND")
	evIdentity.SetExtension(audit.ExtTraceParent, "00-4bf92f3577b34da6a3ce929d0e0e4736-b7ad6b7169203331-00")
	if err := evIdentity.SetData(cloudevents.ApplicationJSON, []byte(`["a","b"]`)); err != nil {
		t.Fatalf("SetData: %v", err)
	}

	evBin := cloudevents.NewEvent()
	evBin.SetID("ev-bin-1")
	evBin.SetType("custom.binary.v1")
	evBin.SetSource("identity.service")
	evBin.SetTime(now.Add(10 * time.Millisecond))
	evBin.SetDataSchema("plateau://schema/v1")
	evBin.SetExtension("traceid", "ABCDEF0123456789ABCDEF0123456789")
	if err := evBin.SetData("application/octet-stream", []byte{0xde, 0xad, 0xbe, 0xef}); err != nil {
		t.Fatalf("SetData: %v", err)
	}

	evBad := cloudevents.NewEvent()
	evBad.SetID("ev-bad")
	evBad.SetType("plateau.audit.rpc.v1")
	evBad.SetTime(now)

	if err := uc.IngestEvents(context.Background(), []cloudevents.Event{evBad, evAdmin, evIdentity, evBin}); err != nil {
		t.Fatalf("IngestEvents() error = %v", err)
	}

	if len(repo.saved) != 3 {
		t.Fatalf("saved count = %d, want 3", len(repo.saved))
	}

	gotAdmin, gotIdentity, gotBin := repo.saved[0], repo.saved[1], repo.saved[2]
	if gotAdmin.GetTraceId() != "4bf92f3577b34da6a3ce929d0e0e4736" || gotIdentity.GetTraceId() != gotAdmin.GetTraceId() {
		t.Fatalf("trace_id mismatch across hops: admin=%q identity=%q", gotAdmin.GetTraceId(), gotIdentity.GetTraceId())
	}
	if gotAdmin.GetOccurredTime().AsTime().Nanosecond()%1000 != 0 {
		t.Fatalf("OccurredTime not truncated to microsecond: %v", gotAdmin.GetOccurredTime().AsTime())
	}
	if gotAdmin.GetName() != "events/ev-admin-1" ||
		gotAdmin.GetCategory() != securityauditpb.AuditCategory_AUDIT_CATEGORY_RESOURCE ||
		!gotAdmin.GetSuccess() ||
		gotAdmin.GetDetailJson() != `{"name":"users/user-2"}` {
		t.Fatalf("unexpected admin projection: %+v", gotAdmin)
	}
	if gotIdentity.GetCategory() != securityauditpb.AuditCategory_AUDIT_CATEGORY_UNSPECIFIED ||
		gotIdentity.GetSuccess() ||
		gotIdentity.GetDetailJson() != `{"value":["a","b"]}` {
		t.Fatalf("unexpected identity projection: %+v", gotIdentity)
	}
	if gotBin.GetTraceId() != "abcdef0123456789abcdef0123456789" {
		t.Fatalf("unexpected fallback trace_id: %q", gotBin.GetTraceId())
	}

	for _, detail := range []string{gotAdmin.GetDetailJson(), gotIdentity.GetDetailJson(), gotBin.GetDetailJson()} {
		var obj map[string]any
		if err := json.Unmarshal([]byte(detail), &obj); err != nil {
			t.Fatalf("detail_json %q is not a JSON object: %v", detail, err)
		}
	}

	repo.saveCalled = 0
	if err := uc.IngestEvents(context.Background(), []cloudevents.Event{evBad}); err != nil {
		t.Fatalf("IngestEvents(all invalid) error = %v", err)
	}
	if repo.saveCalled != 0 {
		t.Fatalf("SaveBatch called %d times on all-invalid batch, want 0", repo.saveCalled)
	}
}

func TestListEventsPaginationAndFilterFingerprintBinding(t *testing.T) {
	t1 := time.Date(2026, 11, 24, 12, 0, 2, 0, time.UTC)
	t2 := time.Date(2026, 11, 24, 12, 0, 1, 0, time.UTC)
	t3 := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	all := []*auditv1.Event{
		{EventId: "ev-3", OccurredTime: timestamppb.New(t1), Service: "identity.service", Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Success: true},
		{EventId: "ev-2", OccurredTime: timestamppb.New(t2), Service: "identity.service", Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Success: true},
		{EventId: "ev-1", OccurredTime: timestamppb.New(t3), Service: "identity.service", Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Success: true},
	}

	repo := &fakeEventRepo{
		events:     all,
		listFields: newFakeEventListFields(t),
	}
	uc, err := NewEventUsecase(repo, nil)
	if err != nil {
		t.Fatalf("NewEventUsecase() error = %v", err)
	}

	baseQuery := ListEventsQuery{
		Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN,
		Service:  "identity.service",
		PageSize: 2,
	}
	page1, nextToken, err := uc.ListEvents(context.Background(), baseQuery)
	if err != nil {
		t.Fatalf("ListEvents(page1) error = %v", err)
	}
	if len(page1) != 2 || page1[0].GetEventId() != "ev-3" || page1[1].GetEventId() != "ev-2" || nextToken == "" {
		t.Fatalf("unexpected page1: events=%+v token=%q", page1, nextToken)
	}

	fBool := false
	start := t3
	mutatedQueries := []ListEventsQuery{
		{StartTime: &start, Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Service: "identity.service", PageToken: nextToken},
		{Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_RESOURCE, Service: "identity.service", PageToken: nextToken},
		{Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Service: "admin.service", PageToken: nextToken},
		{Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Service: "identity.service", ActorID: "u1", PageToken: nextToken},
		{Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Service: "identity.service", Success: &fBool, PageToken: nextToken},
		{Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN, Service: "identity.service", TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", PageToken: nextToken},
	}
	for i, mq := range mutatedQueries {
		if _, _, err := uc.ListEvents(context.Background(), mq); !errors.Is(err, ErrInvalidPageToken) {
			t.Fatalf("mutated query[%d] error = %v, want ErrInvalidPageToken", i, err)
		}
	}

	page2Query := baseQuery
	page2Query.PageSize = 5
	page2Query.PageToken = nextToken
	page2, nextToken2, err := uc.ListEvents(context.Background(), page2Query)
	if err != nil {
		t.Fatalf("ListEvents(page2) error = %v", err)
	}
	if len(page2) != 1 || page2[0].GetEventId() != "ev-1" || nextToken2 != "" {
		t.Fatalf("unexpected page2: events=%+v token=%q", page2, nextToken2)
	}

	if _, _, err := uc.ListEvents(context.Background(), ListEventsQuery{
		StartTime: &t1,
		EndTime:   &t3,
	}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("inverted time range error = %v, want ErrInvalidArgument", err)
	}

	repo.services = []string{"//admin.service", "//cms.service", "//identity.service"}
	gotServices, err := uc.ListServices(context.Background())
	if err != nil || len(gotServices) != 3 || gotServices[1] != "//cms.service" {
		t.Fatalf("ListServices() = (%v, %v)", gotServices, err)
	}

	// Literal '*' inside ResourceName must be escaped as exact match rather than wildcard.
	repo.events = append(repo.events, &auditv1.Event{
		EventId:      "ev-star",
		OccurredTime: timestamppb.New(t1.Add(time.Second)),
		Service:      "identity.service",
		ResourceName: "projects/foo*bar",
	})
	starEvents, _, err := uc.ListEvents(context.Background(), ListEventsQuery{ResourceName: "projects/foo*bar"})
	if err != nil || len(starEvents) != 1 || starEvents[0].GetEventId() != "ev-star" {
		t.Fatalf("ListEvents(literal wildcard) = (%+v, %v)", starEvents, err)
	}
}
