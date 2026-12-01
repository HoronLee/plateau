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

// SocialLinkItem is the JSON persistence representation for external profile and site links.
type SocialLinkItem struct {
	Platform string `json:"platform"`
	URI      string `json:"uri"`
	Label    string `json:"label"`
}

// Profile stores OIDC upstream snapshots alongside blog-scoped persona overrides.
type Profile struct{ ent.Schema }

func (Profile) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("slug").NotEmpty().Unique(),
		field.String("oidc_name").Optional().Nillable(),
		field.String("oidc_nickname").Optional().Nillable(),
		field.String("oidc_preferred_username").Optional().Nillable(),
		field.String("oidc_picture").Optional().Nillable(),
		field.String("display_name_override").Optional().Nillable(),
		field.String("avatar_override").Optional().Nillable(),
		field.String("bio").Optional().Nillable(),
		field.JSON("social_links", []SocialLinkItem{}).
			Default([]SocialLinkItem{}).
			SchemaType(map[string]string{dialect.Postgres: "jsonb"}).
			Annotations(entsql.Default("[]")),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Profile) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("create_time"),
	}
}

func (Profile) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "profiles"}}
}
