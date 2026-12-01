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

// Page stores standalone Markdown/MDC pages (such as /about or /links application guide).
type Page struct{ ent.Schema }

func (Page) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("slug").NotEmpty().Unique(),
		field.JSON("previous_slugs", []string{}).
			Default([]string{}).
			SchemaType(map[string]string{dialect.Postgres: "jsonb"}).
			Annotations(entsql.Default("[]")),
		field.String("title").NotEmpty(),
		field.String("summary").Default(""),
		field.String("cover_uri").Optional().Nillable(),
		field.String("icon").Default(""),
		field.Text("content_markdown").Default(""),
		field.Text("plain_content").Default(""),
		field.Int32("reading_time_minutes").Default(1),
		field.Int32("word_count").Default(0),
		field.Bool("show_in_nav").Default(false),
		field.Int32("sort_order").Default(0),
		field.String("status").Default("draft"),
		field.String("etag").NotEmpty(),
		field.Time("publish_time").Optional().Nillable(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
		field.Bool("allow_comment").Default(true),
	}
}

func (Page) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("status", "show_in_nav", "sort_order"),
		index.Fields("sort_order", "create_time"),
	}
}

func (Page) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "pages"}}
}
