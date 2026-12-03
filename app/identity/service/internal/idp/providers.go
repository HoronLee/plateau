package idp

import "github.com/google/wire"

// ProviderSet wires the external identity provider adapter registry, cookie handshake manager, and HTTP handlers.
var ProviderSet = wire.NewSet(NewDefaultRegistry, NewHandshakeManager, NewHandler)
