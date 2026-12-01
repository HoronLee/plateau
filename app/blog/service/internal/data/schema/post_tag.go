package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// PostTag maps ordered tag associations for a post.
type PostTag struct{ ent.Schema }

func (PostTag) Fields() []ent.Field {
	return []ent.Field{
		field.Int64("id"),
		field.String("post_id").NotEmpty(),
		field.String("tag_id").NotEmpty(),
		field.Int32("sort_order").Default(0),
	}
}

func (PostTag) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("post_id", "tag_id").Unique(),
		index.Fields("tag_id"),
	}
}

func (PostTag) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "post_tags"}}
}
