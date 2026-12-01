//go:build wireinject
// +build wireinject

package main

import (
	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	meilisearchpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/meilisearch/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	redispb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/redis/v1"
	s3pb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/s3/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	sessionpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/session/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/server"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/service"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

func wireApp(
	*bootstrap.Runtime,
	*blogconfpb.Blog,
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
		bootstrap.ProviderSet,
		data.ProviderSet,
		biz.ProviderSet,
		service.ProviderSet,
		server.ProviderSet,
		newApp,
	))
}
