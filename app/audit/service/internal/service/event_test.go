package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	"github.com/HoronLee/plateau/app/audit/service/internal/biz"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	securityauditpb "github.com/Servora-Kit/servora/api/go/servora/security/audit/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubRepo struct {
	getFn      func(string) (*auditv1.Event, error)
	listFn     func(corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error)
	servicesFn func() ([]string, error)
}

func (s *stubRepo) SaveBatch(context.Context, []*auditv1.Event) error { return nil }
func (s *stubRepo) GetByID(_ context.Context, id string) (*auditv1.Event, error) {
	return s.getFn(id)
}
func (s *stubRepo) List(_ context.Context, query corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error) {
	return s.listFn(query)
}
func (s *stubRepo) ListServices(context.Context) ([]string, error) {
	if s.servicesFn != nil {
		return s.servicesFn()
	}
	return []string{"//admin.service", "//identity.service"}, nil
}

func TestEventServiceValidationAndErrorMapping(t *testing.T) {
	ts := timestamppb.New(time.Date(2026, 11, 24, 9, 30, 0, 0, time.UTC))
	uc, err := biz.NewEventUsecase(&stubRepo{
		getFn: func(id string) (*auditv1.Event, error) {
			if id == "ev-1" {
				return &auditv1.Event{
					Name:         "events/ev-1",
					EventId:      "ev-1",
					EventType:    audit.DefaultRPCEventType,
					Category:     securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHZ,
					OccurredTime: ts,
					Service:      "identity.service",
					ActorType:    "service",
					ActorId:      "admin",
					Success:      false,
					ErrorCode:    "SECURITY_ERROR_REASON_PERMISSION_DENIED",
					DetailJson:   "{}",
				}, nil
			}
			if id == "boom" {
				return nil, biz.ErrStorageUnavailable
			}
			if id == "secret" {
				return nil, errors.New("clickhouse tcp 10.0.0.8:9000 internal fault")
			}
			return nil, biz.ErrEventNotFound
		},
		listFn: func(query corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error) {
			filterText := query.Filter().String()
			if !strings.Contains(filterText, "success = false") {
				t.Fatalf("expected success = false filter, got %q", filterText)
			}
			const wantClientID = "https://claude.ai/oauth/client-metadata.json"
			if !strings.Contains(filterText, `client_id = "`+wantClientID+`"`) {
				t.Fatalf("expected client_id filter, got %q", filterText)
			}
			return corecrud.NewListResult(query, []*auditv1.Event{{
				Name:         "events/ev-1",
				EventId:      "ev-1",
				Category:     securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN,
				OccurredTime: ts,
				ClientId:     wantClientID,
				DetailJson:   "{}",
			}}, "", nil)
		},
	}, nil)
	if err != nil {
		t.Fatalf("NewEventUsecase: %v", err)
	}
	svc, err := NewEventService(uc)
	if err != nil {
		t.Fatalf("NewEventService: %v", err)
	}

	for _, badName := range []string{"", "users/123", "events/", "events/a/b"} {
		if _, err := svc.GetEvent(context.Background(), &auditv1.GetEventRequest{Name: badName}); !auditv1.IsEventErrorReasonInvalidArgument(err) {
			t.Fatalf("GetEvent(%q) error = %v, want INVALID_ARGUMENT", badName, err)
		}
	}

	if _, err := svc.GetEvent(context.Background(), &auditv1.GetEventRequest{Name: "events/missing"}); !auditv1.IsEventErrorReasonNotFound(err) {
		t.Fatalf("GetEvent(missing) error = %v, want NOT_FOUND", err)
	}
	if _, err := svc.GetEvent(context.Background(), &auditv1.GetEventRequest{Name: "events/boom"}); !auditv1.IsEventErrorReasonStorageUnavailable(err) {
		t.Fatalf("GetEvent(boom) error = %v, want STORAGE_UNAVAILABLE", err)
	}
	unknownErrResp, unknownErr := svc.GetEvent(context.Background(), &auditv1.GetEventRequest{Name: "events/secret"})
	if unknownErrResp != nil || !auditv1.IsEventErrorReasonUnspecified(unknownErr) {
		t.Fatalf("GetEvent(secret) = (%v, %v), want UNSPECIFIED", unknownErrResp, unknownErr)
	}

	got, err := svc.GetEvent(context.Background(), &auditv1.GetEventRequest{Name: "events/ev-1"})
	if err != nil {
		t.Fatalf("GetEvent(ev-1) error = %v", err)
	}
	if got.GetName() != "events/ev-1" || got.GetCategory() != securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHZ || got.GetActorId() != "admin" {
		t.Fatalf("unexpected GetEvent proto: %+v", got)
	}

	wantSuccess := false
	listResp, err := svc.ListEvents(context.Background(), &auditv1.ListEventsRequest{
		Category: securityauditpb.AuditCategory_AUDIT_CATEGORY_AUTHN,
		Success:  &wantSuccess,
		ClientId: "https://claude.ai/oauth/client-metadata.json",
	})
	if err != nil || len(listResp.GetEvents()) != 1 || listResp.GetEvents()[0].GetClientId() != "https://claude.ai/oauth/client-metadata.json" {
		t.Fatalf("ListEvents() = (%+v, %v)", listResp, err)
	}

	if _, err := svc.ListEvents(context.Background(), &auditv1.ListEventsRequest{
		PageToken: "not-a-valid-token",
	}); !auditv1.IsEventErrorReasonInvalidPageToken(err) {
		t.Fatalf("ListEvents(bad token) error = %v, want INVALID_PAGE_TOKEN", err)
	}

	svcResp, err := svc.ListServices(context.Background(), &auditv1.ListServicesRequest{})
	if err != nil || len(svcResp.GetServices()) != 2 || svcResp.GetServices()[0] != "//admin.service" {
		t.Fatalf("ListServices() = (%+v, %v)", svcResp, err)
	}

	var saved []*auditv1.Event
	ingestUC, err := biz.NewEventUsecase(&stubRepoSave{saveFn: func(events []*auditv1.Event) error {
		saved = events
		return nil
	}}, nil)
	if err != nil {
		t.Fatalf("NewEventUsecase: %v", err)
	}
	evCtx := security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeHuman, ID: "u-1"})
	evCtx = security.WithClientID(evCtx, "https://claude.ai/oauth/client-metadata.json")
	ce := audit.NewEvent(evCtx, audit.WithSource("//admin.service"), audit.WithSubject("/plateau.admin.v1.UserService/DisableUser"))
	if err := ingestUC.IngestEvents(context.Background(), []cloudevents.Event{ce}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	if len(saved) != 1 || saved[0].GetClientId() != "https://claude.ai/oauth/client-metadata.json" {
		t.Fatalf("ingested events = %+v, want client_id preserved", saved)
	}
}

type stubRepoSave struct {
	stubRepo
	saveFn func([]*auditv1.Event) error
}

func (s *stubRepoSave) SaveBatch(_ context.Context, events []*auditv1.Event) error {
	return s.saveFn(events)
}
