//go:build wireinject
// +build wireinject

package main

import (
	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/server"
	internalservice "github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/service"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	*bootstrap.Runtime,
	*jwtconfpb.JwtAuthnConfig,
	*oidcpb.OIDCClient,
	*openfgapb.OpenFGA,
	*kafkapb.Kafka,
	*auditpb.AuditEmitter,
) (*kratos.App, func(), error) {
	panic(wire.Build(
		bootstrap.ProviderSet,
		data.ProviderSet,
		biz.ProviderSet,
		internalservice.ProviderSet,
		server.ProviderSet,
		newApp,
	))
}
