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

// FriendLink stores structured external blog/site cards belonging to a LinkGroup.
type FriendLink struct{ ent.Schema }

func (FriendLink) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("group_id").NotEmpty(),
		field.String("author").Default(""),
		field.String("sitenick").Default(""),
		field.String("title").NotEmpty(),
		field.String("description").Default(""),
		field.String("site_uri").NotEmpty(),
		field.String("feed_uri").Default(""),
		field.String("icon_uri").Default(""),
		field.String("avatar_uri").Default(""),
		field.JSON("archs", []string{}).
			Default([]string{}).
			SchemaType(map[string]string{dialect.Postgres: "jsonb"}).
			Annotations(entsql.Default("[]")),
		field.String("established_date").Default(""),
		field.String("comment").Default(""),
		field.String("error_note").Default(""),
		field.Int32("sort_order").Default(0),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (FriendLink) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "sort_order", "create_time"),
	}
}

func (FriendLink) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "friend_links"}}
}
