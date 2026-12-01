package schema

import (
	"entgo.io/ent"
	entmixin "github.com/Servora-Kit/plateau/infra/entgo/mixin"
)

// HTTPSession defines the table managed by the PostgreSQL SCS session store.
type HTTPSession struct{ ent.Schema }

func (HTTPSession) Mixin() []ent.Mixin {
	return []ent.Mixin{entmixin.HTTPSessionMixin{}}
}
