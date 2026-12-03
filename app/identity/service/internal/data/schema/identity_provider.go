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

// IdentityProvider stores one dynamically configured external OIDC or OAuth 2.0 identity provider.
type IdentityProvider struct{ ent.Schema }

func (IdentityProvider) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("template").NotEmpty().Immutable(),
		field.String("status").Default("active"),
		field.String("display_name").NotEmpty(),
		field.String("description").Optional().Nillable(),
		field.String("logo_uri").Optional().Nillable(),
		field.String("issuer").Optional().Nillable(),
		field.String("client_id").NotEmpty(),
		field.Bytes("client_secret_ciphertext").NotEmpty().Sensitive(),
		field.String("client_secret_prefix").NotEmpty(),
		field.JSON("scopes", []string{}).
			Default([]string{}).
			SchemaType(map[string]string{dialect.Postgres: "jsonb"}).
			Annotations(entsql.Default("[]")),
		field.Bool("allow_auto_signup").Default(true),
		field.String("email_linking_policy").Default("prompt_password"),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (IdentityProvider) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("status"),
		index.Fields("template"),
		index.Fields("create_time"),
	}
}

func (IdentityProvider) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "identity_providers"}}
}
