package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
)

// Service stores the PostgreSQL thin catalog index for CloudRun services across regions.
type Service struct{ ent.Schema }

func (Service) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("project_id").NotEmpty().Immutable(),
		field.String("location_id").NotEmpty().Immutable(),
		field.String("service_id").NotEmpty().Immutable(),
		field.String("route_code").NotEmpty().MaxLen(biz.RouteCodeLength).Immutable(),
		field.String("display_name").Optional(),
		field.String("description").Optional().Nillable(),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Service) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("project_id", "location_id", "service_id").Unique(),
		index.Fields("route_code", "service_id").Unique(),
		index.Fields("project_id", "create_time"),
		index.Fields("project_id", "location_id", "create_time"),
	}
}

func (Service) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "services"}}
}
