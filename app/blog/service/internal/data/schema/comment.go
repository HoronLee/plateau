package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Comment stores dual-mode (OIDC user + anonymous guest) nested comments across posts, pages, and /links.
type Comment struct{ ent.Schema }

func (Comment) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("target_type").NotEmpty().Immutable(),
		field.String("target_id").Default("").Immutable(),
		field.String("post_owner_id").Default(""),
		field.String("root_id").Default("").Immutable(),
		field.String("parent_id").Default("").Immutable(),
		field.String("reply_to_name").Default(""),
		field.String("owner_id").Default(""),
		field.String("guest_name").Default(""),
		field.String("guest_email").Default(""),
		field.String("guest_website").Default(""),
		field.Text("content_markdown").Default(""),
		field.Bool("pinned").Default(false),
		field.Bool("deleted").Default(false),
		field.String("client_ip").Default(""),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Comment) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("target_type", "target_id", "root_id", "pinned", "create_time"),
		index.Fields("root_id", "create_time"),
		index.Fields("post_owner_id", "create_time"),
		index.Fields("create_time"),
	}
}

func (Comment) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "comments"}}
}
