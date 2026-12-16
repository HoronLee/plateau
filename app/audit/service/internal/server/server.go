// Package server wires the gRPC, internal HTTP, and NATS JetStream inbound transports for audit.service.
package server

import (
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet provides audit server-layer dependencies.
var ProviderSet = wire.NewSet(
	jwt.NewDefault,
	openfga.NewDefault,
	NewGRPCServer,
	NewHTTPServer,
	NewNATSServer,
)
