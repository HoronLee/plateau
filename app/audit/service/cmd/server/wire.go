//go:build wireinject
// +build wireinject

package main

import (
	clickhousepb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/clickhouse/v1"
	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/audit/service/internal/biz"
	auditconf "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/audit/service/internal/data"
	"github.com/HoronLee/plateau/app/audit/service/internal/server"
	internalservice "github.com/HoronLee/plateau/app/audit/service/internal/service"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	svrwire "github.com/Servora-Kit/servora/wire"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	*bootstrap.Runtime,
	*serverv1.Server,
	*auditconf.Audit,
	*clickhousepb.ClickHouse,
	*kafkapb.Kafka,
	*jwtconfpb.JwtAuthnConfig,
	*openfgapb.OpenFGA,
) (*kratos.App, func(), error) {
	panic(wire.Build(
		svrwire.ProviderSet,
		data.ProviderSet,
		biz.ProviderSet,
		internalservice.ProviderSet,
		server.ProviderSet,
		newApp,
	))
}
