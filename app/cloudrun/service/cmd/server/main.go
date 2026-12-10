package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	k8spb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1"
	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	conf "github.com/HoronLee/plateau/app/cloudrun/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/cloudrun/service/internal/data"
	"github.com/Servora-Kit/servora/core/bootstrap"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/registry"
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
	reg registry.Registrar,
	gs *grpc.Server,
	hs *http.Server,
	_ *data.Data,
) *kratos.App {
	return rt.NewApp(
		kratos.Server(gs, hs),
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

	cloudrunCfg := &conf.Cloudrun{}
	clusterCfg := &k8spb.Cluster{}
	jwtAuthnCfg := &jwtconfpb.JwtAuthnConfig{}
	openFGACfg := &openfgapb.OpenFGA{}
	kafkaCfg := &kafkapb.Kafka{}
	auditCfg := &auditpb.AuditEmitter{}
	if err := bootstrap.Scan(rt, cloudrunCfg, clusterCfg, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg); err != nil {
		return errors.Join(fmt.Errorf("scan CloudRun configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, cloudrunCfg, clusterCfg, jwtAuthnCfg, openFGACfg, kafkaCfg, auditCfg)
	})
}
