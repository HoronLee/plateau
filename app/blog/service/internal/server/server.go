// Package server wires Blog HTTP and gRPC transports, SCS session authentication, audit, and OpenFGA authorization.
package server

import (
	auditkafka "github.com/HoronLee/plateau/security/audit/kafka"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/google/wire"
)

// ProviderSet wires Blog transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	registry.NewRegistrar,
	session.NewUserAuthenticator,
	auditkafka.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
