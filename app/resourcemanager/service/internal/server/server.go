// Package server wires ResourceManager HTTP (Tenant JWT) and gRPC (Service JWT) transports, audit, and OpenFGA.
package server

import (
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet wires ResourceManager transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	jwt.NewDefault,
	auditnats.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
