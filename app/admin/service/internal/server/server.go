// Package server wires Admin HTTP and MCP transports, dual-audience JWT authentication, and OpenFGA authorization.
package server

import (
	auditkafka "github.com/Servora-Kit/plateau/security/audit/kafka"
	"github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/google/wire"
)

// ProviderSet provides Admin transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	registry.NewRegistrar,
	registry.NewDiscovery,
	NewHTTPJWTAuthenticator,
	jwt.NewDefault,
	auditkafka.NewDefault,
	openfga.NewDefault,
	NewMCPServer,
	NewHTTPServer,
)
