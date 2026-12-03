package biz

import (
	"context"
	"errors"
	"testing"
	"time"

	auditv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type stubAuditEventRepo struct {
	lastListReq  *auditv1.ListEventsRequest
	lastGetReq   *auditv1.GetEventRequest
	listResp     *auditv1.ListEventsResponse
	getResp      *auditv1.Event
	servicesResp *auditv1.ListServicesResponse
	err          error
}

func (s *stubAuditEventRepo) ListEvents(_ context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	s.lastListReq = req
	if s.err != nil {
		return nil, s.err
	}
	return s.listResp, nil
}

func (s *stubAuditEventRepo) GetEvent(_ context.Context, req *auditv1.GetEventRequest) (*auditv1.Event, error) {
	s.lastGetReq = req
	if s.err != nil {
		return nil, s.err
	}
	return s.getResp, nil
}

func (s *stubAuditEventRepo) ListServices(_ context.Context, _ *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.servicesResp, nil
}

func TestAuditUsecaseValidationAndPassThrough(t *testing.T) {
	if _, err := NewAuditUsecase(nil); err == nil {
		t.Fatal("NewAuditUsecase(nil) succeeded, want error")
	}

	repo := &stubAuditEventRepo{
		listResp: &auditv1.ListEventsResponse{
			Events:        []*auditv1.Event{{Name: "events/ev-1", EventId: "ev-1"}},
			NextPageToken: "next-tok",
		},
		getResp: &auditv1.Event{Name: "events/ev-1", EventId: "ev-1"},
		servicesResp: &auditv1.ListServicesResponse{
			Services: []string{"//admin.service", "//cms.service", "//identity.service"},
		},
	}
	uc, err := NewAuditUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}

	adminCtx := t.Context()

	// Reject negative page_size and inverted time range.
	if _, err := uc.ListEvents(adminCtx, &auditv1.ListEventsRequest{PageSize: -5}); !errors.Is(err, ErrInvalidAuditArgument) {
		t.Fatalf("ListEvents(negative page_size) err = %v, want ErrInvalidAuditArgument", err)
	}
	now := time.Now().UTC()
	if _, err := uc.ListEvents(adminCtx, &auditv1.ListEventsRequest{
		StartTime: timestamppb.New(now),
		EndTime:   timestamppb.New(now.Add(-time.Minute)),
	}); !errors.Is(err, ErrInvalidAuditArgument) {
		t.Fatalf("ListEvents(start > end) err = %v, want ErrInvalidAuditArgument", err)
	}

	// Reject invalid EventName.
	if _, err := uc.GetEvent(adminCtx, auditv1.NewEventName("bad/id")); !errors.Is(err, ErrInvalidAuditArgument) {
		t.Fatalf("GetEvent(bad/id) err = %v, want ErrInvalidAuditArgument", err)
	}

	// Pass through valid ListEvents without overriding zero page_size (delegated to audit.service).
	successFilter := false
	resp, err := uc.ListEvents(adminCtx, &auditv1.ListEventsRequest{
		Service: "identity.service",
		Success: &successFilter,
	})
	if err != nil {
		t.Fatalf("ListEvents(valid) err = %v", err)
	}
	if len(resp.GetEvents()) != 1 || resp.GetNextPageToken() != "next-tok" {
		t.Fatalf("unexpected ListEvents response: %+v", resp)
	}
	if repo.lastListReq.GetPageSize() != 0 || repo.lastListReq.Success == nil || *repo.lastListReq.Success {
		t.Fatalf("unexpected forwarded ListEventsRequest: %+v", repo.lastListReq)
	}

	ev, err := uc.GetEvent(adminCtx, auditv1.NewEventName("ev-1"))
	if err != nil || ev.GetName() != "events/ev-1" || repo.lastGetReq.GetName() != "events/ev-1" {
		t.Fatalf("GetEvent(ev-1) ev=%+v req=%+v err=%v", ev, repo.lastGetReq, err)
	}

	services, err := uc.ListServices(adminCtx)
	if err != nil || len(services) != 3 || services[1] != "//cms.service" {
		t.Fatalf("ListServices(admin) = (%v, %v)", services, err)
	}
}
