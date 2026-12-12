package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	auditconf "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/audit/service/internal/data"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	kafkapb "github.com/Servora-Kit/servora/api/go/servora/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	k8sreg "github.com/Servora-Kit/servora/registry/k8s"
	svrkafka "github.com/Servora-Kit/servora/transport/server/kafka"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "audit.service"
	Version  = "dev"
	flagconf string
)

func init() {
	flag.StringVar(&flagconf, "conf", "./configs", "config path, eg: -conf ./configs")
}

func newApp(
	rt *bootstrap.Runtime,
	gs *grpc.Server,
	hs *http.Server,
	ks *svrkafka.Server,
	_ *data.Data,
) *kratos.App {
	return rt.NewApp(
		kratos.Server(gs, hs, ks),
	)
}

func main() {
	flag.Parse()
	if err := run(); err != nil {
		panic(err)
	}
}

func run() error {
	rt, err := bootstrap.NewRuntime(
		flagconf,
		bootstrap.Name(Name),
		bootstrap.Version(Version),
		bootstrap.WithRegistry(k8sreg.Driver()),
	)
	if err != nil {
		return err
	}

	serverCfg := &serverv1.Server{}
	auditCfg := &auditconf.Audit{}
	clickHouseCfg := &clickhousepb.ClickHouse{}
	kafkaCfg := &kafkapb.Kafka{}
	jwtAuthnCfg := &jwtconfpb.JwtAuthnConfig{}
	openFGACfg := &openfgapb.OpenFGA{}
	if err := bootstrap.Scan(rt, serverCfg, auditCfg, clickHouseCfg, kafkaCfg, jwtAuthnCfg, openFGACfg); err != nil {
		return errors.Join(fmt.Errorf("scan Audit configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, auditCfg, clickHouseCfg, kafkaCfg, jwtAuthnCfg, openFGACfg)
	})
}
