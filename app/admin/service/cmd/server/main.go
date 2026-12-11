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
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/admin/service/internal/data"
	"github.com/HoronLee/plateau/app/admin/service/internal/startup"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	k8sreg "github.com/Servora-Kit/servora/registry/k8s"
	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "admin.service"
	Version  = "dev"
	flagconf string
)

func init() {
	flag.StringVar(&flagconf, "conf", "./configs", "config path, eg: -conf ./configs")
}

func newApp(rt *bootstrap.Runtime, hs *http.Server, initializer *startup.Initializer, _ *data.Data) *kratos.App {
	return rt.NewApp(
		kratos.Server(hs),
		kratos.BeforeStart(initializer.Initialize),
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
	clientCfg := &clientv1.Client{}
	adminCfg := &adminconf.Admin{}
	oidcClientCfg := &oidcpb.OIDCClient{}
	openFGACfg := &openfgapb.OpenFGA{}
	kafkaCfg := &kafkapb.Kafka{}
	auditCfg := &auditpb.AuditEmitter{}
	jwtAuthnCfg := &jwtconfpb.JwtAuthnConfig{}
	if err := bootstrap.Scan(rt, serverCfg, clientCfg, adminCfg, oidcClientCfg, openFGACfg, kafkaCfg, auditCfg, jwtAuthnCfg); err != nil {
		return errors.Join(fmt.Errorf("scan Admin configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, clientCfg, adminCfg, oidcClientCfg, openFGACfg, kafkaCfg, auditCfg, jwtAuthnCfg)
	})
}
