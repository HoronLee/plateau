package main

import (
	"os"
	"slices"
	"testing"
	"time"

	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	auditconf "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen"
	clickhousepb "github.com/Servora-Kit/servora/api/go/servora/infra/clickhouse/v1"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	openfgapb "github.com/Servora-Kit/servora/api/go/servora/infra/openfga/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	k8sregv1 "github.com/Servora-Kit/servora/api/go/servora/registry/k8s/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"APP_VERSION",
		"APP_ENV",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"AUDIT_NATS_STREAM",
		"AUDIT_NATS_SUBJECT",
		"AUDIT_NATS_CONSUMER",
		"AUDIT_NATS_AUTO_CREATE_STREAM",
		"CLICKHOUSE_ADDR",
		"CLICKHOUSE_DB",
		"CLICKHOUSE_USER",
		"CLICKHOUSE_PASSWORD",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_JWKS_URI",
		"NATS_URL",
		"NATS_TOKEN",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}

	t.Setenv("FGA_STORE_ID", "01M2AY5F5K50N3M0Z9B911E84B")
	t.Setenv("FGA_MODEL_ID", "01M2AZ23CANE94JEQ5K56CS0P3")

	loaded, err := svrconfig.Load("../../configs")
	if err != nil {
		t.Fatalf("config.Load error = %v", err)
	}
	t.Cleanup(func() { _ = loaded.Close() })

	serverCfg := new(serverv1.Server)
	obsCfg := new(obsv1.Observability)
	k8sRegCfg := new(k8sregv1.Registry)
	auditCfg := new(auditconf.Audit)
	clickHouseCfg := new(clickhousepb.ClickHouse)
	natsCfg := new(natspb.NATS)
	jwtAuthnCfg := new(jwtconfpb.JwtAuthnConfig)
	openFGACfg := new(openfgapb.OpenFGA)
	if err := svrconfig.Scan(
		loaded,
		serverCfg,
		obsCfg,
		auditCfg,
		clickHouseCfg,
		natsCfg,
		jwtAuthnCfg,
		openFGACfg,
	); err != nil {
		t.Fatalf("config.Scan error = %v", err)
	}
	if err := loaded.Value("registry.k8s").Scan(k8sRegCfg); err != nil {
		t.Fatalf("scan registry.k8s error = %v", err)
	}

	if got := serverCfg.GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20010" {
		t.Fatalf("http listen addr = %q, want 0.0.0.0:20010", got)
	}
	if got := serverCfg.GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20011" {
		t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20011", got)
	}
	if !k8sRegCfg.GetEnable() {
		t.Fatalf("unexpected registry.k8s config: %+v", k8sRegCfg)
	}
	if got := obsCfg.GetOtlp().GetEndpoint(); got != "otel-collector:4317" {
		t.Fatalf("obs.otlp.endpoint = %q, want otel-collector:4317", got)
	}

	if auditCfg.GetStream() != "PLATEAU_AUDIT" ||
		auditCfg.GetSubject() != "plateau.audit.events" ||
		auditCfg.GetConsumer() != "audit-consumer" ||
		!auditCfg.GetAutoCreateStream() ||
		auditCfg.GetBatchSize() != 200 ||
		auditCfg.GetFlushInterval().AsDuration() != time.Second ||
		auditCfg.GetRetentionDays() != 180 {
		t.Fatalf("unexpected audit config: %+v", auditCfg)
	}
	if clickHouseCfg.GetDatabase() != "audit" || !slices.Equal(clickHouseCfg.GetAddrs(), []string{"clickhouse:9000"}) {
		t.Fatalf("unexpected clickhouse config: %+v", clickHouseCfg)
	}
	if natsCfg.GetName() != "audit.service" || !slices.Equal(natsCfg.GetUrls(), []string{"nats://nats:4222"}) {
		t.Fatalf("unexpected nats config: %+v", natsCfg)
	}
	if jwtAuthnCfg.GetAudience() != "audit" ||
		jwtAuthnCfg.GetIssuer() != "https://id.plateau.localhost" ||
		jwtAuthnCfg.GetJwks().GetUri() != "http://identity-service:20000/keys" {
		t.Fatalf("unexpected jwt_authn_config: %+v", jwtAuthnCfg)
	}
	if openFGACfg.GetApiUrl() != "http://openfga:8080" ||
		openFGACfg.GetStoreName() != "plateau" ||
		openFGACfg.GetStoreId() != "01M2AY5F5K50N3M0Z9B911E84B" {
		t.Fatalf("unexpected openfga config: %+v", openFGACfg)
	}
}
