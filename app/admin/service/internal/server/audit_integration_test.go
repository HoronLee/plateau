package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	auditv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/audit/v1"
	clickhousepb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/clickhouse/v1"
	kafkapb "github.com/Servora-Kit/plateau/api/gen/go/plateau/infra/kafka/v1"
	auditpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/audit/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/data"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/service"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/startup"
	pkgch "github.com/Servora-Kit/plateau/infra/clickhouse"
	infrakafka "github.com/Servora-Kit/plateau/infra/kafka"
	"github.com/Servora-Kit/plateau/security"
	auditkafka "github.com/Servora-Kit/plateau/security/audit/kafka"
	authnjwt "github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/go-kratos/kratos/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	fgaclient "github.com/openfga/go-sdk/client"
	"github.com/twmb/franz-go/pkg/kmsg"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	defaultKafkaBroker    = "127.0.0.1:29092"
	defaultClickHouseAddr = "127.0.0.1:19000"
)

func buildAuditBinary(t *testing.T) string {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "audit-server")
	repoRoot, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", binPath, "./app/audit/service/cmd/server")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CC=/usr/bin/clang")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build audit server binary: %v\n%s", err, string(out))
	}
	return binPath
}

func envOrFallback(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func prepareAuditInfra(t *testing.T) (kafkaBroker, topic, chAddr, chUser, chPass, chDB string) {
	t.Helper()
	kafkaBroker = envOrFallback("KAFKA_BROKER_ADDR", defaultKafkaBroker)
	if conn, err := net.DialTimeout("tcp", kafkaBroker, 500*time.Millisecond); err != nil {
		t.Skipf("skipping cross-service audit integration test (Kafka %s unreachable: %v)", kafkaBroker, err)
	} else {
		_ = conn.Close()
	}

	chAddr = envOrFallback("CLICKHOUSE_ADDR", defaultClickHouseAddr)
	if conn, err := net.DialTimeout("tcp", chAddr, 500*time.Millisecond); err != nil {
		t.Skipf("skipping cross-service audit integration test (ClickHouse %s unreachable: %v)", chAddr, err)
	} else {
		_ = conn.Close()
	}

	chUser = envOrFallback("CLICKHOUSE_USER", "clickhouse")
	chPass = envOrFallback("CLICKHOUSE_PASSWORD", "clickhouse")
	chDB = "audit_e2e_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]

	adminConn, err := pkgch.NewConnOptional(t.Context(), &clickhousepb.ClickHouse{
		Addrs:       []string{chAddr},
		Database:    "default",
		Username:    chUser,
		Password:    chPass,
		DialTimeout: durationpb.New(5 * time.Second),
	})
	if err != nil || adminConn == nil {
		t.Skipf("skipping cross-service audit integration test (ClickHouse auth failed: %v)", err)
	}
	if err := adminConn.Exec(t.Context(), "CREATE DATABASE "+chDB); err != nil {
		_ = adminConn.Close()
		t.Fatalf("CREATE DATABASE %s: %v", chDB, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = adminConn.Exec(ctx, "DROP DATABASE IF EXISTS "+chDB)
		_ = adminConn.Close()
	})

	topic = "plateau.audit.events.e2e." + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	kClient, closeK, err := infrakafka.New(&kafkapb.Kafka{
		Brokers:  []string{kafkaBroker},
		ClientId: "audit-e2e-admin",
	}, slog.Default())
	if err != nil {
		t.Fatalf("connect Kafka for topic setup: %v", err)
	}
	createReq := kmsg.NewPtrCreateTopicsRequest()
	tp := kmsg.NewCreateTopicsRequestTopic()
	tp.Topic = topic
	tp.NumPartitions = 1
	tp.ReplicationFactor = 1
	createReq.Topics = []kmsg.CreateTopicsRequestTopic{tp}
	if _, err := createReq.RequestWith(t.Context(), kClient); err != nil {
		closeK()
		t.Fatalf("create Kafka topic %s: %v", topic, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		delReq := kmsg.NewPtrDeleteTopicsRequest()
		delTopic := kmsg.NewDeleteTopicsRequestTopic()
		delTopic.Topic = &topic
		delReq.TopicNames = []string{topic}
		delReq.Topics = []kmsg.DeleteTopicsRequestTopic{delTopic}
		_, _ = delReq.RequestWith(ctx, kClient)
		closeK()
	})

	return kafkaBroker, topic, chAddr, chUser, chPass, chDB
}

func startSilentSinkListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return ln.Addr().String()
}

