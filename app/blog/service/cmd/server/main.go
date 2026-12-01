package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	blogconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/blog/conf/v1"
	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	meilisearchpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/meilisearch/v1"
	openfgapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/openfga/v1"
	redispb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/redis/v1"
	s3pb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/s3/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	sessionpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/session/v1"
	"github.com/Servora-Kit/plateau/app/blog/service/internal/data"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "blog.service"
	Version  = "dev"
	flagconf string
)

func init() {
	flag.StringVar(&flagconf, "conf", "./configs", "config path, eg: -conf ./configs/local")
}

func newApp(rt *bootstrap.Runtime, reg registry.Registrar, hs *http.Server, gs *grpc.Server, _ *data.Data) *kratos.App {
	return rt.NewApp(
		kratos.Server(hs, gs),
		kratos.Registrar(reg),
	)
}

func main() {
	flag.Parse()
	if err := run(); err != nil {
		panic(err)
	}
}

func run() error {
	rt, err := bootstrap.NewRuntime(flagconf, bootstrap.Name(Name), bootstrap.Version(Version))
	if err != nil {
		return err
	}
	blogCfg := &blogconfpb.Blog{}
	oidcClientCfg := &oidcpb.OIDCClient{}
	openFGACfg := &openfgapb.OpenFGA{}
	sessionCfg := &sessionpb.Session{}
	kafkaCfg := &kafkapb.Kafka{}
	auditCfg := &auditpb.AuditEmitter{}
	meiliCfg := &meilisearchpb.Meilisearch{}
	redisCfg := &redispb.Redis{}
	s3Cfg := &s3pb.S3{}
	if err := bootstrap.Scan(rt, blogCfg, oidcClientCfg, openFGACfg, sessionCfg, kafkaCfg, auditCfg, meiliCfg, redisCfg, s3Cfg); err != nil {
		return errors.Join(fmt.Errorf("scan Blog configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, blogCfg, oidcClientCfg, openFGACfg, sessionCfg, kafkaCfg, auditCfg, meiliCfg, redisCfg, s3Cfg)
	})
}
