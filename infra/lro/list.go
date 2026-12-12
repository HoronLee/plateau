package lro

import (
	"context"
	"fmt"
	"slices"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	lroent "github.com/HoronLee/plateau/infra/lro/ent"
	corecrud "github.com/Servora-Kit/servora/crud"
	crudmapper "github.com/Servora-Kit/servora/crud/mapper"
	entcrud "github.com/Servora-Kit/servora/infra/entgo/crud"
	"google.golang.org/protobuf/proto"
)

var (
	operationPlan = corecrud.MustBuildResourcePlan[*lrov1.Operation](
		lrov1.OperationCRUDDescriptor(),
	)

	operationMapper = mustBuildOperationMapper()

	operationListFields = mustBuildOperationListFields()
)

func mustBuildOperationMapper() *crudmapper.ResourceMapper[*lrov1.Operation, operationRow] {
	m, err := crudmapper.NewResourceMapper[*lrov1.Operation, operationRow](
		crudmapper.WithEnum(stateFromStorage),
		crudmapper.WithResourceName(func(po *operationRow) (string, error) {
			return FormatOperationName(po.Scope, po.ID)
		}),
		crudmapper.WithPostToDTOHook(func(po *operationRow, dto *lrov1.Operation) error {
			if po.errorVal != nil {
				dto.Error = proto.CloneOf(po.errorVal)
			}
			return nil
		}),
	)
	if err != nil {
		panic("lro: build ResourceMapper: " + err.Error())
	}
	return m
}

func mustBuildOperationListFields() *entcrud.ListFields[*operationRow] {
	fields, err := entcrud.NewListFields[*operationRow](
		entcrud.Columns(lroent.ValidColumn),
		entcrud.WithEnum(
			entcrud.Bind(lrov1.OperationFields.State, lroent.FieldState).Filter().Order(),
			stateToStorage,
			stateFromStorage,
		),
		entcrud.Bind(lrov1.OperationFields.Verb, lroent.FieldVerb).Filter().Order(),
		entcrud.Bind(lrov1.OperationFields.TargetResource, lroent.FieldTargetResource).Filter().Order(),
		entcrud.Bind(lrov1.OperationFields.Stage, lroent.FieldStage).Filter().Order(),
		entcrud.Bind(lrov1.OperationFields.ProgressPercent, lroent.FieldProgressPercent).Filter().Order().Nullable(),
		entcrud.Bind(lrov1.OperationFields.CancelRequested, lroent.FieldCancelRequested).Filter().Order().WithCursorConverter(boolCursorConverter),
		entcrud.Bind(lrov1.OperationFields.CreateTime, lroent.FieldCreateTime).Filter().Order().WithCursorConverter(timeCursorConverter),
		entcrud.Bind(lrov1.OperationFields.StartTime, lroent.FieldStartTime).Filter().Order().Nullable().WithCursorConverter(timeCursorConverter),
		entcrud.Bind(lrov1.OperationFields.EndTime, lroent.FieldEndTime).Filter().Order().Nullable().WithCursorConverter(timeCursorConverter),
		entcrud.DefaultOrder(lrov1.OperationFields.CreateTime, corecrud.OrderDescending),
		entcrud.CursorKey[string](lroent.FieldID, corecrud.OrderAscending),
	)
	if err != nil {
		panic("lro: build ListFields: " + err.Error())
	}
	return fields
}

func boolCursorConverter(raw any) (any, error) {
	switch v := raw.(type) {
	case bool:
		return v, nil
	case int64:
		return v != 0, nil
	case int:
		return v != 0, nil
	default:
		return nil, fmt.Errorf("unexpected bool cursor value %T", raw)
	}
}

func timeCursorConverter(raw any) (any, error) {
	switch v := raw.(type) {
	case time.Time:
		return v, nil
	case string:
		return parseSQLTime(v)
	case []byte:
		return parseSQLTime(string(v))
	default:
		return nil, fmt.Errorf("unexpected time cursor value %T", raw)
	}
}

func parseSQLTime(raw string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized SQL timestamp %q", raw)
}

