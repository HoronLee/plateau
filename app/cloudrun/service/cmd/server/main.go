package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	kafkapb "github.com/Servora-Kit/servora/api/go/servora/infra/kafka/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	k8sreg "github.com/Servora-Kit/servora/registry/k8s"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "cloudrun.service"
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
) *kratos.App {
	return rt.NewApp(
		kratos.Server(gs, hs),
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
	dbCfg := &dbv1.Database{}
	logCfg := &clickhousepb.ClickHouse{}
	cloudrunCfg := &conf.Cloudrun{}
	clusterCfg := &k8spb.Cluster{}
	jwtAuthnCfg := &jwtconfpb.JwtAuthnConfig{}
	openFGACfg := &openfgapb.OpenFGA{}
	kafkaCfg := &kafkapb.Kafka{}
	auditCfg := &auditpb.AuditEmitter{}
	if err := bootstrap.Scan(rt, serverCfg, dbCfg, logCfg, cloudrunCfg, clusterCfg, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg); err != nil {
		return errors.Join(fmt.Errorf("scan CloudRun configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, dbCfg, logCfg, cloudrunCfg, clusterCfg, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg)
	})
}
