package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ProjectMember stores direct actor-to-project multi-role bindings scoped within an organization.
type ProjectMember struct{ ent.Schema }

func (ProjectMember) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").NotEmpty().Immutable(),
		field.String("project_id").NotEmpty().Immutable(),
		field.String("actor_type").NotEmpty().Immutable(),
		field.String("actor_id").NotEmpty().Immutable(),
		field.JSON("roles", []string{}).SchemaType(map[string]string{
			dialect.Postgres: "jsonb",
		}),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ProjectMember) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("project_id", "actor_type", "actor_id").Unique(),
		index.Fields("organization_id", "actor_type", "actor_id"),
		index.Fields("project_id", "create_time"),
	}
}

func (ProjectMember) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "project_members"}}
}
