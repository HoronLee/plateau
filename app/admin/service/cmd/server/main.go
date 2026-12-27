package main

import (
	"context"
	"errors"
	"flag"
	"fmt"

	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/admin/service/internal/data"
	"github.com/HoronLee/plateau/app/admin/service/internal/startup"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	sessionpb "github.com/Servora-Kit/servora/api/go/servora/security/session/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/Servora-Kit/servora/bootstrap"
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
	)
	if err != nil {
		return err
	}
	serverCfg := &serverv1.Server{}
	dbCfg := &dbv1.Database{}
	sessionCfg := &sessionpb.Session{}
	clientCfg := &clientv1.Client{}
	adminCfg := &adminconf.Admin{}
	oidcClientCfg := &oidcpb.OIDCClient{}
	openFGACfg := &openfgapb.OpenFGA{}
	natsCfg := &natspb.NATS{}
	auditCfg := &auditpb.AuditEmitter{}
	jwtAuthnCfg := &jwtconfpb.JwtAuthnConfig{}
	if err := bootstrap.Scan(rt, serverCfg, dbCfg, sessionCfg, clientCfg, adminCfg, oidcClientCfg, openFGACfg, natsCfg, auditCfg, jwtAuthnCfg); err != nil {
		return errors.Join(fmt.Errorf("scan Admin configs: %w", err), rt.Close(context.Background()))
	}

	return rt.Run(func() (*kratos.App, func(), error) {
		return wireApp(rt, serverCfg, dbCfg, sessionCfg, clientCfg, adminCfg, oidcClientCfg, openFGACfg, natsCfg, auditCfg, jwtAuthnCfg)
	})
}
