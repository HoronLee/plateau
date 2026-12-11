// Package server wires ResourceManager HTTP (Tenant JWT) and gRPC (Service JWT) transports, audit, and OpenFGA.
package server

import (
	auditkafka "github.com/HoronLee/plateau/security/audit/kafka"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet wires ResourceManager transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	jwt.NewDefault,
	auditkafka.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
