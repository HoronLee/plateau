// Package server wires Blog HTTP and gRPC transports, SCS session authentication, audit, and OpenFGA authorization.
package server

import (
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet wires Blog transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	session.NewUserAuthenticator,
	auditnats.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
