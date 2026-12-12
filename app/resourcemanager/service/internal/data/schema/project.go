package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/Servora-Kit/servora/infra/entgo/mixin"
)

// Project stores tenant projects owned by a single parent organization.
type Project struct{ ent.Schema }

func (Project) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").NotEmpty().Immutable(),
		field.String("slug").NotEmpty(),
		field.String("display_name").NotEmpty(),
		field.String("description").Optional().Nillable(),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Project) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.SoftDeleteMixin{},
	}
}

func (Project) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("organization_id", "slug"),
		index.Fields("organization_id", "create_time"),
	}
}

func (Project) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "projects"}}
}
