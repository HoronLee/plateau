package lro

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"entgo.io/ent"
	entsql "entgo.io/ent/dialect/sql"
	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
	lroent "github.com/HoronLee/plateau/infra/lro/ent"
	"google.golang.org/protobuf/encoding/protojson"
)

// SQLExecutor is the minimal standard SQL execution surface satisfied by
// *sql.DB, *sql.Tx, and Ent *ent.Client / *ent.Tx with --feature=sql/execquery.
type SQLExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error)
}

type operationRow struct {
	ID              string
	Scope           string
	TaskType        string
	Payload         []byte
	RequestID       *string
	State           string
	Verb            string
	TargetResource  string
	ProgressPercent *int32
	Stage           string
	Attributes      map[string]string
	CancelRequested bool
	CreateTime      time.Time
	UpdateTime      time.Time
	StartTime       *time.Time
	EndTime         *time.Time

	errorVal     *lrov1.OperationError
	selectValues entsql.SelectValues
}

func (r *operationRow) Value(name string) (ent.Value, error) {
	return r.selectValues.Get(name)
}

func scanOperationRows(rows *stdsql.Rows) ([]*operationRow, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []*operationRow
	for rows.Next() {
		row := &operationRow{}
		targets := make([]any, len(cols))

		var (
			id              stdsql.NullString
			scope           stdsql.NullString
			taskType        stdsql.NullString
			payload         []byte
			requestID       stdsql.NullString
			state           stdsql.NullString
			verb            stdsql.NullString
			targetResource  stdsql.NullString
			progressPercent stdsql.NullInt32
			stage           stdsql.NullString
			attributesRaw   []byte
			cancelRequested stdsql.NullBool
			errorRaw        []byte
			createTime      stdsql.NullTime
			updateTime      stdsql.NullTime
			startTime       stdsql.NullTime
			endTime         stdsql.NullTime
		)

		for i, col := range cols {
			switch col {
			case lroent.FieldID:
				targets[i] = &id
			case lroent.FieldScope:
				targets[i] = &scope
			case lroent.FieldTaskType:
				targets[i] = &taskType
			case lroent.FieldPayload:
				targets[i] = &payload
			case lroent.FieldRequestID:
				targets[i] = &requestID
			case lroent.FieldState:
				targets[i] = &state
			case lroent.FieldVerb:
				targets[i] = &verb
			case lroent.FieldTargetResource:
				targets[i] = &targetResource
			case lroent.FieldProgressPercent:
				targets[i] = &progressPercent
			case lroent.FieldStage:
				targets[i] = &stage
			case lroent.FieldAttributes:
				targets[i] = &attributesRaw
			case lroent.FieldCancelRequested:
				targets[i] = &cancelRequested
			case lroent.FieldErrorJSON:
				targets[i] = &errorRaw
			case lroent.FieldCreateTime:
				targets[i] = &createTime
			case lroent.FieldUpdateTime:
				targets[i] = &updateTime
			case lroent.FieldStartTime:
				targets[i] = &startTime
			case lroent.FieldEndTime:
				targets[i] = &endTime
			default:
				targets[i] = new(entsql.UnknownType)
			}
		}

		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}

		row.ID = id.String
		row.Scope = scope.String
		row.TaskType = taskType.String
		row.Payload = payload
		if requestID.Valid {
			v := requestID.String
			row.RequestID = &v
		}
		row.State = state.String
		row.Verb = verb.String
		row.TargetResource = targetResource.String
		if progressPercent.Valid {
			v := progressPercent.Int32
			row.ProgressPercent = &v
		}
		row.Stage = stage.String
		if len(attributesRaw) > 0 && string(attributesRaw) != "null" {
			var attrs map[string]string
			if err := json.Unmarshal(attributesRaw, &attrs); err != nil {
				return nil, fmt.Errorf("lro: decode attributes json: %w", err)
			}
			row.Attributes = attrs
		}
		row.CancelRequested = cancelRequested.Bool
		if len(errorRaw) > 0 && string(errorRaw) != "null" {
			opErr := &lrov1.OperationError{}
			if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(errorRaw, opErr); err != nil {
				return nil, fmt.Errorf("lro: decode error_json: %w", err)
			}
			row.errorVal = opErr
		}
		row.CreateTime = createTime.Time
		row.UpdateTime = updateTime.Time
		if startTime.Valid {
			t := startTime.Time
			row.StartTime = &t
		}
		if endTime.Valid {
			t := endTime.Time
			row.EndTime = &t
		}

		for i, col := range cols {
			if !lroent.ValidColumn(col) {
				row.selectValues.Set(col, targets[i])
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func queryOperationRows(ctx context.Context, exec SQLExecutor, query string, args ...any) ([]*operationRow, error) {
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanOperationRows(rows)
}

func querySingleRow(ctx context.Context, exec SQLExecutor, query string, args ...any) (*operationRow, error) {
	items, err := queryOperationRows(ctx, exec, query, args...)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, stdsql.ErrNoRows
	}
	return items[0], nil
}

func (m *Manager) selectOneWhere(ctx context.Context, exec SQLExecutor, pred func(*entsql.Selector) *entsql.Predicate) (*operationRow, error) {
	b := entsql.Dialect(m.dialect)
	sel := b.Select(lroent.Columns...).From(b.Table(lroent.Table))
	sel.Where(pred(sel))
	q, args := sel.Query()
	return querySingleRow(ctx, exec, q, args...)
}

func (m *Manager) selectByID(ctx context.Context, exec SQLExecutor, opID string) (*operationRow, error) {
	return m.selectOneWhere(ctx, exec, func(sel *entsql.Selector) *entsql.Predicate {
		return entsql.EQ(sel.C(lroent.FieldID), opID)
	})
}

func (m *Manager) selectByScopedID(ctx context.Context, exec SQLExecutor, scope, opID string) (*operationRow, error) {
	return m.selectOneWhere(ctx, exec, func(sel *entsql.Selector) *entsql.Predicate {
		return entsql.And(
			entsql.EQ(sel.C(lroent.FieldID), opID),
			entsql.EQ(sel.C(lroent.FieldScope), scope),
		)
	})
}

func (m *Manager) selectByRequestID(ctx context.Context, exec SQLExecutor, scope, verb, requestID string) (*operationRow, error) {
	return m.selectOneWhere(ctx, exec, func(sel *entsql.Selector) *entsql.Predicate {
		return entsql.And(
			entsql.EQ(sel.C(lroent.FieldScope), scope),
			entsql.EQ(sel.C(lroent.FieldVerb), verb),
			entsql.EQ(sel.C(lroent.FieldRequestID), requestID),
		)
	})
}

func (m *Manager) insertOrReplay(ctx context.Context, exec SQLExecutor, row *operationRow) (*operationRow, bool, error) {
	if row.RequestID != nil {
		existing, err := m.selectByRequestID(ctx, exec, row.Scope, row.Verb, *row.RequestID)
		if err == nil {
			if existing.TargetResource != row.TargetResource {
				return nil, false, lrov1.ErrorLroErrorReasonRequestIdConflict(
					"request_id %q is already bound to target_resource %q",
					*row.RequestID, existing.TargetResource,
				)
			}
			return existing, true, nil
		}
		if !errors.Is(err, stdsql.ErrNoRows) {
			return nil, false, err
		}
	}

	attrsMap := row.Attributes
	if attrsMap == nil {
		attrsMap = map[string]string{}
	}
	attrsJSON, err := json.Marshal(attrsMap)
	if err != nil {
		return nil, false, fmt.Errorf("lro: encode attributes: %w", err)
	}

	payload := row.Payload
	if payload == nil {
		payload = []byte{}
	}

	var reqIDArg any
	if row.RequestID != nil {
		reqIDArg = *row.RequestID
	}

	ins := entsql.Dialect(m.dialect).
		Insert(lroent.Table).
		Columns(
			lroent.FieldID,
			lroent.FieldScope,
			lroent.FieldTaskType,
			lroent.FieldPayload,
			lroent.FieldRequestID,
			lroent.FieldState,
			lroent.FieldVerb,
			lroent.FieldTargetResource,
			lroent.FieldProgressPercent,
			lroent.FieldStage,
			lroent.FieldAttributes,
			lroent.FieldCancelRequested,
			lroent.FieldErrorJSON,
			lroent.FieldCreateTime,
			lroent.FieldUpdateTime,
			lroent.FieldStartTime,
			lroent.FieldEndTime,
		).
		Values(
			row.ID,
			row.Scope,
			row.TaskType,
			payload,
			reqIDArg,
			row.State,
			row.Verb,
			row.TargetResource,
			nil,
			row.Stage,
			string(attrsJSON),
			false,
			nil,
			row.CreateTime,
			row.UpdateTime,
			nil,
			nil,
		)
	if row.RequestID != nil {
		ins.OnConflict(
			entsql.ConflictColumns(lroent.FieldScope, lroent.FieldVerb, lroent.FieldRequestID),
			entsql.DoNothing(),
		)
	}

	q, args := ins.Query()
	res, err := exec.ExecContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}

	if row.RequestID != nil {
		affected, affErr := res.RowsAffected()
		if affErr == nil && affected == 0 {
			existing, selErr := m.selectByRequestID(ctx, exec, row.Scope, row.Verb, *row.RequestID)
			if selErr != nil {
				return nil, false, selErr
			}
			if existing.TargetResource != row.TargetResource {
				return nil, false, lrov1.ErrorLroErrorReasonRequestIdConflict(
					"request_id %q is already bound to target_resource %q",
					*row.RequestID, existing.TargetResource,
				)
			}
			return existing, true, nil
		}
	}
	return row, false, nil
}

func (m *Manager) claimPendingToRunning(ctx context.Context, opID string, now time.Time) (bool, error) {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldState, stateRunning).
		Set(lroent.FieldStartTime, now).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.EQ(lroent.FieldState, statePending),
		))
	q, args := upd.Query()
	res, err := m.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (m *Manager) touchRunning(ctx context.Context, opID string, now time.Time) error {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.EQ(lroent.FieldState, stateRunning),
		))
	q, args := upd.Query()
	_, err := m.db.ExecContext(ctx, q, args...)
	return err
}

