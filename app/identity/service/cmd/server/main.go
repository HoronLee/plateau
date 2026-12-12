package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	capv1 "github.com/HoronLee/plateau/api/gen/go/plateau/security/cap/v1"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/identity/service/internal/data"
	"github.com/HoronLee/plateau/app/identity/service/internal/startup"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	kafkapb "github.com/Servora-Kit/servora/api/go/servora/infra/kafka/v1"
	mailpb "github.com/Servora-Kit/servora/api/go/servora/infra/mail/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	redispb "github.com/Servora-Kit/servora/api/go/servora/infra/redis/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
	k8sreg "github.com/Servora-Kit/servora/registry/k8s"

	"github.com/go-kratos/kratos/v3"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/go-kratos/kratos/v3/transport/http"

	_ "go.uber.org/automaxprocs"
)

var (
	Name     = "identity.service"
	Version  = "dev"
	flagconf string
)

func init() {
	flag.StringVar(&flagconf, "conf", "./configs", "config path, eg: -conf ./configs")
}

func newApp(rt *bootstrap.Runtime, gs *grpc.Server, hs *http.Server, initializer *startup.Initializer, _ *data.Data) *kratos.App {
	return rt.NewApp(
		kratos.Server(gs, hs),
		kratos.BeforeStart(initializer.Initialize),
	)
}

func main() {
	flag.Parse()
	if err := run(); err != nil {
		panic(err)
	}
}

func run() (err error) {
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
	identityCfg := &identityconf.Identity{}
	sessionCfg := &sessionpb.Session{}
	oidcCfg := &identityconf.OIDC{}
	capCfg := &capv1.CAP{}
	redisCfg := &redispb.Redis{}
	mailCfg := &mailpb.Mail{}
	openFGACfg := &openfgapb.OpenFGA{}
	kafkaCfg := &kafkapb.Kafka{}
	auditCfg := &auditpb.AuditEmitter{}
	if err := bootstrap.Scan(rt, serverCfg, dbCfg, identityCfg, oidcCfg, capCfg, redisCfg, mailCfg, openFGACfg, sessionCfg, kafkaCfg, auditCfg); err != nil {
		return errors.Join(fmt.Errorf("scan identity configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, dbCfg, identityCfg, oidcCfg, capCfg, redisCfg, mailCfg, openFGACfg, sessionCfg, kafkaCfg, auditCfg)
	})
}
