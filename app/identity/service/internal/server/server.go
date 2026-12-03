package server

import (
	identityauthn "github.com/Servora-Kit/plateau/app/identity/service/internal/authn"
	auditkafka "github.com/Servora-Kit/plateau/security/audit/kafka"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(registry.NewRegistrar, identityauthn.NewSessionAuthenticator, identityauthn.NewServiceAuthenticator, auditkafka.NewDefault, openfga.NewDefault, NewGRPCServer, NewHTTPServer)
