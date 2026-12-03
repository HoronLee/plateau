package service

import "github.com/google/wire"

// ProviderSet provides all generated Identity service implementations.
var ProviderSet = wire.NewSet(NewAuthnService, NewSessionService, NewAccountService, NewUserService, NewOAuthClientService, NewIdentityProviderService)