type sqlListQuery struct {
	exec      SQLExecutor
	dialect   string
	scope     string
	modifiers []func(*entsql.Selector)
	limit     int
	hasLimit  bool
	offset    int
	hasOffset bool
}

var _ entcrud.EntListQuery[*operationRow, *sqlListQuery, *sqlListQuery] = (*sqlListQuery)(nil)

func (q *sqlListQuery) Clone() *sqlListQuery {
	return &sqlListQuery{
		exec:      q.exec,
		dialect:   q.dialect,
		scope:     q.scope,
		modifiers: slices.Clone(q.modifiers),
		limit:     q.limit,
		hasLimit:  q.hasLimit,
		offset:    q.offset,
		hasOffset: q.hasOffset,
	}
}

func (q *sqlListQuery) Modify(fns ...func(*entsql.Selector)) *sqlListQuery {
	q.modifiers = append(q.modifiers, fns...)
	return q
}

func (q *sqlListQuery) Limit(limit int) *sqlListQuery {
	q.limit = limit
	q.hasLimit = true
	return q
}

func (q *sqlListQuery) Offset(offset int) *sqlListQuery {
	q.offset = offset
	q.hasOffset = true
	return q
}

func (q *sqlListQuery) Count(ctx context.Context) (int, error) {
	b := entsql.Dialect(q.dialect)
	sel := b.Select(entsql.Count("*")).From(b.Table(lroent.Table))
	sel.Where(entsql.EQ(sel.C(lroent.FieldScope), q.scope))
	for _, mod := range q.modifiers {
		mod(sel)
	}
	query, args := sel.Query()
	rows, err := q.exec.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var count int
	if err := rows.Scan(&count); err != nil {
		return 0, err
	}
	return count, rows.Err()
}

func (q *sqlListQuery) All(ctx context.Context) ([]*operationRow, error) {
	b := entsql.Dialect(q.dialect)
	sel := b.Select(lroent.Columns...).From(b.Table(lroent.Table))
	sel.Where(entsql.EQ(sel.C(lroent.FieldScope), q.scope))
	for _, mod := range q.modifiers {
		mod(sel)
	}
	if q.hasOffset && q.offset > 0 {
		sel.Offset(q.offset)
	}
	if q.hasLimit {
		sel.Limit(q.limit)
	}
	query, args := sel.Query()
	return queryOperationRows(ctx, q.exec, query, args...)
}

func (m *Manager) rowToDTO(row *operationRow) (*lrov1.Operation, error) {
	dto, err := operationMapper.TryToDTO(row)
	if err != nil {
		return nil, err
	}
	return operationPlan.ToResponse(dto)
}

func (m *Manager) listScopedOperations(
	ctx context.Context,
	scope string,
	collection string,
	req *lrov1.ListOperationsRequest,
) (*lrov1.ListOperationsResponse, error) {
	prepared, err := operationPlan.PrepareList(corecrud.ListInput{
		Collection:   collection,
		PageSize:     req.GetPageSize(),
		PageToken:    req.GetPageToken(),
		Skip:         req.GetSkip(),
		Filter:       req.GetFilter(),
		OrderBy:      req.GetOrderBy(),
		IncludeTotal: req.GetIncludeTotal(),
	})
	if err != nil {
		return nil, err
	}

	builder := &sqlListQuery{
		exec:    m.db,
		dialect: m.dialect,
		scope:   scope,
	}
	result, err := entcrud.List[*operationRow, *sqlListQuery](
		ctx,
		builder,
		prepared,
		operationListFields,
		[]byte(scope),
	)
	if err != nil {
		return nil, err
	}

	dtos, err := operationMapper.TryToDTOs(result.Items())
	if err != nil {
		return nil, err
	}
	cleaned, err := operationPlan.ToResponses(dtos)
	if err != nil {
		return nil, err
	}
	return &lrov1.ListOperationsResponse{
		Operations:    cleaned,
		NextPageToken: result.NextPageToken(),
		TotalSize:     result.TotalSizePtr(),
	}, nil
}
