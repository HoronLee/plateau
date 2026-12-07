package server

import (
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	auditkafka "github.com/HoronLee/plateau/security/audit/kafka"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/Servora-Kit/servora/core/registry"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(registry.NewRegistrar, identityauthn.NewSessionAuthenticator, identityauthn.NewServiceAuthenticator, auditkafka.NewDefault, openfga.NewDefault, NewGRPCServer, NewHTTPServer)