func startRealIdentityWithAudit(
	t *testing.T,
	iamBin, iamHTTPAddr, iamGRPCAddr, iamDSN string,
	fgaURL, storeID, modelID string,
	smtpAddr, adminCallbackURI string,
	kafkaBroker, auditTopic, traceEndpoint string,
) (string, string, *rsa.PrivateKey) {
	t.Helper()
	confDir := t.TempDir()
	secretsDir := t.TempDir()

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signingPath := filepath.Join(secretsDir, "oidc-signing.pem")
	if err := os.WriteFile(signingPath, pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(rsaKey),
	}), 0o600); err != nil {
		t.Fatal(err)
	}
	cryptoBytes := make([]byte, 32)
	if _, err := rand.Read(cryptoBytes); err != nil {
		t.Fatal(err)
	}
	cryptoPath := filepath.Join(secretsDir, "oidc-crypto.key")
	if err := os.WriteFile(cryptoPath, cryptoBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	smtpHost, smtpPort, err := net.SplitHostPort(smtpAddr)
	if err != nil {
		t.Fatal(err)
	}
	iamOrigin := "http://" + iamHTTPAddr

	files := map[string]string{
		"bootstrap.yaml": fmt.Sprintf(`server:
  http:
    listen:
      addr: %q
      timeout: 15s
  grpc:
    listen:
      addr: %q
      timeout: 15s
data:
  database:
    driver: postgresql
    source: %q
app:
  name: identity.service
  version: dev
  env: test
  external_url: %q
obs:
  otlp:
    endpoint: %q
    insecure: true
  log:
    level: LOG_LEVEL_UNSPECIFIED
    backends:
      - stdout: {}
  trace:
    enable: true
    sampling_ratio: 1.0
`, iamHTTPAddr, iamGRPCAddr, iamDSN, iamOrigin, traceEndpoint),
		"identity.yaml": fmt.Sprintf("identity:\n  bootstrap_user_email: %q\n", adminBootstrapEml),
		"oidc.yaml": fmt.Sprintf(`oidc:
  issuer: %q
  signing_key_path: %q
  crypto_key_path: %q
  clients:
    - client_id: admin
      client_secret: %q
      redirect_uris:
        - %q
      allowed_scopes: [openid, profile, email, offline_access]
      trusted: true
      allowed_grant_types: [authorization_code, refresh_token, client_credentials]
      audiences: [identity, audit]
`, iamOrigin, signingPath, cryptoPath, oidcClientSecret, adminCallbackURI),
		"openfga.yaml":       fmt.Sprintf("open_fga:\n  api_url: %q\n  store_id: %q\n  model_id: %q\n", fgaURL, storeID, modelID),
		"session.yaml":       "session:\n  lifetime: 86400s\n  idle_timeout: 3600s\n  cookie:\n    name: identity_session\n    secure: false\n",
		"redis.yaml":         fmt.Sprintf("redis:\n  network: tcp\n  addr: %q\n  password: %q\n  db: 0\n", defaultRedisAddr, defaultRedisPass),
		"cap.yaml":           fmt.Sprintf("cap:\n  signing_secret: %q\n  redis_key_prefix: %q\n", "identity-test-cap-secret-at-least-32-bytes", "it_aud_"+uuid.NewString()+":"),
		"kafka.yaml":         fmt.Sprintf("kafka:\n  brokers:\n    - %q\n  client_id: identity.service\n  required_acks: -1\n", kafkaBroker),
		"audit_emitter.yaml": fmt.Sprintf("audit_emitter:\n  enabled: true\n  backend: kafka\n  topic: %q\n", auditTopic),
		"mail.yaml": fmt.Sprintf(`mail:
  smtp:
    host: %q
    port: %s
    tls: false
    send_timeout: 5s
  from:
    address: "no-reply@plateau.local"
    name: "Plateau Account Center"
`, smtpHost, smtpPort),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(confDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var logs syncBuffer
	cmd := exec.Command(iamBin, "-conf", confDir)
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start identity-server: %v", err)
	}
	t.Cleanup(func() {
		stopSubprocess(cmd)
	})

	initPassRe := regexp.MustCompile(`initial_password[=:"\s]+([A-Za-z0-9_-]{16,})`)
	deadline := time.Now().Add(15 * time.Second)
	var initialPassword string
	for time.Now().Before(deadline) {
		if initialPassword == "" {
			if m := initPassRe.FindStringSubmatch(logs.String()); len(m) == 2 {
				initialPassword = m[1]
			}
		}
		res, err := http.Get(iamOrigin + "/.well-known/openid-configuration")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && initialPassword != "" {
				if grpcConn, dialErr := net.DialTimeout("tcp", iamGRPCAddr, 100*time.Millisecond); dialErr == nil {
					_ = grpcConn.Close()
					return iamOrigin, initialPassword, rsaKey
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("Identity server did not become ready in time; logs:\n%s", logs.String())
	return "", "", nil
}

func startRealAuditProcess(
	t *testing.T,
	auditBin, auditHTTPAddr, auditGRPCAddr string,
	iamOrigin string,
	fgaURL, storeID, modelID string,
	kafkaBroker, auditTopic string,
	chAddr, chUser, chPass, chDB string,
) func() {
	t.Helper()
	confDir := t.TempDir()
	groupID := "audit-e2e-cg-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]

	files := map[string]string{
		"bootstrap.yaml": fmt.Sprintf(`server:
  http:
    listen:
      addr: %q
      timeout: 15s
  grpc:
    listen:
      addr: %q
      timeout: 15s
app:
  name: audit.service
  version: dev
  env: test
obs:
  log:
    level: LOG_LEVEL_UNSPECIFIED
    backends:
      - stdout: {}
`, auditHTTPAddr, auditGRPCAddr),
		"audit.yaml": fmt.Sprintf(`audit:
  topic: %q
  batch_size: 20
  flush_interval: 0.2s
  retention_days: 180
`, auditTopic),
		"kafka.yaml": fmt.Sprintf(`kafka:
  brokers:
    - %q
  client_id: audit.service
  consumer_group: %q
  required_acks: -1
`, kafkaBroker, groupID),
		"clickhouse.yaml": fmt.Sprintf(`click_house:
  addrs:
    - %q
  database: %q
  username: %q
  password: %q
  dial_timeout: 5s
  read_timeout: 10s
`, chAddr, chDB, chUser, chPass),
		"jwt_authn.yaml": fmt.Sprintf(`jwt_authn_config:
  issuer: %q
  audience: audit
  jwks:
    uri: %q
`, iamOrigin, iamOrigin+"/keys"),
		"openfga.yaml": fmt.Sprintf("open_fga:\n  api_url: %q\n  store_id: %q\n  model_id: %q\n", fgaURL, storeID, modelID),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(confDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var logs syncBuffer
	cmd := exec.Command(auditBin, "-conf", confDir)
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start audit-server: %v", err)
	}
	stop := func() {
		stopSubprocess(cmd)
	}
	t.Cleanup(stop)

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if conn, err := net.DialTimeout("tcp", auditGRPCAddr, 100*time.Millisecond); err == nil {
			_ = conn.Close()
			return stop
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("Audit server did not become ready in time; logs:\n%s", logs.String())
	return stop
}

func stopSubprocess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
		return
	}
	_ = cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

func buildAuditEnabledAdminInstance(
	t *testing.T,
	iamOrigin, iamGRPCAddr, auditGRPCAddr string,
	fgaURL, storeID, modelID string,
	kafkaBroker, auditTopic, traceEndpoint string,
	listener *httptest.Server,
) *adminInstance {
	t.Helper()
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	adminOrigin := "http://" + listener.Listener.Addr().String()
	obsCfg := &corepb.Observability{
		Otlp: &corepb.Otlp{
			Endpoint: traceEndpoint,
			Insecure: true,
		},
		Trace: &corepb.Trace{
			Enable:        true,
			SamplingRatio: proto.Float64(1.0),
		},
	}

	dialCfg := &corepb.Data{
		Client: &corepb.Data_Client{
			Services: []*corepb.Data_Client_Service{
				{
					Name: "identity.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{Protocol: "grpc", Endpoint: iamGRPCAddr, Timeout: durationpb.New(5 * time.Second)},
					},
				},
				{
					Name: "audit.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{Protocol: "grpc", Endpoint: auditGRPCAddr, Timeout: durationpb.New(5 * time.Second)},
					},
				},
				{
					Name: "resourcemanager.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{Protocol: "grpc", Endpoint: "127.0.0.1:1", Timeout: durationpb.New(5 * time.Second)},
					},
				},
			},
		},
	}

	oidcCfg := &oidcpb.OIDCClient{
		Issuer:       proto.String(iamOrigin),
		ClientId:     proto.String("admin"),
		ClientSecret: proto.String(oidcClientSecret),
		HttpTimeout:  durationpb.New(5 * time.Second),
	}

	dialer, closeDialer, err := data.NewDialer(dialCfg, obsCfg, nil, oidcCfg, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDialer)

	fgaClient, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               fgaURL,
		StoreId:              storeID,
		AuthorizationModelId: modelID,
	})
	if err != nil {
		t.Fatal(err)
	}

	d, err := data.NewData(dialer, fgaClient)
	if err != nil {
		t.Fatal(err)
	}
	identityRepo, err := data.NewIdentityUserRepo(d)
	if err != nil {
		t.Fatal(err)
	}
	identityClientRepo, err := data.NewIdentityOAuthClientRepo(d)
	if err != nil {
		t.Fatal(err)
	}
	identityIdpRepo, err := data.NewIdentityProviderRepo(d)
	if err != nil {
		t.Fatal(err)
	}
	auditRepo, err := data.NewAuditEventRepo(d)
	if err != nil {
		t.Fatal(err)
	}
	tenantRepo, err := data.NewTenantRepo(d)
	if err != nil {
		t.Fatal(err)
	}
	seedRepo, err := data.NewAdminSeedRepo(d)
	if err != nil {
		t.Fatal(err)
	}

	kafkaClient, closeKafka, err := infrakafka.New(&kafkapb.Kafka{
		Brokers:      []string{kafkaBroker},
		ClientId:     "admin.service",
		RequiredAcks: -1,
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeKafka)

	realAuditor, err := auditkafka.NewDefault(&auditpb.AuditEmitter{
		Enabled: true,
		Backend: proto.String("kafka"),
		Topic:   proto.String(auditTopic),
	}, kafkaClient, logger)
	if err != nil {
		t.Fatal(err)
	}

	authorizer, err := openfga.NewDefault(fgaClient)
	if err != nil {
		t.Fatal(err)
	}
	seedInit, err := biz.NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String(adminBootstrapEml),
	}, identityRepo, seedRepo, logger)
	if err != nil {
		t.Fatal(err)
	}
	startupInit, err := startup.NewInitializer(seedInit)
	if err != nil {
		t.Fatal(err)
	}
	accessUC, err := biz.NewAccessUsecase(authorizer, identityRepo, seedInit, logger)
	if err != nil {
		t.Fatal(err)
	}
	userUC, err := biz.NewUserUsecase(identityRepo, authorizer, logger)
	if err != nil {
		t.Fatal(err)
	}
	oauthClientUC, err := biz.NewOAuthClientUsecase(identityClientRepo)
	if err != nil {
		t.Fatal(err)
	}
	idpUC, err := biz.NewIdentityProviderUsecase(identityIdpRepo)
	if err != nil {
		t.Fatal(err)
	}
	auditUC, err := biz.NewAuditUsecase(auditRepo)
	if err != nil {
		t.Fatal(err)
	}
	tenantUC, err := biz.NewTenantUsecase(tenantRepo)
	if err != nil {
		t.Fatal(err)
	}
	httpJWTAuthn := mustNewTestHTTPJWTAuthn(t, iamOrigin, oidcCfg)
	accessSvc, err := service.NewAccessService(accessUC)
	if err != nil {
		t.Fatal(err)
	}
	userSvc, err := service.NewUserService(userUC)
	if err != nil {
		t.Fatal(err)
	}
	oauthClientSvc, err := service.NewOAuthClientService(oauthClientUC)
	if err != nil {
		t.Fatal(err)
	}
	idpSvc, err := service.NewIdentityProviderService(idpUC)
	if err != nil {
		t.Fatal(err)
	}
	auditSvc, err := service.NewAuditService(auditUC)
	if err != nil {
		t.Fatal(err)
	}
	tenantSvc, err := service.NewTenantService(tenantUC)
	if err != nil {
		t.Fatal(err)
	}
	mcpSrv := mustNewTestMCPServer(t, iamOrigin, adminOrigin, obsCfg, realAuditor, authorizer, userSvc, oauthClientSvc, idpSvc, auditSvc, tenantSvc, logger)

	httpServer, err := NewHTTPServer(
		&corepb.Server{Http: &corepb.Server_HTTP{Listen: &corepb.Server_Listen{Timeout: durationpb.New(15 * time.Second)}}},
		obsCfg,
		nil,
		httpJWTAuthn,
		realAuditor,
		authorizer,
		accessSvc,
		userSvc,
		oauthClientSvc,
		idpSvc,
		auditSvc,
		tenantSvc,
		mcpSrv,
		logger,
	)
	if err != nil {
		t.Fatal(err)
	}
	appInfo := kratos.New(kratos.Name("admin.service"), kratos.Version("dev"))
	listener.Config.BaseContext = func(net.Listener) context.Context {
		return kratos.NewContext(context.Background(), appInfo)
	}
	listener.Config.Handler = httpServer
	listener.Start()

	return &adminInstance{
		server: listener,
		origin: adminOrigin,
		seed:   seedInit,
		init:   startupInit,
		logs:   logs,
	}
}

