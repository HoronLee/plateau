// Package server wires Blog HTTP and gRPC transports, SCS session authentication, audit, and OpenFGA authorization.
package server

import (
	auditkafka "github.com/Servora-Kit/plateau/security/audit/kafka"
	"github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/Servora-Kit/servora/obs/metrics"
	"github.com/google/wire"
)

// ProviderSet wires Blog transport servers and security middleware providers.
var ProviderSet = wire.NewSet(
	registry.NewRegistrar,
	metrics.New,
	session.NewUserAuthenticator,
	auditkafka.NewDefault,
	openfga.NewDefault,
	NewHTTPServer,
	NewGRPCServer,
)
