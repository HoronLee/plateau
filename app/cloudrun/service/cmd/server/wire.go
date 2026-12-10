//go:build wireinject
// +build wireinject

package main

import (
	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/biz"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/server"
	internalservice "github.com/HoronLee/plateau/app/cloudrun/service/internal/service"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	*bootstrap.Runtime,
	*conf.Cloudrun,
	*k8spb.Cluster,
	*jwtconfpb.JwtAuthnConfig,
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
