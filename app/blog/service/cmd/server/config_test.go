package main

import (
	"os"
	"slices"
	"testing"
	"time"

	kafkapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/kafka/v1"
	meilisearchpb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/meilisearch/v1"
	openfgapb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/openfga/v1"
	redispb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/redis/v1"
	s3pb "github.com/HoronLee/plateau/api/gen/go/plateau/infra/s3/v1"
	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	sessionpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/session/v1"
	blogconf "github.com/HoronLee/plateau/app/blog/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security/session"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	k8sregv1 "github.com/Servora-Kit/servora/api/go/servora/registry/k8s/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrconfig "github.com/Servora-Kit/servora/config"
	"github.com/alexedwards/scs/v2/memstore"
)

func TestConfigScan(t *testing.T) {
	for _, key := range []string{
		"API_DOCS_ENABLE",
		"BLOG_DATABASE_SOURCE",
		"APP_VERSION",
		"APP_ENV",
		"BLOG_PUBLIC_ORIGIN",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"LOG_LEVEL",
		"AUDIT_KAFKA_TOPIC",
		"KAFKA_BROKER_ADDR",
		"MEILI_HOST",
		"MEILI_MASTER_KEY",
		"BLOG_MEILI_INDEX_PREFIX",
		"IDENTITY_PUBLIC_ORIGIN",
		"IDENTITY_INTERNAL_ORIGIN",
		"IDENTITY_BLOG_CLIENT_SECRET",
		"BLOG_OIDC_REDIRECT_URI",
		"BLOG_OIDC_COOKIE_SECRET",
		"FGA_API_URL",
		"FGA_STORE_ID",
		"FGA_STORE_NAME",
		"FGA_MODEL_ID",
		"FGA_API_TOKEN",
		"BLOG_REDIS_ADDR",
		"BLOG_REDIS_PASSWORD",
		"BLOG_S3_ENDPOINT",
		"BLOG_S3_PUBLIC_ENDPOINT",
		"BLOG_S3_REGION",
		"RUSTFS_ACCESS_KEY",
		"RUSTFS_SECRET_KEY",
		"BLOG_S3_BUCKET",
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

	appCfg := new(bootstrapv1.App)
	obsCfg := new(obsv1.Observability)
	serverCfg := new(serverv1.Server)
	dbCfg := new(dbv1.Database)
	k8sRegCfg := new(k8sregv1.Registry)
	blogCfg := new(blogconf.Blog)
	oidcClientCfg := new(oidcpb.OIDCClient)
	openFGACfg := new(openfgapb.OpenFGA)
	sessionCfg := new(sessionpb.Session)
	kafkaCfg := new(kafkapb.Kafka)
	auditCfg := new(auditpb.AuditEmitter)
	meiliCfg := new(meilisearchpb.Meilisearch)
	redisCfg := new(redispb.Redis)
	s3Cfg := new(s3pb.S3)
	if err := svrconfig.Scan(loaded, appCfg, obsCfg, serverCfg, dbCfg, blogCfg, oidcClientCfg, openFGACfg, sessionCfg, kafkaCfg, auditCfg, meiliCfg, redisCfg, s3Cfg); err != nil {
		t.Fatalf("config.Scan error = %v", err)
	}
	if err := loaded.Value("registry.k8s").Scan(k8sRegCfg); err != nil {
		t.Fatalf("scan registry.k8s error = %v", err)
	}

	if got := serverCfg.GetHttp().GetListen().GetAddr(); got != "0.0.0.0:20990" {
		t.Fatalf("http listen addr = %q, want 0.0.0.0:20990", got)
	}
	if got := serverCfg.GetGrpc().GetListen().GetAddr(); got != "0.0.0.0:20991" {
		t.Fatalf("grpc listen addr = %q, want 0.0.0.0:20991", got)
	}
	if !k8sRegCfg.GetEnable() {
		t.Fatalf("unexpected registry.k8s config: %+v", k8sRegCfg)
	}
	if got := dbCfg.GetSource(); got != "postgres://postgres:postgres@postgres:5432/blog?sslmode=disable" {
		t.Fatalf("database.source = %q", got)
	}
	if got := appCfg.GetExternalUrl(); got != "https://blog.plateau.localhost" {
		t.Fatalf("app.external_url = %q, want https://blog.plateau.localhost", got)
	}
	if got := obsCfg.GetOtlp().GetEndpoint(); got != "otel-collector:4317" {
		t.Fatalf("obs.otlp.endpoint = %q, want otel-collector:4317", got)
	}

	if blogCfg.GetMaxUploadBytes() != 209715200 {
		t.Fatalf("unexpected blog config: %+v", blogCfg)
	}
	if oidcClientCfg.GetIssuer() != "https://id.plateau.localhost" ||
		oidcClientCfg.GetInternalUrl() != "http://identity-service:20000" ||
		oidcClientCfg.GetRedirectUri() != "https://blog.plateau.localhost/v1/blog/auth/callback" {
		t.Fatalf("unexpected oidc_client config: %+v", oidcClientCfg)
	}
	if s3Cfg.GetEndpoint() != "http://rustfs:9000" || s3Cfg.GetPublicEndpoint() != "https://s3.plateau.localhost" {
		t.Fatalf("unexpected s3 config: %+v", s3Cfg)
	}
	if meiliCfg.GetHost() != "http://meilisearch:7700" {
		t.Fatalf("unexpected meilisearch config: %+v", meiliCfg)
	}
	if redisCfg.GetAddr() != "redis:6379" || redisCfg.GetDb() != 1 {
		t.Fatalf("unexpected redis config: %+v", redisCfg)
	}
	if openFGACfg.GetApiUrl() != "http://openfga:8080" || openFGACfg.GetStoreName() != "plateau" {
		t.Fatalf("unexpected open_fga config: %+v", openFGACfg)
	}
	if !slices.Equal(kafkaCfg.GetBrokers(), []string{"kafka:9092"}) || kafkaCfg.GetClientId() != "blog.service" {
		t.Fatalf("unexpected kafka config: %+v", kafkaCfg)
	}
	if !auditCfg.GetEnabled() || auditCfg.GetBackend() != "kafka" || auditCfg.GetTopic() != "plateau.audit.events" {
		t.Fatalf("unexpected audit_emitter config: %+v", auditCfg)
	}
	manager, err := session.New(sessionCfg, memstore.NewWithCleanupInterval(0))
	if err != nil || manager.Lifetime != 24*time.Hour || manager.IdleTimeout != 8*time.Hour {
		t.Fatalf("unexpected session config: err=%v manager=%+v", err, manager)
	}
}
