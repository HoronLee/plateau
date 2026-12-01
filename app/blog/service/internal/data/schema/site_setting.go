package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

// SiteSetting stores singleton global configuration per blog instance.
type SiteSetting struct{ ent.Schema }

func (SiteSetting) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("title").NotEmpty(),
		field.String("subtitle").Default(""),
		field.String("description").Default(""),
		field.String("logo_uri").Default(""),
		field.String("favicon_uri").Default(""),
		field.String("announcement").Default(""),
		field.String("footer_text").Default(""),
		field.JSON("social_links", []SocialLinkItem{}).
			Default([]SocialLinkItem{}).
			SchemaType(map[string]string{dialect.Postgres: "jsonb"}).
			Annotations(entsql.Default("[]")),
		field.String("etag").NotEmpty(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
		field.Bool("allow_anonymous_comment").Default(true),
	}
}

func (SiteSetting) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "site_settings"}}
}
