package biz

import "github.com/google/wire"

var ProviderSet = wire.NewSet(
	NewSecretAEAD,
	NewSessionUsecase,
	NewAuthenticationUsecase,
	NewAccountUsecase,
	NewUserUsecase,
	NewOAuthClientUsecase,
	NewIdentityProviderUsecase,
	NewUserInitializer,
)
