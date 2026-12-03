package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// FederatedIdentity binds one external identity provider subject to one identity user.
type FederatedIdentity struct{ ent.Schema }

func (FederatedIdentity) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("user_id").NotEmpty().Immutable(),
		field.String("idp_id").NotEmpty().Immutable(),
		field.String("external_subject").NotEmpty().Immutable(),
		field.String("external_email").Optional().Nillable(),
		field.String("external_name").Optional().Nillable(),
		field.String("external_avatar").Optional().Nillable(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("last_login_time").Default(time.Now),
	}
}

func (FederatedIdentity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("idp_id", "external_subject").Unique(),
		index.Fields("user_id", "idp_id").Unique(),
		index.Fields("user_id"),
		index.Fields("idp_id"),
	}
}

func (FederatedIdentity) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "federated_identities"}}
}
