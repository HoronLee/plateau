package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ServiceAccount stores project-scoped machine identities backed by Identity OAuth2 clients.
type ServiceAccount struct{ ent.Schema }

func (ServiceAccount) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("organization_id").NotEmpty().Immutable(),
		field.String("project_id").NotEmpty().Immutable(),
		field.String("account_id").NotEmpty().Immutable(),
		field.String("oauth2_client_id").NotEmpty().Immutable(),
		field.String("display_name").MaxLen(100).Optional().Nillable(),
		field.String("description").MaxLen(256).Optional().Nillable(),
		field.String("state").NotEmpty().Default("active"),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ServiceAccount) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("project_id", "account_id").Unique(),
		index.Fields("oauth2_client_id").Unique(),
		index.Fields("project_id", "create_time"),
		index.Fields("organization_id"),
	}
}

func (ServiceAccount) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "service_accounts"}}
}
