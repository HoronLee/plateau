package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// LinkGroup stores ordered sections for the public /links page.
type LinkGroup struct{ ent.Schema }

func (LinkGroup) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("title").NotEmpty(),
		field.String("description").Default(""),
		field.Int32("sort_order").Default(0),
		field.Bool("random_in_group").Default(false),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (LinkGroup) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("sort_order", "create_time"),
	}
}

func (LinkGroup) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "link_groups"}}
}
