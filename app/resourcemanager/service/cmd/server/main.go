package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	k8sreg "github.com/Servora-Kit/servora/registry/k8s"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "resourcemanager.service"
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
	_ *data.Data,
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
	clientCfg := &clientv1.Client{}
	jwtAuthnCfg := &jwtconfpb.JwtAuthnConfig{}
	oidcClientCfg := &oidcpb.OIDCClient{}
	openFGACfg := &openfgapb.OpenFGA{}
	kafkaCfg := &kafkapb.Kafka{}
	auditCfg := &auditpb.AuditEmitter{}
	if err := bootstrap.Scan(rt, serverCfg, dbCfg, clientCfg, jwtAuthnCfg, oidcClientCfg, openFGACfg, kafkaCfg, auditCfg); err != nil {
		return errors.Join(fmt.Errorf("scan ResourceManager configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, dbCfg, clientCfg, jwtAuthnCfg, oidcClientCfg, openFGACfg, kafkaCfg, auditCfg)
	})
}
