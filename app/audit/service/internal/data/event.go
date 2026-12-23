package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	"github.com/HoronLee/plateau/app/audit/service/internal/biz"
	"github.com/HoronLee/plateau/app/audit/service/internal/data/schema"
	crudpb "github.com/Servora-Kit/servora/api/go/servora/crud/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	chcrud "github.com/Servora-Kit/servora/infra/clickhouse/crud"
)

const selectEventColumns = `event_id, event_type, category, occurred_at, ingested_at,
       service, operation,
       actor_type, actor_id, client_id,
       resource_type, resource_name,
       success, error_code, error_message,
       trace_id, request_id, client_ip, user_agent, detail_json`

var eventTableSpec = chcrud.TableSpec{
	Select:   selectEventColumns,
	From:     schema.TableEvents + " FINAL",
	Settings: "do_not_merge_across_partitions_select_final = 1",
}

type eventRepo struct {
	data       *Data
	mapper     *crudmapper.ResourceMapper[*auditv1.Event, schema.EventRow]
	listFields *chcrud.ListFields[schema.EventRow]
}

// NewEventRepo constructs the ClickHouse-backed biz.EventRepo implementation.
func NewEventRepo(d *Data) (biz.EventRepo, error) {
	if d == nil || d.ClickHouse() == nil {
		return nil, fmt.Errorf("audit data: ClickHouse connection is required")
	}
	mapper, err := newEventMapper()
	if err != nil {
		return nil, fmt.Errorf("build Event ResourceMapper: %w", err)
	}
	listFields, err := newEventListFields()
	if err != nil {
		return nil, fmt.Errorf("build Event ClickHouse ListFields: %w", err)
	}
	return &eventRepo{data: d, mapper: mapper, listFields: listFields}, nil
}

func newEventMapper() (*crudmapper.ResourceMapper[*auditv1.Event, schema.EventRow], error) {
	return crudmapper.NewResourceMapper[*auditv1.Event, schema.EventRow](
		crudmapper.WithEnum(biz.AuditCategoryFromStorage),
		crudmapper.WithFieldMapping("OccurredAt", auditv1.EventFields.OccurredTime),
		crudmapper.WithResourceName(func(row *schema.EventRow) (string, error) {
			return auditv1.NewEventName(row.EventID).Format()
		}),
	)
}

func newEventListFields() (*chcrud.ListFields[schema.EventRow], error) {
	return chcrud.NewListFields[schema.EventRow](
		chcrud.Bind(auditv1.EventFields.OccurredTime, "occurred_at").Filter().Order(),
		chcrud.Bind(auditv1.EventFields.EventId, "event_id").Filter().Order(),
		chcrud.WithEnum(
			chcrud.Bind(auditv1.EventFields.Category, "category"),
			biz.AuditCategoryToStorage,
			biz.AuditCategoryFromStorage,
		).Filter(),
		chcrud.Bind(auditv1.EventFields.Service, "service").Filter(),
		chcrud.Bind(auditv1.EventFields.EventType, "event_type").Filter(),
		chcrud.Bind(auditv1.EventFields.Operation, "operation").Filter(),
		chcrud.Bind(auditv1.EventFields.ActorType, "actor_type").Filter(),
		chcrud.Bind(auditv1.EventFields.ActorId, "actor_id").Filter(),
		chcrud.Bind(auditv1.EventFields.ClientId, "client_id").Filter(),
		chcrud.Bind(auditv1.EventFields.ResourceType, "resource_type").Filter(),
		chcrud.Bind(auditv1.EventFields.ResourceName, "resource_name").Filter(),
		chcrud.Bind(auditv1.EventFields.Success, "success").Filter(),
		chcrud.Bind(auditv1.EventFields.TraceId, "trace_id").Filter(),
		chcrud.DefaultOrder(auditv1.EventFields.OccurredTime, corecrud.OrderDescending),
		chcrud.CursorKey[string]("event_id", corecrud.OrderDescending),
	)
}

func (r *eventRepo) SaveBatch(ctx context.Context, events []*auditv1.Event) error {
	if len(events) == 0 {
		return nil
	}

	batch, err := r.data.ClickHouse().PrepareBatch(ctx, "INSERT INTO "+schema.TableEvents)
	if err != nil {
		return err
	}

	ingestedAt := time.Now().UTC().Truncate(time.Microsecond)
	for _, ev := range events {
		cat, _ := biz.AuditCategoryToStorage(ev.GetCategory())
		row := schema.EventRow{
			EventID:      ev.GetEventId(),
			EventType:    ev.GetEventType(),
			Category:     cat,
			OccurredAt:   ev.GetOccurredTime().AsTime().UTC(),
			IngestedAt:   ingestedAt,
			Service:      ev.GetService(),
			Operation:    ev.GetOperation(),
			ActorType:    ev.GetActorType(),
			ActorID:      ev.GetActorId(),
			ClientID:     ev.GetClientId(),
			ResourceType: ev.GetResourceType(),
			ResourceName: ev.GetResourceName(),
			Success:      ev.GetSuccess(),
			ErrorCode:    ev.GetErrorCode(),
			ErrorMessage: ev.GetErrorMessage(),
			TraceID:      ev.GetTraceId(),
			RequestID:    ev.GetRequestId(),
			ClientIP:     ev.GetClientIp(),
			UserAgent:    ev.GetUserAgent(),
			DetailJSON:   ev.GetDetailJson(),
		}
		if appendErr := batch.AppendStruct(&row); appendErr != nil {
			_ = batch.Abort()
			return appendErr
		}
	}

	return batch.Send()
}

func (r *eventRepo) GetByID(ctx context.Context, eventID string) (*auditv1.Event, error) {
	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE event_id = ? ORDER BY ingested_at DESC LIMIT 1",
		selectEventColumns,
		schema.TableEvents,
	)

	var rows []schema.EventRow
	if err := r.data.ClickHouse().Select(ctx, &rows, query, eventID); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, errors.Join(biz.ErrStorageUnavailable, err)
	}
	if len(rows) == 0 {
		return nil, biz.ErrEventNotFound
	}
	return r.mapper.ToDTO(&rows[0]), nil
}

func (r *eventRepo) List(ctx context.Context, query corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error) {
	res, err := chcrud.List(ctx, r.data.ClickHouse(), eventTableSpec, query, r.listFields, nil)
	if err != nil {
		if ctx.Err() != nil ||
			crudpb.IsCrudErrorReasonInvalidPageToken(err) ||
			crudpb.IsCrudErrorReasonInvalidFilter(err) ||
			crudpb.IsCrudErrorReasonInvalidOrderBy(err) {
			return corecrud.ListResult[*auditv1.Event]{}, err
		}
		return corecrud.ListResult[*auditv1.Event]{}, errors.Join(biz.ErrStorageUnavailable, err)
	}

	rows := res.Items()
	out := make([]*auditv1.Event, len(rows))
	for i := range rows {
		out[i] = r.mapper.ToDTO(&rows[i])
	}
	return corecrud.MapListResult(res, out), nil
}

func (r *eventRepo) ListServices(ctx context.Context) ([]string, error) {
	query := fmt.Sprintf(
		"SELECT DISTINCT service FROM %s WHERE service != '' ORDER BY service ASC",
		schema.TableEvents,
	)
	var rows []struct {
		Service string `ch:"service"`
	}
	if err := r.data.ClickHouse().Select(ctx, &rows, query); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, errors.Join(biz.ErrStorageUnavailable, err)
	}
	services := make([]string, len(rows))
	for i := range rows {
		services[i] = rows[i].Service
	}
	return services, nil
}