func (m *Manager) updateProgressRow(ctx context.Context, opID, stage string, percent int32, attrs map[string]string, now time.Time) error {
	current, err := m.selectByID(ctx, m.db, opID)
	if err != nil {
		return err
	}
	if current.State != stateRunning {
		return nil
	}
	merged := maps.Clone(current.Attributes)
	if merged == nil {
		merged = make(map[string]string, len(attrs))
	}
	maps.Copy(merged, attrs)
	attrsJSON, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("lro: encode attributes: %w", err)
	}

	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldStage, stage).
		Set(lroent.FieldProgressPercent, percent).
		Set(lroent.FieldAttributes, string(attrsJSON)).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.EQ(lroent.FieldState, stateRunning),
		))
	q, args := upd.Query()
	_, err = m.db.ExecContext(ctx, q, args...)
	return err
}

func (m *Manager) markSucceeded(ctx context.Context, opID string, now time.Time) error {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldState, stateSucceeded).
		Set(lroent.FieldProgressPercent, int32(100)).
		Set(lroent.FieldPayload, []byte{}).
		Set(lroent.FieldEndTime, now).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.In(lroent.FieldState, statePending, stateRunning),
		))
	q, args := upd.Query()
	_, err := m.db.ExecContext(ctx, q, args...)
	return err
}

