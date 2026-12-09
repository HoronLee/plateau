// Package ent provides the shared 17-column OperationMixin for Plateau LRO persistence.
package ent

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"entgo.io/ent/schema/mixin"
	lrov1 "github.com/HoronLee/plateau/api/gen/go/plateau/lro/v1"
)

// Table holds the canonical SQL table name for long-running operations.
const Table = "operations"

// Canonical column names of the 17-column operations table.
const (
	FieldID              = "id"
	FieldScope           = "scope"
	FieldTaskType        = "task_type"
	FieldPayload         = "payload"
	FieldRequestID       = "request_id"
	FieldState           = "state"
	FieldVerb            = "verb"
	FieldTargetResource  = "target_resource"
	FieldProgressPercent = "progress_percent"
	FieldStage           = "stage"
	FieldAttributes      = "attributes"
	FieldCancelRequested = "cancel_requested"
	FieldErrorJSON       = "error_json"
	FieldCreateTime      = "create_time"
	FieldUpdateTime      = "update_time"
	FieldStartTime       = "start_time"
	FieldEndTime         = "end_time"
)

// Columns lists all 17 columns of the operations table in canonical scan order.
var Columns = []string{
	FieldID,
	FieldScope,
	FieldTaskType,
	FieldPayload,
	FieldRequestID,
	FieldState,
	FieldVerb,
	FieldTargetResource,
	FieldProgressPercent,
	FieldStage,
	FieldAttributes,
	FieldCancelRequested,
	FieldErrorJSON,
	FieldCreateTime,
	FieldUpdateTime,
	FieldStartTime,
	FieldEndTime,
}

var columnSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(Columns))
	for _, c := range Columns {
		m[c] = struct{}{}
	}
	return m
}()

// ValidColumn reports whether col is a defined column of the operations table.
func ValidColumn(col string) bool {
	_, ok := columnSet[col]
	return ok
}

// OperationMixin defines the 17-column operations table schema, idempotency unique
// index, and list/sweep indexes shared across Plateau services consuming LRO.
type OperationMixin struct {
	mixin.Schema
}

// Fields returns the 17 columns of the operations table.
func (OperationMixin) Fields() []ent.Field {
	timestamptz := map[string]string{dialect.Postgres: "timestamptz"}
	return []ent.Field{
		field.String(FieldID).MaxLen(64).NotEmpty().Immutable(),
		field.String(FieldScope).MaxLen(255).NotEmpty().Immutable(),
		field.String(FieldTaskType).MaxLen(128).NotEmpty().Immutable(),
		field.Bytes(FieldPayload),
		field.String(FieldRequestID).MaxLen(128).Optional().Nillable(),
		field.String(FieldState).MaxLen(32).NotEmpty(),
		field.String(FieldVerb).MaxLen(64).NotEmpty().Immutable(),
		field.String(FieldTargetResource).MaxLen(512).NotEmpty().Immutable(),
		field.Int32(FieldProgressPercent).Optional().Nillable().Min(0).Max(100),
		field.String(FieldStage).MaxLen(128).Default(""),
		field.JSON(FieldAttributes, map[string]string{}).Default(func() map[string]string {
			return map[string]string{}
		}),
		field.Bool(FieldCancelRequested).Default(false),
		field.JSON(FieldErrorJSON, &lrov1.OperationError{}).Optional(),
		field.Time(FieldCreateTime).Immutable().SchemaType(timestamptz),
		field.Time(FieldUpdateTime).SchemaType(timestamptz),
		field.Time(FieldStartTime).Optional().Nillable().SchemaType(timestamptz),
		field.Time(FieldEndTime).Optional().Nillable().SchemaType(timestamptz),
	}
}

// Indexes returns the idempotency unique index and list/sweep composite indexes.
func (OperationMixin) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields(FieldScope, FieldVerb, FieldRequestID).Unique(),
		index.Fields(FieldScope, FieldCreateTime, FieldID),
		index.Fields(FieldScope, FieldState, FieldCreateTime),
		index.Fields(FieldScope, FieldTargetResource, FieldCreateTime),
		index.Fields(FieldState, FieldUpdateTime),
		index.Fields(FieldState, FieldEndTime),
	}
}

// Annotations fixes the underlying SQL table name to "operations".
func (OperationMixin) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: Table}}
}
