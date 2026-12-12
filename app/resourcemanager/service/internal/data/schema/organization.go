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

// Organization stores top-level SaaS tenant organizations (personal and team).
type Organization struct{ ent.Schema }

func (Organization) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("slug").NotEmpty(),
		field.String("display_name").NotEmpty(),
		field.String("description").Optional().Nillable(),
		field.String("kind").NotEmpty().Immutable(),
		field.String("state").Default("active"),
		// Set exclusively for personal organizations; nullable UNIQUE enforces at most one personal org per user.
		field.String("owner_user_id").Optional().Nillable().Immutable(),
		field.String("freeze_reason").Optional().Nillable(),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Organization) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.SoftDeleteMixin{},
	}
}

func (Organization) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("slug"),
		index.Fields("owner_user_id").Unique(),
		index.Fields("kind", "state"),
		index.Fields("create_time"),
	}
}

func (Organization) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "organizations"}}
}