func TestCrossServiceAuditEndToEnd(t *testing.T) {
	iamDSN := prepareIsolatedSchema(t, "IDENTITY_TEST_POSTGRES_DSN", defaultIdentityDSN, "identity_aud_e2e")
	kafkaBroker, auditTopic, chAddr, chUser, chPass, chDB := prepareAuditInfra(t)
	fgaURL, storeID, modelID, fgaSDK := createTempOpenFGAStore(t)

	// Grant service:admin service_read_audit on platform:default.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{User: "service:admin", Relation: "service_read_audit", Object: "platform:default"},
		},
	}).Execute(); err != nil {
		t.Fatalf("grant service:admin service_read_audit: %v", err)
	}

	// Enable W3C TraceContext propagation in-process so Admin HTTP -> gRPC -> Identity shares trace_id!
	prevTP := otel.GetTracerProvider()
	prevProp := otel.GetTextMapPropagator()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
		otel.SetTextMapPropagator(prevProp)
	})

	traceSinkAddr := startSilentSinkListener(t)
	smtp := startMockSMTPServer(t)
	iamBin := buildIdentityBinary(t)
	auditBin := buildAuditBinary(t)

	adminListener := httptest.NewUnstartedServer(nil)
	t.Cleanup(adminListener.Close)
	adminOrigin := "http://" + adminListener.Listener.Addr().String()
	envoyCallbackURI := adminOrigin + "/oauth2/callback"

	iamHTTPAddr := reserveTCPAddr(t)
	iamGRPCAddr := reserveTCPAddr(t)
	iamOrigin, initialPassword, iamRSAKey := startRealIdentityWithAudit(
		t, iamBin, iamHTTPAddr, iamGRPCAddr, iamDSN,
		fgaURL, storeID, modelID, smtp.addr,
		envoyCallbackURI,
		kafkaBroker, auditTopic, traceSinkAddr,
	)

	auditHTTPAddr := reserveTCPAddr(t)
	auditGRPCAddr := reserveTCPAddr(t)
	stopAudit := startRealAuditProcess(
		t, auditBin, auditHTTPAddr, auditGRPCAddr, iamOrigin,
		fgaURL, storeID, modelID,
		kafkaBroker, auditTopic,
		chAddr, chUser, chPass, chDB,
	)

	adminApp := buildAuditEnabledAdminInstance(
		t,
		iamOrigin, iamGRPCAddr, auditGRPCAddr,
		fgaURL, storeID, modelID,
		kafkaBroker, auditTopic, traceSinkAddr,
		adminListener,
	)
	if err := adminApp.init.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}

	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// 1. Unauthenticated GET /v1/admin/audit/events -> 401 UNAUTHENTICATED.
	unauthAuditRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/events", "", "")
	if unauthAuditRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ListEvents status = %d, want 401", unauthAuditRes.StatusCode)
	}

	// 2. Failed Identity login (wrong password) + Auth Flow CompleteUpdatePassword + Envoy OIDC token exchange.
	const wrongPass = "{{SECRET_0008wrongpass}}"
	badFlowRes, badFlowRaw := doJSON(t, http.MethodPost, iamOrigin+"/v1/identity/authn/flows", iamOrigin, "{}")
	if badFlowRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateAuthFlow(wrong pass) status=%d body=%s", badFlowRes.StatusCode, string(badFlowRaw))
	}
	var badFlowPayload struct {
		Flow struct {
			FlowID string `json:"flowId"`
		} `json:"flow"`
	}
	if err := json.Unmarshal(badFlowRaw, &badFlowPayload); err != nil {
		t.Fatal(err)
	}
	badOwnerCookie := cookieByName(badFlowRes.Cookies(), "identity_session")
	badLoginRes, _ := doJSON(t, http.MethodPost, iamOrigin+"/v1/identity/authn/flows/"+badFlowPayload.Flow.FlowID+":submitPassword", iamOrigin,
		fmt.Sprintf(`{"email":%q,"password":%q}`, adminBootstrapEml, wrongPass), badOwnerCookie)
	if badLoginRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password SubmitPassword status = %d, want 401", badLoginRes.StatusCode)
	}

	// Trigger Identity /authorize before Identity session exists -> unauthenticated /authorize/callback 302 /login must NOT emit noise.
	preAuthURL := fmt.Sprintf("%s/authorize?response_type=code&client_id=admin&redirect_uri=%s&scope=openid+profile+email&state=pre-login&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM&code_challenge_method=S256",
		iamOrigin, url.QueryEscape(envoyCallbackURI))
	iamAuthRes, err := noRedirect.Get(preAuthURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = iamAuthRes.Body.Close()
	cbURL := iamAuthRes.Header.Get("Location")
	if !strings.HasPrefix(cbURL, "http") {
		cbURL = iamOrigin + cbURL
	}
	unauthIAMCBRes, err := noRedirect.Get(cbURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthIAMCBRes.Body.Close()
	if unauthIAMCBRes.StatusCode != http.StatusFound || !strings.Contains(unauthIAMCBRes.Header.Get("Location"), "/login?") {
		t.Fatalf("expected 302 /login redirect on unauthenticated Identity callback, got %d %q", unauthIAMCBRes.StatusCode, unauthIAMCBRes.Header.Get("Location"))
	}

	// Complete initial password change on Identity and exchange an aud="admin" OIDC access token.
	iamCookie := performIdentityAuthFlowLogin(t, iamOrigin, adminBootstrapEml, initialPassword, adminNewPassword)
	adminToken := exchangeEnvoyOIDCToken(t, iamOrigin, envoyCallbackURI, iamCookie)

	// 3. Read-only endpoints (GetAccess, ListUsers, ListOAuthClients) must succeed and produce zero audit events.
	if sRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, ""); sRes.StatusCode != http.StatusOK {
		t.Fatalf("GetAccess status = %d", sRes.StatusCode)
	}
	if lRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/users", adminToken, ""); lRes.StatusCode != http.StatusOK {
		t.Fatalf("ListUsers status = %d", lRes.StatusCode)
	}
	if lcRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/oauth-clients", adminToken, ""); lcRes.StatusCode != http.StatusOK {
		t.Fatalf("ListOAuthClients status = %d", lcRes.StatusCode)
	}

	// 4. Cross-service mutations: CreateUser, UpdateUser, SetUserPassword, OAuthClient create/secret, plus non-admin 403 rejection.
	const (
		bobPass      = "{{SECRET_0009bobinit}}"
		bobResetPass = "{{SECRET_0010bobreset}}"
	)
	createRes, createRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/users", adminToken,
		fmt.Sprintf(`{"user":{"email":"bob-audit@plateau.local","profile":{"nickname":"BobAudit"}},"password":%q}`, bobPass))
	if createRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateUser status=%d body=%s", createRes.StatusCode, string(createRaw))
	}
	createdBob := new(adminv1.CreateUserResponse)
	if err := protojson.Unmarshal(createRaw, createdBob); err != nil {
		t.Fatal(err)
	}
	bobName := createdBob.GetUser().GetName()

	patchRes, patchRaw := doAdminJSON(t, http.MethodPatch, adminOrigin+"/v1/admin/"+bobName+"?updateMask=profile.nickname", adminToken,
		fmt.Sprintf(`{"name":%q,"etag":%q,"profile":{"nickname":"BobUpdated"}}`, bobName, createdBob.GetUser().GetEtag()))
	if patchRes.StatusCode != http.StatusOK {
		t.Fatalf("UpdateUser status=%d body=%s", patchRes.StatusCode, string(patchRaw))
	}

	setPwdRes, setPwdRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":setPassword", adminToken,
		fmt.Sprintf(`{"newPassword":%q}`, bobResetPass))
	if setPwdRes.StatusCode != http.StatusOK {
		t.Fatalf("SetUserPassword status=%d body=%s", setPwdRes.StatusCode, string(setPwdRaw))
	}

	createCliRes, createCliRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/oauth-clients", adminToken, `{
		"oauthClientId": "audit-e2e-app",
		"initialSecretName": "审计测试初始密钥",
		"oauthClient": {
			"displayName": "Audit E2E App",
			"applicationType": "APPLICATION_TYPE_WEB",
			"tokenEndpointAuthMethod": "TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC",
			"redirectUris": ["https://audit-e2e.example.com/callback"],
			"allowedGrantTypes": ["authorization_code"],
			"allowedScopes": ["openid", "profile"]
		}
	}`)
	if createCliRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateOAuthClient status=%d body=%s", createCliRes.StatusCode, string(createCliRaw))
	}
	var createdCliPayload struct {
		ClientSecret string `json:"clientSecret"`
	}
	if err := json.Unmarshal(createCliRaw, &createdCliPayload); err != nil || createdCliPayload.ClientSecret == "" {
		t.Fatalf("CreateOAuthClient decode err=%v body=%s", err, string(createCliRaw))
	}

	rotSecRes, rotSecRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/oauthClients/audit-e2e-app/secrets", adminToken,
		`{"secretName":"审计测试轮换密钥"}`)
	if rotSecRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateOAuthClientSecret status=%d body=%s", rotSecRes.StatusCode, string(rotSecRaw))
	}
	var rotSecPayload struct {
		SecretValue string `json:"secretValue"`
	}
	if err := json.Unmarshal(rotSecRaw, &rotSecPayload); err != nil || rotSecPayload.SecretValue == "" {
		t.Fatalf("CreateOAuthClientSecret decode err=%v body=%s", err, string(rotSecRaw))
	}

	// Mint a non-admin JWT signed by Identity's signing key and verify GET /v1/admin/access and GET /v1/admin/audit/events return 403 and emit authz.denied events.
	jwksRes, err := http.Get(iamOrigin + "/keys")
	if err != nil {
		t.Fatal(err)
	}
	var jwksDoc struct {
		Keys []struct {
			Kid string `json:"kid"`
		} `json:"keys"`
	}
	_ = json.NewDecoder(jwksRes.Body).Decode(&jwksDoc)
	_ = jwksRes.Body.Close()
	if len(jwksDoc.Keys) == 0 || jwksDoc.Keys[0].Kid == "" {
		t.Fatal("missing kid in Identity /keys")
	}
	now := time.Now()
	nonAdminJWT := jwt.NewWithClaims(jwt.SigningMethodRS256, authnjwt.AccessClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    iamOrigin,
			Subject:   createdBob.GetUser().GetUserId(),
			Audience:  jwt.ClaimStrings{"admin"},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
			ID:        uuid.NewString(),
		},
		ClientID:  "admin",
		TokenUse:  "access",
		ActorType: security.ActorTypeHuman,
	})
	nonAdminJWT.Header["kid"] = jwksDoc.Keys[0].Kid
	nonAdminJWT.Header["typ"] = "JWT"
	nonAdminToken, err := nonAdminJWT.SignedString(iamRSAKey)
	if err != nil {
		t.Fatal(err)
	}
	if accessDeniedRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", nonAdminToken, ""); accessDeniedRes.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin GetAccess status = %d, want 403", accessDeniedRes.StatusCode)
	}
	if deniedRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/events", nonAdminToken, ""); deniedRes.StatusCode != http.StatusForbidden {
		t.Fatalf("non-admin ListEvents status = %d, want 403", deniedRes.StatusCode)
	}

	// 5. Poll GET /v1/admin/audit/events until Kafka -> Audit -> ClickHouse flushes all expected events.
	var allEvents []*auditv1.Event
	pollDeadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(pollDeadline) {
		listRes, listRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/events?pageSize=100", adminToken, "")
		if listRes.StatusCode == http.StatusOK {
			payload := new(adminv1.ListEventsResponse)
			if err := protojson.Unmarshal(listRaw, payload); err == nil {
				allEvents = payload.GetEvents()
				hasAdminUpdate := false
				hasIAMUpdate := false
				hasAdminClientCreate := false
				hasAuthzDenied := false
				hasAccessDenied := false
				for _, ev := range allEvents {
					if ev.GetOperation() == "/plateau.admin.v1.UserService/UpdateUser" && ev.GetService() == "//admin.service" {
						hasAdminUpdate = true
					}
					if ev.GetOperation() == "/plateau.identity.v1.UserService/UpdateUser" && ev.GetService() == "//identity.service" {
						hasIAMUpdate = true
					}
					if ev.GetOperation() == "/plateau.admin.v1.OAuthClientService/CreateOAuthClient" && ev.GetService() == "//admin.service" {
						hasAdminClientCreate = true
					}
					if ev.GetOperation() == "/plateau.admin.v1.AuditService/ListEvents" && ev.GetEventType() == "plateau.security.authz.denied.v1" {
						hasAuthzDenied = true
					}
					if ev.GetOperation() == "/plateau.admin.v1.AccessService/GetAccess" && ev.GetEventType() == "plateau.security.authz.denied.v1" {
						hasAccessDenied = true
					}
				}
				if hasAdminUpdate && hasIAMUpdate && hasAdminClientCreate && hasAuthzDenied && hasAccessDenied {
					break
				}
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if len(allEvents) == 0 {
		t.Fatal("no audit events returned from GET /v1/admin/audit/events")
	}

	// Verify AC-P1 & AC-P2 across persisted ClickHouse events:
	var adminUpdateEv, iamUpdateEv *auditv1.Event
	var hasOIDCAuthorize, hasAccessDenied, hasFailedLogin bool
	for _, ev := range allEvents {
		// Successful read-only RPCs and token exchanges must NEVER appear!
		switch ev.GetOperation() {
		case "/plateau.admin.v1.UserService/ListUsers",
			"/plateau.admin.v1.UserService/GetUser",
			"/plateau.identity.v1.UserService/ListUsers",
			"/plateau.identity.v1.UserService/GetUser",
			"/plateau.admin.v1.OAuthClientService/ListOAuthClients",
			"/plateau.admin.v1.OAuthClientService/GetOAuthClient",
			"/plateau.identity.v1.OAuthClientService/ListOAuthClients",
			"/plateau.identity.v1.OAuthClientService/GetOAuthClient",
			"/plateau.identity.v1.AccountService/GetProfile",
			"/plateau.identity.v1.AuthnService/CreateAuthFlow",
			"/plateau.identity.v1.AuthnService/GetAuthFlow",
			"POST /oauth/token":
			t.Fatalf("unexpected noise event persisted for read-only/token operation: %+v", ev)
		case "/plateau.admin.v1.AccessService/GetAccess":
			if ev.GetSuccess() {
				t.Fatalf("unexpected noise event persisted for successful GetAccess: %+v", ev)
			}
			hasAccessDenied = true
		}
		if ev.GetOperation() == "GET /authorize/callback" && !ev.GetSuccess() {
			t.Fatalf("unauthenticated 302 /login redirect leaked as failed callback event: %+v", ev)
		}
		if ev.GetOperation() == "GET /authorize/callback" && ev.GetSuccess() {
			hasOIDCAuthorize = true
		}
		if ev.GetOperation() == "/plateau.identity.v1.AuthnService/SubmitPassword" && !ev.GetSuccess() && ev.GetActorType() == "anonymous" {
			hasFailedLogin = true
		}
		if ev.GetOperation() == "/plateau.admin.v1.UserService/UpdateUser" && ev.GetService() == "//admin.service" {
			adminUpdateEv = ev
		}
		if ev.GetOperation() == "/plateau.identity.v1.UserService/UpdateUser" && ev.GetService() == "//identity.service" {
			iamUpdateEv = ev
		}

		// Sensitive credential zero-leakage check across every persisted event!
		rawEv, _ := protojson.Marshal(ev)
		for _, secret := range []string{
			initialPassword,
			adminNewPassword,
			wrongPass,
			bobPass,
			bobResetPass,
			createdCliPayload.ClientSecret,
			rotSecPayload.SecretValue,
			oidcClientSecret,
			iamCookie.Value,
			adminToken,
			nonAdminToken,
		} {
			if secret != "" && strings.Contains(string(rawEv), secret) {
				t.Fatalf("secret %q leaked into persisted audit event: %s", secret, string(rawEv))
			}
		}
	}

	if !hasOIDCAuthorize || !hasAccessDenied || !hasFailedLogin {
		t.Fatalf("missing key authn/authz audit events: oidcAuthorize=%v accessDenied=%v failedLogin=%v", hasOIDCAuthorize, hasAccessDenied, hasFailedLogin)
	}
	if adminUpdateEv == nil || iamUpdateEv == nil {
		t.Fatalf("missing cross-service UpdateUser events: admin=%v identity=%v", adminUpdateEv, iamUpdateEv)
	}
	if adminUpdateEv.GetActorType() != "human" || adminUpdateEv.GetActorId() == "" || adminUpdateEv.GetClientIp() == "" {
		t.Fatalf("unexpected Admin UpdateUser actor/ip: %+v", adminUpdateEv)
	}
	if iamUpdateEv.GetActorType() != "service" || iamUpdateEv.GetActorId() != "admin" {
		t.Fatalf("unexpected Identity UpdateUser actor: %+v", iamUpdateEv)
	}
	if adminUpdateEv.GetTraceId() == "" || adminUpdateEv.GetTraceId() != iamUpdateEv.GetTraceId() {
		t.Fatalf("cross-service trace_id mismatch: admin=%q identity=%q", adminUpdateEv.GetTraceId(), iamUpdateEv.GetTraceId())
	}

	// Verify traceId filter and GetEvent detail endpoint.
	traceFilterURL := adminOrigin + "/v1/admin/audit/events?traceId=" + url.QueryEscape(adminUpdateEv.GetTraceId())
	traceRes, traceRaw := doAdminJSON(t, http.MethodGet, traceFilterURL, adminToken, "")
	if traceRes.StatusCode != http.StatusOK {
		t.Fatalf("ListEvents(traceId) status=%d body=%s", traceRes.StatusCode, string(traceRaw))
	}
	tracePayload := new(adminv1.ListEventsResponse)
	if err := protojson.Unmarshal(traceRaw, tracePayload); err != nil {
		t.Fatal(err)
	}
	if len(tracePayload.GetEvents()) < 2 {
		t.Fatalf("expected >= 2 correlated events for trace_id %q, got %d", adminUpdateEv.GetTraceId(), len(tracePayload.GetEvents()))
	}

	getRes, getRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/"+adminUpdateEv.GetName(), adminToken, "")
	if getRes.StatusCode != http.StatusOK {
		t.Fatalf("GetEvent(%s) status=%d body=%s", adminUpdateEv.GetName(), getRes.StatusCode, string(getRaw))
	}
	singleEv := new(auditv1.Event)
	if err := protojson.Unmarshal(getRaw, singleEv); err != nil || singleEv.GetEventId() != adminUpdateEv.GetEventId() {
		t.Fatalf("GetEvent unmarshal err=%v got=%+v", err, singleEv)
	}

	// 6. AC-P3: Remove service:admin service_read_audit -> 503 DOWNSTREAM_UNAVAILABLE while preserving Admin access!
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{
			{User: "service:admin", Relation: "service_read_audit", Object: "platform:default"},
		},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	degradedRes, degradedRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/events", adminToken, "")
	if degradedRes.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(degradedRaw), "ADMIN_AUDIT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE") {
		t.Fatalf("expected 503 DOWNSTREAM_UNAVAILABLE when service:admin lacks service_read_audit, got status=%d body=%s", degradedRes.StatusCode, string(degradedRaw))
	}
	if sessAfter503, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, ""); sessAfter503.StatusCode != http.StatusOK {
		t.Fatalf("Admin access was invalidated after downstream 403->503: status=%d", sessAfter503.StatusCode)
	}

	// Restore tuple -> 200 OK again.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{User: "service:admin", Relation: "service_read_audit", Object: "platform:default"},
		},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	if okAgain, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/events", adminToken, ""); okAgain.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK after restoring service:admin service_read_audit, got %d", okAgain.StatusCode)
	}

	// Stop audit.service -> 503 DOWNSTREAM_UNAVAILABLE and Admin access STILL 200 OK!
	stopAudit()
	downRes, downRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/audit/events", adminToken, "")
	if downRes.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(downRaw), "ADMIN_AUDIT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE") {
		t.Fatalf("expected 503 DOWNSTREAM_UNAVAILABLE when audit.service is down, got status=%d body=%s", downRes.StatusCode, string(downRaw))
	}
	if sessAfterDown, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, ""); sessAfterDown.StatusCode != http.StatusOK {
		t.Fatalf("Admin access was invalidated after audit.service shutdown: status=%d", sessAfterDown.StatusCode)
	}
}
