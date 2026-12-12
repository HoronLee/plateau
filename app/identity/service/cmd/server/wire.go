//go:build wireinject
// +build wireinject

package main

import (
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	capv1 "github.com/HoronLee/plateau/api/gen/go/plateau/security/cap/v1"
	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/identity/service/internal/data"
	internalidp "github.com/HoronLee/plateau/app/identity/service/internal/idp"
	mailservice "github.com/HoronLee/plateau/app/identity/service/internal/mail"
	internaloidc "github.com/HoronLee/plateau/app/identity/service/internal/oidc"
	"github.com/HoronLee/plateau/app/identity/service/internal/server"
	internalservice "github.com/HoronLee/plateau/app/identity/service/internal/service"
	"github.com/HoronLee/plateau/app/identity/service/internal/startup"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	kafkapb "github.com/Servora-Kit/servora/api/go/servora/infra/kafka/v1"
	mailpb "github.com/Servora-Kit/servora/api/go/servora/infra/mail/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	redispb "github.com/Servora-Kit/servora/api/go/servora/infra/redis/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	svrwire "github.com/Servora-Kit/servora/wire"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	*bootstrap.Runtime,
	*serverv1.Server,
	*dbv1.Database,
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
		svrwire.ProviderSet,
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
