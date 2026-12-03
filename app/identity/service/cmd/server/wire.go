//go:build wireinject
// +build wireinject

package main

import (
	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	mailpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/mail/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	redispb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/redis/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	capv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/cap/v1"
	sessionpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/session/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/biz"
	identityconf "github.com/Servora-Kit/plateau/app/identity/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/data"
	internalidp "github.com/Servora-Kit/plateau/app/identity/service/internal/idp"
	mailservice "github.com/Servora-Kit/plateau/app/identity/service/internal/mail"
	internaloidc "github.com/Servora-Kit/plateau/app/identity/service/internal/oidc"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/server"
	internalservice "github.com/Servora-Kit/plateau/app/identity/service/internal/service"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/startup"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	*bootstrap.Runtime,
	*identityconf.Identity,
	*identityconf.OIDC,
	*capv1.CAP,
	*redispb.Redis,
	*mailpb.Mail,
	*openfgapb.OpenFGA,
	*sessionpb.Session,
	*kafkapb.Kafka,
	*auditpb.AuditEmitter,
) (*kratos.App, func(), error) {
	panic(wire.Build(
		bootstrap.ProviderSet,
		data.ProviderSet,
		biz.ProviderSet,
		internaloidc.ProviderSet,
		internalidp.ProviderSet,
		startup.ProviderSet,
		mailservice.ProviderSet,
		internalservice.ProviderSet,
		server.ProviderSet,
		newApp,
	))
}
