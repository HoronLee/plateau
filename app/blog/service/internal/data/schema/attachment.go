package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Attachment stores metadata and upload status for S3-backed studio assets.
type Attachment struct{ ent.Schema }

func (Attachment) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").Immutable(),
		field.String("owner_id").NotEmpty().Immutable(),
		field.String("filename").NotEmpty(),
		field.String("mime_type").Default("application/octet-stream"),
		field.String("kind").Default("file"),
		field.Int64("size_bytes").Default(0),
		field.String("object_key").NotEmpty().Unique(),
		field.String("status").Default("uploading"),
		field.String("etag").NotEmpty(),
		field.Time("create_time").Default(time.Now).Immutable(),
		field.Time("update_time").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Attachment) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("owner_id", "status", "create_time"),
		index.Fields("status", "kind", "create_time"),
	}
}

func (Attachment) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "attachments"}}
}
