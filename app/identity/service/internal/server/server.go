package server

import (
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	auditkafka "github.com/HoronLee/plateau/security/audit/kafka"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(identityauthn.NewSessionAuthenticator, identityauthn.NewServiceAuthenticator, auditkafka.NewDefault, openfga.NewDefault, NewGRPCServer, NewHTTPServer)
