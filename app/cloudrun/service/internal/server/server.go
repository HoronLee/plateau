// Package server wires CloudRun HTTP (Tenant JWT) and gRPC (Service JWT) transports, audit, and OpenFGA.
package server

import (
	auditkafka "github.com/HoronLee/plateau/security/audit/kafka"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/google/wire"
)

// ProviderSet wires CloudRun transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	registry.NewRegistrar,
	jwt.NewDefault,
	auditkafka.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
