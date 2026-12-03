package data

import (
	"context"

	auditv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
)

const auditServiceName = "audit.service"

type auditEventRepo struct {
	client auditv1.EventServiceClient
}

// NewAuditEventRepo dials audit.service via Servora's shared gRPC Dialer.
func NewAuditEventRepo(data *Data) (biz.AuditEventRepo, error) {
	conn, err := data.grpcDialer.Dial(context.Background(), auditServiceName)
	if err != nil {
		return nil, err
	}
	return &auditEventRepo{client: auditv1.NewEventServiceClient(conn)}, nil
}

func (r *auditEventRepo) ListEvents(ctx context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	return r.client.ListEvents(ctx, req)
}

func (r *auditEventRepo) GetEvent(ctx context.Context, req *auditv1.GetEventRequest) (*auditv1.Event, error) {
	return r.client.GetEvent(ctx, req)
}

func (r *auditEventRepo) ListServices(ctx context.Context, req *auditv1.ListServicesRequest) (*auditv1.ListServicesResponse, error) {
	return r.client.ListServices(ctx, req)
}
