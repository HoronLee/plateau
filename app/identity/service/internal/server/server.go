package server

import (
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(identityauthn.NewSessionAuthenticator, identityauthn.NewServiceAuthenticator, auditnats.NewDefault, openfga.NewDefault, NewGRPCServer, NewHTTPServer)
