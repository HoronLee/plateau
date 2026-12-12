package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/Servora-Kit/servora/infra/entgo/mixin"
)

// Post stores blog articles, derived metadata, and publication lifecycle state.
type Post struct{ ent.Schema }

func (Post) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("slug").NotEmpty(),
		field.JSON("previous_slugs", []string{}).
			Default([]string{}).
			SchemaType(map[string]string{dialect.Postgres: "jsonb"}).
			Annotations(entsql.Default("[]")),
		field.String("owner_id").NotEmpty().Immutable(),
		field.String("category_id").Optional().Nillable(),
		field.String("title").NotEmpty(),
		field.String("summary").Default(""),
		field.String("cover_uri").Optional().Nillable(),
		field.Text("content_markdown").Default(""),
		field.Text("plain_content").Default(""),
		field.Int32("reading_time_minutes").Default(1),
		field.Int32("word_count").Default(0),
		field.Bool("pinned").Default(false),
		field.String("status").Default("draft"),
		field.String("etag").NotEmpty(),
		field.Time("publish_time").Optional().Nillable(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Post) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.SoftDeleteMixin{},
	}
}

func (Post) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("slug"),
		index.Fields("status", "pinned", "publish_time"),
		index.Fields("owner_id", "create_time"),
		index.Fields("category_id"),
	}
}

func (Post) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "posts"}}
}
