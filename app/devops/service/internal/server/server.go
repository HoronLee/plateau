// Package server wires DevOps HTTP (Tenant JWT + /v2/token) and gRPC (Service JWT) transports, audit, and OpenFGA.
package server

import (
	"log/slog"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/devops/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/devops/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/devops/service/internal/zotauth"
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	"github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/google/wire"
)

// ProviderSet wires DevOps transport servers, Zot token handler, and security middleware providers.
var ProviderSet = wire.NewSet(
	jwt.NewDefault,
	auditnats.NewDefault,
	openfga.NewDefault,
	NewZotTokenHandler,
	NewHTTPServer,
	NewGRPCServer,
)

// NewZotTokenHandler loads the dedicated Zot token RSA keypair and constructs the /v2/token HTTP handler.
func NewZotTokenHandler(
	cfg *conf.Devops,
	jwtAuthnCfg *jwtconfpb.JwtAuthnConfig,
	jwtAuthn *jwt.Authenticator,
	authorizer *openfga.Authorizer,
	logger *slog.Logger,
) (*zotauth.Handler, error) {
	normCfg, err := biz.NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	zotCfg := normCfg.GetZotToken()
	signer, err := zotauth.LoadSignerFromFiles(
		zotCfg.GetSigningKeyPath(),
		zotCfg.GetCertPath(),
		normCfg.GetRegistryPublicUrl(),
		zotCfg.GetService(),
		time.Duration(zotCfg.GetTtlSeconds())*time.Second,
	)
	if err != nil {
		return nil, err
	}
	return zotauth.NewHandler(
		signer,
		jwtAuthn,
		authorizer,
		zotauth.Config{
			IdentityInternalURL: normCfg.GetIdentityInternalUrl(),
			CloudAPIAudience:    jwtAuthnCfg.GetAudience(),
		},
		logger,
	)
}
