// Package server wires DevOps HTTP (Tenant JWT + /v2/token) and gRPC (Service JWT) transports, audit, and OpenFGA.
package server

import (
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet wires DevOps transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	jwt.NewDefault,
	auditnats.NewDefault,
	openfga.NewDefault,
	wire.Bind(new(biz.PermissionChecker), new(*openfga.Authorizer)),
	NewHTTPServer,
	NewGRPCServer,
)
