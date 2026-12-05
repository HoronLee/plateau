// Package security provides shared Plateau security value types.
package security

import (
	"context"
	"strings"
)

// ActorType identifies an execution actor category.
type ActorType string

const (
	ActorTypeHuman          ActorType = "human"
	ActorTypeServiceAccount ActorType = "service_account"
	ActorTypeService        ActorType = "service"
	ActorTypeAnonymous      ActorType = "anonymous"
)

// Actor identifies the stable execution identity for a request or business action.
type Actor struct {
	Type ActorType
	ID   string
}

// Valid reports whether the Actor satisfies Plateau's identity invariant.
func (actor Actor) Valid() bool {
	switch actor.Type {
	case ActorTypeHuman, ActorTypeServiceAccount, ActorTypeService:
		return actor.ID != ""
	case ActorTypeAnonymous:
		return actor.ID == ""
	default:
		return false
	}
}

type actorContextKey struct{}

// WithActor stores actor as an in-process context value. It does not authenticate
// credentials, authorize an operation, or load business facts.
func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorContextKey{}, actor)
}

// ActorFrom returns the valid Actor stored in ctx.
func ActorFrom(ctx context.Context) (Actor, bool) {
	if ctx == nil {
		return Actor{}, false
	}
	actor, ok := ctx.Value(actorContextKey{}).(Actor)
	if !ok || !actor.Valid() {
		return Actor{}, false
	}
	return actor, true
}

type clientIDContextKey struct{}

// WithClientID stores a verified OAuth client identifier in ctx for downstream
// accountability (such as audit events and MCP introspection). Empty values are ignored.
func WithClientID(ctx context.Context, clientID string) context.Context {
	trimmed := strings.TrimSpace(clientID)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, clientIDContextKey{}, trimmed)
}

// ClientIDFrom returns the verified OAuth client identifier stored in ctx.
func ClientIDFrom(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	clientID, ok := ctx.Value(clientIDContextKey{}).(string)
	if !ok || clientID == "" {
		return "", false
	}
	return clientID, true
}