func (m *Manager) markFailed(ctx context.Context, opID string, opErr *lrov1.OperationError, now time.Time) error {
	rawErr, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(opErr)
	if err != nil {
		return fmt.Errorf("lro: encode error_json: %w", err)
	}
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldState, stateFailed).
		Set(lroent.FieldErrorJSON, string(rawErr)).
		Set(lroent.FieldPayload, []byte{}).
		Set(lroent.FieldEndTime, now).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.In(lroent.FieldState, statePending, stateRunning),
		))
	q, args := upd.Query()
	_, err = m.db.ExecContext(ctx, q, args...)
	return err
}

func (m *Manager) markCancelledFromPending(ctx context.Context, scope, opID string, now time.Time) (bool, error) {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldState, stateCancelled).
		Set(lroent.FieldCancelRequested, true).
		Set(lroent.FieldPayload, []byte{}).
		Set(lroent.FieldEndTime, now).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.EQ(lroent.FieldScope, scope),
			entsql.EQ(lroent.FieldState, statePending),
		))
	q, args := upd.Query()
	res, err := m.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (m *Manager) markCancelledFromWorker(ctx context.Context, opID string, now time.Time) error {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldState, stateCancelled).
		Set(lroent.FieldCancelRequested, true).
		Set(lroent.FieldPayload, []byte{}).
		Set(lroent.FieldEndTime, now).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.In(lroent.FieldState, statePending, stateRunning),
		))
	q, args := upd.Query()
	_, err := m.db.ExecContext(ctx, q, args...)
	return err
}

func (m *Manager) markCancelRequested(ctx context.Context, scope, opID string, now time.Time) (bool, error) {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldCancelRequested, true).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.EQ(lroent.FieldScope, scope),
			entsql.EQ(lroent.FieldState, stateRunning),
		))
	q, args := upd.Query()
	res, err := m.db.ExecContext(ctx, q, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (m *Manager) listStalePendingRows(ctx context.Context, cutoff time.Time, limit int) ([]*operationRow, error) {
	b := entsql.Dialect(m.dialect)
	sel := b.Select(lroent.Columns...).From(b.Table(lroent.Table))
	sel.Where(entsql.And(
		entsql.EQ(sel.C(lroent.FieldState), statePending),
		entsql.LTE(sel.C(lroent.FieldUpdateTime), cutoff),
	))
	sel.OrderBy(entsql.Asc(sel.C(lroent.FieldUpdateTime)))
	sel.Limit(limit)
	q, args := sel.Query()
	return queryOperationRows(ctx, m.db, q, args...)
}

func (m *Manager) touchPending(ctx context.Context, opID string, now time.Time) error {
	upd := entsql.Dialect(m.dialect).
		Update(lroent.Table).
		Set(lroent.FieldUpdateTime, now).
		Where(entsql.And(
			entsql.EQ(lroent.FieldID, opID),
			entsql.EQ(lroent.FieldState, statePending),
		))
	q, args := upd.Query()
	_, err := m.db.ExecContext(ctx, q, args...)
	return err
}

func (m *Manager) deleteExpiredTerminalRows(ctx context.Context, cutoff time.Time) error {
	del := entsql.Dialect(m.dialect).
		Delete(lroent.Table).
		Where(entsql.And(
			entsql.In(lroent.FieldState, stateSucceeded, stateFailed, stateCancelled),
			entsql.NotNull(lroent.FieldEndTime),
			entsql.LTE(lroent.FieldEndTime, cutoff),
		))
	q, args := del.Query()
	_, err := m.db.ExecContext(ctx, q, args...)
	return err
}
