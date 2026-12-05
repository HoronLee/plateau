// Package server wires ResourceManager HTTP (Tenant JWT) and gRPC (Service JWT) transports, audit, and OpenFGA.
package server

import (
	auditkafka "github.com/Servora-Kit/plateau/security/audit/kafka"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/google/wire"
)

// ProviderSet wires ResourceManager transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	registry.NewRegistrar,
	registry.NewDiscovery,
	jwt.NewDefault,
	auditkafka.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
