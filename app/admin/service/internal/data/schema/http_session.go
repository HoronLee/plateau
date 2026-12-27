package schema

import (
	"entgo.io/ent"
	entmixin "github.com/Servora-Kit/servora/infra/entgo/mixin"
)

// HTTPSession defines the SCS store in Admin's own PostgreSQL database.
type HTTPSession struct{ ent.Schema }

func (HTTPSession) Mixin() []ent.Mixin {
	return []ent.Mixin{entmixin.HTTPSessionMixin{}}
}
