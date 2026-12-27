// Package server wires Admin browser sessions, independent MCP Bearer authentication and OpenFGA authorization.
package server

import (
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet provides Admin transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	session.NewUserAuthenticator,
	jwt.NewDefault,
	auditnats.NewDefault,
	openfga.NewDefault,
	NewMCPServer,
	NewHTTPServer,
)
