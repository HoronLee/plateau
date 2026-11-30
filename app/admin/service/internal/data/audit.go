package data

import (
	"context"

	auditeventpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/event/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

const auditServiceName = "audit.service"

type auditEventRepo struct {
	client auditeventpb.EventServiceClient
}

// NewAuditEventRepo dials audit.service via Servora's shared gRPC Dialer and returns biz.AuditEventRepo with cleanup.
func NewAuditEventRepo(data *Data) (biz.AuditEventRepo, func(), error) {
	conn, cleanup, err := data.dialService(auditServiceName)
	if err != nil {
		return nil, nil, err
	}
	return &auditEventRepo{client: auditeventpb.NewEventServiceClient(conn)}, cleanup, nil
}

func (r *auditEventRepo) ListEvents(ctx context.Context, req *auditeventpb.ListEventsRequest) (*auditeventpb.ListEventsResponse, error) {
	return r.client.ListEvents(ctx, req)
}

func (r *auditEventRepo) GetEvent(ctx context.Context, req *auditeventpb.GetEventRequest) (*auditeventpb.Event, error) {
	return r.client.GetEvent(ctx, req)
}

func (r *auditEventRepo) ListServices(ctx context.Context, req *auditeventpb.ListServicesRequest) (*auditeventpb.ListServicesResponse, error) {
	return r.client.ListServices(ctx, req)
}
