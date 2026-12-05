package service

import (
	"context"
	"errors"
	"testing"
	"time"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	auditv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeAuditRepo struct {
	listFn     func(context.Context, *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error)
	getFn      func(context.Context, *auditv1.GetEventRequest) (*auditv1.Event, error)
	servicesFn func(context.Context, *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error)
}

func (f *fakeAuditRepo) ListEvents(ctx context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	if f.listFn != nil {
		return f.listFn(ctx, req)
	}
	return &auditv1.ListEventsResponse{}, nil
}

func (f *fakeAuditRepo) GetEvent(ctx context.Context, req *auditv1.GetEventRequest) (*auditv1.Event, error) {
	if f.getFn != nil {
		return f.getFn(ctx, req)
	}
	return &auditv1.Event{}, nil
}

func (f *fakeAuditRepo) ListServices(ctx context.Context, req *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error) {
	if f.servicesFn != nil {
		return f.servicesFn(ctx, req)
	}
	return &auditv1.ListServicesResponse{Services: []string{"//admin.service", "//identity.service"}}, nil
}

type authCaptureAuditor struct {
	events []cloudevents.Event
}

func (a *authCaptureAuditor) Emit(_ context.Context, ev cloudevents.Event) error {
	a.events = append(a.events, ev.Clone())
	return nil
}

func TestAuditServiceErrorMappingShieldsHumanToken(t *testing.T) {
	repo := &fakeAuditRepo{}
	uc, err := biz.NewAuditUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewAuditService(uc)
	if err != nil {
		t.Fatal(err)
	}

	adminCtx := security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeHuman, ID: "admin-uid-1"})

	// 1. Invalid resource names and invalid query arguments -> 400 ADMIN_AUDIT_ERROR_REASON_INVALID_ARGUMENT.
	for _, badName := range []string{"", "users/123", "events/", "events/a/b"} {
		_, err := svc.GetEvent(adminCtx, &adminv1.GetEventRequest{Name: badName})
		if !adminv1.IsAdminAuditErrorReasonInvalidArgument(err) {
			t.Fatalf("GetEvent(%q) err = %v, want INVALID_ARGUMENT (400)", badName, err)
		}
	}
	now := time.Now().UTC()
	if _, err := svc.ListEvents(adminCtx, &adminv1.ListEventsRequest{
		StartTime: timestamppb.New(now),
		EndTime:   timestamppb.New(now.Add(-time.Hour)),
	}); !adminv1.IsAdminAuditErrorReasonInvalidArgument(err) {
		t.Fatalf("ListEvents(start > end) err = %v, want INVALID_ARGUMENT (400)", err)
	}

	// 2. Downstream NOT_FOUND -> 404 EVENT_NOT_FOUND; INVALID_PAGE_TOKEN -> 400 INVALID_PAGE_TOKEN.
	repo.getFn = func(context.Context, *auditv1.GetEventRequest) (*auditv1.Event, error) {
		return nil, auditv1.ErrorEventErrorReasonNotFound("not found")
	}
	if _, err := svc.GetEvent(adminCtx, &adminv1.GetEventRequest{Name: "events/missing"}); !adminv1.IsAdminAuditErrorReasonEventNotFound(err) {
		t.Fatalf("GetEvent(missing) err = %v, want EVENT_NOT_FOUND (404)", err)
	}

	repo.listFn = func(context.Context, *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
		return nil, auditv1.ErrorEventErrorReasonInvalidPageToken("bad cursor")
	}
	if _, err := svc.ListEvents(adminCtx, &adminv1.ListEventsRequest{PageToken: "bad"}); !adminv1.IsAdminAuditErrorReasonInvalidPageToken(err) {
		t.Fatalf("ListEvents(bad token) err = %v, want INVALID_PAGE_TOKEN (400)", err)
	}

	// 3. Downstream 401/403/503/timeout/token errors MUST all become 503 DOWNSTREAM_UNAVAILABLE (never 401/403!).
	downstreamFailures := []struct {
		name string
		err  error
	}{
		{"storage_unavailable", auditv1.ErrorEventErrorReasonStorageUnavailable("clickhouse down")},
		{"service_jwt_unauthenticated", securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("bad service token")},
		{"grpc_unauthenticated", status.Error(codes.Unauthenticated, "expired service token")},
		{"openfga_permission_denied", securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("missing service:admin service_read_audit")},
		{"grpc_permission_denied", status.Error(codes.PermissionDenied, "denied")},
		{"grpc_unavailable", status.Error(codes.Unavailable, "connection refused")},
		{"downstream_rpc_timeout_with_live_caller_ctx", context.DeadlineExceeded},
		{"oidc_token_fetch_failure", errors.New("oauth2: cannot fetch client_credentials token")},
	}
	for _, tc := range downstreamFailures {
		t.Run(tc.name, func(t *testing.T) {
			repo.listFn = func(context.Context, *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
				return nil, tc.err
			}
			_, gotErr := svc.ListEvents(adminCtx, &adminv1.ListEventsRequest{})
			if !adminv1.IsAdminAuditErrorReasonDownstreamUnavailable(gotErr) {
				t.Fatalf("ListEvents(%s) err = %v (kratos=%+v), want 503 ADMIN_AUDIT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE", tc.name, gotErr, kerrors.FromError(gotErr))
			}
			repo.servicesFn = func(context.Context, *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error) {
				return nil, tc.err
			}
			_, gotSvcErr := svc.ListServices(adminCtx, &adminv1.ListServicesRequest{})
			if !adminv1.IsAdminAuditErrorReasonDownstreamUnavailable(gotSvcErr) {
				t.Fatalf("ListServices(%s) err = %v, want 503 ADMIN_AUDIT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE", tc.name, gotSvcErr)
			}
		})
	}

	// 4. Caller's own canceled or deadline-exceeded context maps to 499 / 504.
	canceledCtx, cancel := context.WithCancel(adminCtx)
	cancel()
	repo.listFn = func(ctx context.Context, _ *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
		return nil, ctx.Err()
	}
	if _, err := svc.ListEvents(canceledCtx, &adminv1.ListEventsRequest{}); kerrors.Code(err) != 499 {
		t.Fatalf("ListEvents(caller canceled) code = %d, want 499", kerrors.Code(err))
	}

	expiredCtx, cancelTimeout := context.WithDeadline(adminCtx, time.Now().Add(-time.Second))
	defer cancelTimeout()
	if _, err := svc.ListEvents(expiredCtx, &adminv1.ListEventsRequest{}); kerrors.Code(err) != 504 {
		t.Fatalf("ListEvents(caller deadline exceeded) code = %d, want 504", kerrors.Code(err))
	}
}
