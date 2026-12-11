//go:build wireinject
// +build wireinject

package main

import (
	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	meilisearchpb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/meilisearch/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	redispb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/redis/v1"
	s3pb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/s3/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	sessionpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/session/v1"
	"github.com/HoronLee/plateau/app/blog/service/internal/biz"
	blogconf "github.com/HoronLee/plateau/app/blog/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/blog/service/internal/data"
	"github.com/HoronLee/plateau/app/blog/service/internal/server"
	"github.com/HoronLee/plateau/app/blog/service/internal/service"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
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
	*blogconf.Blog,
	*oidcpb.OIDCClient,
	*openfgapb.OpenFGA,
	*sessionpb.Session,
	*kafkapb.Kafka,
	*auditpb.AuditEmitter,
	*meilisearchpb.Meilisearch,
	*redispb.Redis,
	*s3pb.S3,
) (*kratos.App, func(), error) {
	panic(wire.Build(
		svrwire.ProviderSet,
		data.ProviderSet,
		biz.ProviderSet,
		service.ProviderSet,
		server.ProviderSet,
		newApp,
	))
}
