package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	jwtkeypb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/jwt/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/data"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/service"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/startup"
	"github.com/Servora-Kit/plateau/security/audit"
	authnjwt "github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	defaultIdentityDSN = "postgres://postgres:postgres@127.0.0.1:5432/identity?sslmode=disable"
	defaultFGAURL      = "http://127.0.0.1:18080"
	defaultRedisAddr   = "127.0.0.1:6379"
	defaultRedisPass   = "redis"
	adminBootstrapEml  = "admin@plateau.local"
	adminNewPassword   = "AdminPermanentPass!2026"
	oidcClientSecret   = "integration-admin-oidc-secret-32b"
)

func buildIdentityBinary(t *testing.T) string {
	t.Helper()
	binPath := filepath.Join(t.TempDir(), "identity-server")
	repoRoot, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", binPath, "./app/identity/service/cmd/server")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CC=/usr/bin/clang")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build identity server binary: %v\n%s", err, string(out))
	}
	return binPath
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type mockSMTPServer struct {
	addr         string
	failDelivery atomic.Bool

	mu       sync.Mutex
	messages []string
}

func startMockSMTPServer(t *testing.T) *mockSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &mockSMTPServer{addr: ln.Addr().String()}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handleConn(conn)
		}
	}()
	return s
}

func (s *mockSMTPServer) handleConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	writeLine := func(line string) {
		_, _ = io.WriteString(conn, line+"\r\n")
	}
	writeLine("220 localhost ESMTP ready")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		upper := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			writeLine("250-localhost")
			writeLine("250 8BITMIME")
		case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"), strings.HasPrefix(upper, "RSET"), strings.HasPrefix(upper, "NOOP"):
			writeLine("250 2.1.0 OK")
		case upper == "DATA":
			writeLine("354 End data with <CR><LF>.<CR><LF>")
			var msg strings.Builder
			for {
				dl, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dl, "\r\n") == "." {
					break
				}
				msg.WriteString(dl)
			}
			if s.failDelivery.Load() {
				writeLine("554 5.0.0 Simulated SMTP delivery failure")
				continue
			}
			s.mu.Lock()
			s.messages = append(s.messages, msg.String())
			s.mu.Unlock()
			writeLine("250 2.0.0 Queued")
		case strings.HasPrefix(upper, "QUIT"):
			writeLine("221 2.0.0 Bye")
			return
		default:
			writeLine("250 OK")
		}
	}
}

func (s *mockSMTPServer) messageCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages)
}

func (s *mockSMTPServer) latestVerifyToken(t *testing.T) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.messages) == 0 {
		t.Fatal("expected at least one captured SMTP message")
	}
	raw := strings.ReplaceAll(s.messages[len(s.messages)-1], "=\r\n", "")
	raw = strings.ReplaceAll(raw, "=\n", "")
	m := regexp.MustCompile(`/verify-email#([A-Za-z0-9_-]+)`).FindStringSubmatch(raw)
	if len(m) < 2 {
		t.Fatalf("failed to extract verification token from email:\n%s", raw)
	}
	return m[1]
}

func reserveTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func prepareIsolatedSchema(t *testing.T, envName, fallbackDSN, prefix string) string {
	t.Helper()
	explicit := os.Getenv(envName)
	dsn := explicit
	if dsn == "" {
		dsn = fallbackDSN
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open %s: %v", envName, err)
	}
	pingCtx, cancelPing := context.WithTimeout(t.Context(), 5*time.Second)
	err = db.PingContext(pingCtx)
	cancelPing()
	if err != nil {
		_ = db.Close()
		if explicit == "" {
			t.Skipf("%s not set and default local Postgres unreachable: %v", envName, err)
		}
		t.Fatalf("connect %s: %v", envName, err)
	}
	schema := prefix + "_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := db.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		_ = db.Close()
		t.Fatalf("create schema %s: %v", schema, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		_ = db.Close()
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "search_path=" + schema
}

func createTempOpenFGAStore(t *testing.T) (string, string, string, *fgaclient.OpenFgaClient) {
	t.Helper()
	fgaURL := os.Getenv("FGA_API_URL")
	if fgaURL == "" {
		fgaURL = defaultFGAURL
	}

	body := strings.NewReader(`{"name":"admin_e2e_` + strings.ReplaceAll(uuid.NewString(), "-", "") + `"}`)
	resp, err := http.Post(fgaURL+"/stores", "application/json", body)
	if err != nil {
		t.Fatalf("create temporary OpenFGA store at %s: %v", fgaURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("create OpenFGA store status=%d body=%s", resp.StatusCode, string(raw))
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.ID == "" {
		t.Fatalf("decode OpenFGA store response: %v", err)
	}
	storeID := created.ID
	t.Cleanup(func() {
		req, err := http.NewRequest(http.MethodDelete, fgaURL+"/stores/"+storeID, nil)
		if err == nil {
			res, err := http.DefaultClient.Do(req)
			if err == nil {
				_ = res.Body.Close()
			}
		}
	})

	modelPath, err := filepath.Abs("../../../../../manifests/openfga/fga.mod")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("fga", "--api-url", fgaURL, "model", "write", "--store-id", storeID, "--file", modelPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fga model write failed: %v\n%s", err, string(out))
	}
	var written struct {
		AuthorizationModelID string `json:"authorization_model_id"`
		AuthorizationModel   struct {
			ID string `json:"id"`
		} `json:"authorization_model"`
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out, &written); err != nil {
		t.Fatalf("parse fga model write output: %v\n%s", err, string(out))
	}
	modelID := written.AuthorizationModelID
	if modelID == "" {
		modelID = written.AuthorizationModel.ID
	}
	if modelID == "" {
		modelID = written.ID
	}
	if modelID == "" {
		t.Fatalf("empty model ID from fga model write: %s", string(out))
	}

	sdk, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               fgaURL,
		StoreId:              storeID,
		AuthorizationModelId: modelID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pre-seed platform service tuples for service:admin.
	// Human admin tuple user:<id> super_admin platform:default is intentionally NOT pre-seeded so SeedInitializer is proven!
	if _, err := sdk.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{
			{User: "service:admin", Relation: "service_manage_users", Object: "platform:default"},
			{User: "service:admin", Relation: "service_expunge_users", Object: "platform:default"},
			{User: "service:admin", Relation: "service_manage_clients", Object: "platform:default"},
			{User: "service:admin", Relation: "service_manage_idps", Object: "platform:default"},
		},
	}).Execute(); err != nil {
		t.Fatalf("seed service:admin tuples: %v", err)
	}

	return fgaURL, storeID, modelID, sdk
}

func startRealIdentityProcess(
	t *testing.T,
	identityBin string,
	identityHTTPAddr string,
	identityGRPCAddr string,
	identityDSN string,
	fgaURL, storeID, modelID string,
	smtpAddr string,
	adminCallbackURI string,
) (string, string) {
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
	identityOrigin := "http://" + identityHTTPAddr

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
  log:
    level: LOG_LEVEL_UNSPECIFIED
    backends:
      - stdout: {}
`, identityHTTPAddr, identityGRPCAddr, identityDSN, identityOrigin),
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
`, identityOrigin, signingPath, cryptoPath, oidcClientSecret, adminCallbackURI),
		"openfga.yaml": fmt.Sprintf("open_fga:\n  api_url: %q\n  store_id: %q\n  model_id: %q\n", fgaURL, storeID, modelID),
		"session.yaml": "session:\n  lifetime: 86400s\n  idle_timeout: 3600s\n  cookie:\n    name: identity_session\n    secure: false\n",
		"redis.yaml":   fmt.Sprintf("redis:\n  network: tcp\n  addr: %q\n  password: %q\n  db: 0\n", defaultRedisAddr, defaultRedisPass),
		"cap.yaml":     fmt.Sprintf("cap:\n  signing_secret: %q\n  redis_key_prefix: %q\n", "identity-test-cap-secret-at-least-32-bytes", "it_"+uuid.NewString()+":"),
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
	cmd := exec.Command(identityBin, "-conf", confDir)
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start identity-server: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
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
	})

	// Wait for Identity discovery endpoint & extract initial_password emitted once at bootstrap.
	initPassRe := regexp.MustCompile(`initial_password[=:"\s]+([A-Za-z0-9_-]{16,})`)
	deadline := time.Now().Add(15 * time.Second)
	var initialPassword string
	for time.Now().Before(deadline) {
		if initialPassword == "" {
			if m := initPassRe.FindStringSubmatch(logs.String()); len(m) == 2 {
				initialPassword = m[1]
			}
		}
		res, err := http.Get(identityOrigin + "/.well-known/openid-configuration")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK && initialPassword != "" {
				if grpcConn, dialErr := net.DialTimeout("tcp", identityGRPCAddr, 100*time.Millisecond); dialErr == nil {
					_ = grpcConn.Close()
					return identityOrigin, initialPassword
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("Identity server did not become ready in time; logs:\n%s", logs.String())
	return "", ""
}

type adminInstance struct {
	server *httptest.Server
	origin string
	seed   *biz.SeedInitializer
	init   *startup.Initializer
	logs   *syncBuffer
}

func buildAdminInstance(
	t *testing.T,
	identityOrigin string,
	identityGRPCAddr string,
	clientSecret string,
	fgaURL, storeID, modelID string,
	existingListener *httptest.Server,
) *adminInstance {
	t.Helper()
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	srv := existingListener
	if srv == nil {
		srv = httptest.NewUnstartedServer(nil)
		t.Cleanup(srv.Close)
	}
	adminOrigin := "http://" + srv.Listener.Addr().String()

	dialCfg := &corepb.Data{
		Client: &corepb.Data_Client{
			Services: []*corepb.Data_Client_Service{
				{
					Name: "identity.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{
							Protocol: "grpc",
							Endpoint: identityGRPCAddr,
							Timeout:  durationpb.New(5 * time.Second),
						},
					},
				},
				{
					Name: "audit.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{
							Protocol: "grpc",
							Endpoint: "127.0.0.1:1",
							Timeout:  durationpb.New(5 * time.Second),
						},
					},
				},
				{
					Name: "resourcemanager.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{
							Protocol: "grpc",
							Endpoint: "127.0.0.1:1",
							Timeout:  durationpb.New(5 * time.Second),
						},
					},
				},
			},
		},
	}

	oidcCfg := &oidcpb.OIDCClient{
		Issuer:       proto.String(identityOrigin),
		ClientId:     proto.String("admin"),
		ClientSecret: proto.String(clientSecret),
		HttpTimeout:  durationpb.New(5 * time.Second),
	}

	dialer, closeDialer, err := data.NewDialer(dialCfg, nil, nil, oidcCfg, nil, logger)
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
	identityUserRepo, err := data.NewIdentityUserRepo(d)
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
	authorizer, err := openfga.NewDefault(fgaClient)
	if err != nil {
		t.Fatal(err)
	}
	seedInit, err := biz.NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String(adminBootstrapEml),
	}, identityUserRepo, seedRepo, logger)
	if err != nil {
		t.Fatal(err)
	}
	startupInit, err := startup.NewInitializer(seedInit)
	if err != nil {
		t.Fatal(err)
	}
	accessUC, err := biz.NewAccessUsecase(authorizer, identityUserRepo, seedInit, logger)
	if err != nil {
		t.Fatal(err)
	}
	userUC, err := biz.NewUserUsecase(identityUserRepo, authorizer, logger)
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
	httpJWTAuthn := mustNewTestHTTPJWTAuthn(t, identityOrigin, oidcCfg)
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
	auditor := audit.Noop()
	mcpSrv := mustNewTestMCPServer(t, identityOrigin, adminOrigin, nil, auditor, authorizer, userSvc, oauthClientSvc, idpSvc, auditSvc, tenantSvc, logger)

	httpServer, err := NewHTTPServer(
		&corepb.Server{Http: &corepb.Server_HTTP{Listen: &corepb.Server_Listen{Timeout: durationpb.New(15 * time.Second)}}},
		nil,
		nil,
		httpJWTAuthn,
		auditor,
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
	srv.Config.Handler = httpServer
	srv.Start()

	return &adminInstance{
		server: srv,
		origin: adminOrigin,
		seed:   seedInit,
		init:   startupInit,
		logs:   logs,
	}
}

func doAdminJSON(t *testing.T, method, fullURL, bearerToken, body string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, fullURL, reader)
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s error: %v", method, fullURL, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, raw
}

func doJSON(t *testing.T, method, fullURL, origin, body string, cookies ...*http.Cookie) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, fullURL, reader)
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s error: %v", method, fullURL, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, raw
}

func cookieByName(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func performIdentityAuthFlowLogin(t *testing.T, identityOrigin, email, password, newPassword string) *http.Cookie {
	t.Helper()
	createRes, createRaw := doJSON(t, http.MethodPost, identityOrigin+"/v1/identity/authn/flows", identityOrigin, "{}")
	if createRes.StatusCode != http.StatusOK {
		t.Fatalf("Identity CreateAuthFlow status=%d body=%s", createRes.StatusCode, string(createRaw))
	}
	var createPayload struct {
		Flow struct {
			FlowID string `json:"flowId"`
		} `json:"flow"`
	}
	if err := json.Unmarshal(createRaw, &createPayload); err != nil || createPayload.Flow.FlowID == "" {
		t.Fatalf("Identity CreateAuthFlow decode err=%v body=%s", err, string(createRaw))
	}
	flowID := createPayload.Flow.FlowID
	ownerCookie := cookieByName(createRes.Cookies(), "identity_session")
	if ownerCookie == nil || ownerCookie.Value == "" {
		t.Fatal("expected identity_session owner cookie from CreateAuthFlow")
	}

	submitRes, submitRaw := doJSON(
		t,
		http.MethodPost,
		identityOrigin+"/v1/identity/authn/flows/"+flowID+":submitPassword",
		identityOrigin,
		fmt.Sprintf(`{"email":%q,"password":%q}`, email, password),
		ownerCookie,
	)
	if submitRes.StatusCode != http.StatusOK {
		t.Fatalf("Identity SubmitPassword(%s) status=%d body=%s", email, submitRes.StatusCode, string(submitRaw))
	}
	if newPassword == "" {
		loginCookie := cookieByName(submitRes.Cookies(), "identity_session")
		if loginCookie == nil || loginCookie.Value == "" {
			t.Fatalf("expected rotated identity_session cookie after SubmitPassword(%s)", email)
		}
		return loginCookie
	}

	if updated := cookieByName(submitRes.Cookies(), "identity_session"); updated != nil && updated.Value != "" {
		ownerCookie = updated
	}
	completeRes, completeRaw := doJSON(
		t,
		http.MethodPost,
		identityOrigin+"/v1/identity/authn/flows/"+flowID+":completeUpdatePassword",
		identityOrigin,
		fmt.Sprintf(`{"newPassword":%q}`, newPassword),
		ownerCookie,
	)
	if completeRes.StatusCode != http.StatusOK {
		t.Fatalf("Identity CompleteUpdatePassword(%s) status=%d body=%s", email, completeRes.StatusCode, string(completeRaw))
	}
	loginCookie := cookieByName(completeRes.Cookies(), "identity_session")
	if loginCookie == nil || loginCookie.Value == "" {
		t.Fatalf("expected rotated identity_session cookie after CompleteUpdatePassword(%s)", email)
	}
	return loginCookie
}

// exchangeEnvoyOIDCToken simulates Envoy Gateway's OIDC SecurityPolicy performing an
// Authorization Code + PKCE S256 exchange with client_secret_basic for client_id="admin",
// returning an aud="admin" HumanClaims Bearer access token.
func exchangeEnvoyOIDCToken(t *testing.T, identityOrigin, redirectURI string, identitySession *http.Cookie) string {
	t.Helper()
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	authURL, err := url.Parse(identityOrigin + "/authorize")
	if err != nil {
		t.Fatal(err)
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", "admin")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", "openid profile email offline_access")
	q.Set("state", "envoy-state-"+uuid.NewString())
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL.RawQuery = q.Encode()

	req1, _ := http.NewRequest(http.MethodGet, authURL.String(), nil)
	if identitySession != nil {
		req1.AddCookie(identitySession)
	}
	res1, err := noRedirect.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	_ = res1.Body.Close()
	if res1.StatusCode != http.StatusFound {
		t.Fatalf("Identity /authorize status = %d, want 302", res1.StatusCode)
	}
	identityCallbackLoc := res1.Header.Get("Location")
	if strings.HasPrefix(identityCallbackLoc, "/") {
		identityCallbackLoc = identityOrigin + identityCallbackLoc
	}

	req2, _ := http.NewRequest(http.MethodGet, identityCallbackLoc, nil)
	if identitySession != nil {
		req2.AddCookie(identitySession)
	}
	res2, err := noRedirect.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = res2.Body.Close()
	if res2.StatusCode != http.StatusFound {
		t.Fatalf("Identity /authorize/callback status = %d, want 302 (loc=%s)", res2.StatusCode, identityCallbackLoc)
	}
	cbLoc, err := url.Parse(res2.Header.Get("Location"))
	if err != nil || cbLoc.Query().Get("code") == "" {
		t.Fatalf("unexpected callback redirect location: %q err=%v", res2.Header.Get("Location"), err)
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {cbLoc.Query().Get("code")},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	tokReq, err := http.NewRequest(http.MethodPost, identityOrigin+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokReq.SetBasicAuth("admin", oidcClientSecret)
	tokRes, err := http.DefaultClient.Do(tokReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tokRes.Body.Close() }()
	rawTok, _ := io.ReadAll(tokRes.Body)
	if tokRes.StatusCode != http.StatusOK {
		t.Fatalf("Identity /oauth/token status=%d body=%s", tokRes.StatusCode, string(rawTok))
	}
	var tokenPayload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(rawTok, &tokenPayload); err != nil || tokenPayload.AccessToken == "" || tokenPayload.RefreshToken == "" {
		t.Fatalf("decode /oauth/token response err=%v body=%s", err, string(rawTok))
	}
	return tokenPayload.AccessToken
}

func assertErrorReason(t *testing.T, status int, raw []byte, wantStatus int, wantReason string) {
	t.Helper()
	if status != wantStatus {
		t.Fatalf("status = %d, want %d; body = %s", status, wantStatus, string(raw))
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode error JSON: %v; body = %s", err, string(raw))
	}
	if payload.Reason != wantReason {
		t.Fatalf("error reason = %q, want %q; body = %s", payload.Reason, wantReason, string(raw))
	}
}

func TestAdminEndToEndIntegration(t *testing.T) {
	identityDSN := prepareIsolatedSchema(t, "IDENTITY_TEST_POSTGRES_DSN", defaultIdentityDSN, "identity_e2e")
	fgaURL, storeID, modelID, fgaSDK := createTempOpenFGAStore(t)
	smtp := startMockSMTPServer(t)

	identityBin := buildIdentityBinary(t)

	identityHTTPAddr := reserveTCPAddr(t)
	identityGRPCAddr := reserveTCPAddr(t)
	identityOrigin := "http://" + identityHTTPAddr

	adminUnstarted := httptest.NewUnstartedServer(nil)
	t.Cleanup(adminUnstarted.Close)
	adminOrigin := "http://" + adminUnstarted.Listener.Addr().String()
	envoyCallbackURI := adminOrigin + "/oauth2/callback"

	// Verify Fail-Fast startup checks when Identity is not yet reachable.
	if _, _, jwtErr := NewHTTPJWTAuthenticator(
		&jwtconfpb.JwtAuthnConfig{
			Issuer:   identityOrigin,
			Audience: adminOrigin + "/mcp",
			Jwks:     &jwtkeypb.JWKS{Uri: identityOrigin + "/keys"},
		},
		&oidcpb.OIDCClient{ClientId: proto.String("admin")},
	); jwtErr == nil {
		t.Fatal("expected NewHTTPJWTAuthenticator to fail fast while Identity JWKS is unreachable")
	}
	if _, _, jwtErr := authnjwt.NewDefault(&jwtconfpb.JwtAuthnConfig{
		Issuer:   identityOrigin,
		Audience: adminOrigin + "/mcp",
		Jwks:     &jwtkeypb.JWKS{Uri: identityOrigin + "/keys"},
	}); jwtErr == nil {
		t.Fatal("expected jwt.NewDefault to fail fast while Identity is unreachable")
	}

	// Start the real Identity server process before booting Admin.
	_, initialPassword := startRealIdentityProcess(
		t,
		identityBin,
		identityHTTPAddr,
		identityGRPCAddr,
		identityDSN,
		fgaURL, storeID, modelID,
		smtp.addr,
		envoyCallbackURI,
	)

	adminApp := buildAdminInstance(t, identityOrigin, identityGRPCAddr, oidcClientSecret, fgaURL, storeID, modelID, adminUnstarted)
	if err := adminApp.init.Initialize(t.Context()); err != nil {
		t.Fatalf("startup Initialize failed after Identity became healthy: %v", err)
	}
	if !adminApp.seed.Seeded() {
		t.Fatal("expected seed.Seeded() == true after startup Ensure-Seed against healthy Identity")
	}

	// Unauthenticated Admin requests must return 401 SECURITY_ERROR_REASON_UNAUTHENTICATED.
	res, raw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", "", "")
	assertErrorReason(t, res.StatusCode, raw, http.StatusUnauthorized, "SECURITY_ERROR_REASON_UNAUTHENTICATED")
	res, raw = doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/users", "", "")
	assertErrorReason(t, res.StatusCode, raw, http.StatusUnauthorized, "SECURITY_ERROR_REASON_UNAUTHENTICATED")

	// Complete initial password update via Identity Auth Flow for bootstrap user and exchange an aud="admin" OIDC access token.
	adminIdentityCookie := performIdentityAuthFlowLogin(t, identityOrigin, adminBootstrapEml, initialPassword, adminNewPassword)
	adminToken := exchangeEnvoyOIDCToken(t, identityOrigin, envoyCallbackURI, adminIdentityCookie)

	// Verify GetAccess returns plateau.identity.v1.User & BatchCheck permissions ["access_admin", ...].
	sessRes, sessRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, "")
	if sessRes.StatusCode != http.StatusOK {
		t.Fatalf("GetAccess status=%d body=%s", sessRes.StatusCode, string(sessRaw))
	}
	accessPayload := new(adminv1.GetAccessResponse)
	if err := protojson.Unmarshal(sessRaw, accessPayload); err != nil {
		t.Fatal(err)
	}
	adminUserID := accessPayload.GetUser().GetUserId()
	if adminUserID == "" || accessPayload.GetUser().GetName() != "users/"+adminUserID || accessPayload.GetUser().GetEmail() != adminBootstrapEml || !accessPayload.GetUser().GetEmailVerified() {
		t.Fatalf("unexpected GetAccess user: %+v", accessPayload.GetUser())
	}
	wantPerms := []string{"access_admin", "manage_users", "expunge_users", "manage_clients", "manage_idps", "read_audit", "view_tenants", "manage_tenants"}
	if !slices.Equal(accessPayload.GetPermissions(), wantPerms) {
		t.Fatalf("GetAccess permissions = %v, want %v", accessPayload.GetPermissions(), wantPerms)
	}

	// AC-B1 / B2: Bootstrap seed must skip when any super_admin already exists (preserving existing admins
	// and never re-granting a revoked bootstrap_admin_email on restart).
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes:  []fgaclient.ClientTupleKey{{User: "user:preserved-admin", Relation: "super_admin", Object: "platform:default"}},
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{{User: "user:" + adminUserID, Relation: "super_admin", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	secondAdmin := buildAdminInstance(t, identityOrigin, identityGRPCAddr, oidcClientSecret, fgaURL, storeID, modelID, nil)
	if err := secondAdmin.seed.Ensure(t.Context()); err != nil {
		t.Fatalf("re-run Ensure seed failed: %v", err)
	}
	if !secondAdmin.seed.Seeded() {
		t.Fatal("expected secondAdmin.seed.Seeded() == true when another super_admin already exists")
	}
	preservedCheck, err := fgaSDK.Check(t.Context()).Body(fgaclient.ClientCheckRequest{
		User: "user:preserved-admin", Relation: "super_admin", Object: "platform:default",
	}).Execute()
	if err != nil || !preservedCheck.GetAllowed() {
		t.Fatalf("bootstrap seed clobbered existing tuple: allowed=%v err=%v", preservedCheck.GetAllowed(), err)
	}
	revokedBootstrapCheck, err := fgaSDK.Check(t.Context()).Body(fgaclient.ClientCheckRequest{
		User: "user:" + adminUserID, Relation: "super_admin", Object: "platform:default",
	}).Execute()
	if err != nil || revokedBootstrapCheck.GetAllowed() {
		t.Fatalf("bootstrap seed unexpectedly re-granted revoked bootstrap admin: allowed=%v err=%v", revokedBootstrapCheck.GetAllowed(), err)
	}

	// Verify cold-start lazy seed inside GetAccess when zero super_admin exists and Initialize has not yet seeded.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{{User: "user:preserved-admin", Relation: "super_admin", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	lazyAdmin := buildAdminInstance(t, identityOrigin, identityGRPCAddr, oidcClientSecret, fgaURL, storeID, modelID, nil)
	lazyRes, lazyRaw := doAdminJSON(t, http.MethodGet, lazyAdmin.origin+"/v1/admin/access", adminToken, "")
	if lazyRes.StatusCode != http.StatusOK || !lazyAdmin.seed.Seeded() {
		t.Fatalf("lazy seed GetAccess status=%d seeded=%v body=%s", lazyRes.StatusCode, lazyAdmin.seed.Seeded(), string(lazyRaw))
	}

	// Identity browser logout does NOT invalidate an unexpired Admin JWT access token.
	identityLogoutRes, _ := doJSON(t, http.MethodPost, identityOrigin+"/v1/identity/sessions/current:logout", identityOrigin, "{}", adminIdentityCookie)
	if identityLogoutRes.StatusCode != http.StatusOK {
		t.Fatalf("Identity logout status = %d", identityLogoutRes.StatusCode)
	}
	identityProfAfterLogout, _ := doJSON(t, http.MethodGet, identityOrigin+"/v1/identity/account/profile", identityOrigin, "", adminIdentityCookie)
	if identityProfAfterLogout.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected Identity session to be 401 after Identity logout, got %d", identityProfAfterLogout.StatusCode)
	}
	sessStillOK, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, "")
	if sessStillOK.StatusCode != http.StatusOK {
		t.Fatalf("Admin JWT access was broken by Identity browser logout: status=%d", sessStillOK.StatusCode)
	}

	// AC-B4: Two-step CreateUser:
	// Case 1: Default require_password_change (omitted -> UPDATE_PASSWORD required) + SMTP succeeds -> verificationEmailSent = true.
	bobInitialPass := "BobInitialPass!2026"
	createBobRes, createBobRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/users", adminToken, fmt.Sprintf(
		`{"user":{"email":"bob@example.com","profile":{"name":"Bob Builder"}},"password":%q,"requirePasswordChange":false}`,
		bobInitialPass,
	))
	if createBobRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateUser(bob) status=%d body=%s", createBobRes.StatusCode, string(createBobRaw))
	}
	createdBob := new(adminv1.CreateUserResponse)
	if err := protojson.Unmarshal(createBobRaw, createdBob); err != nil {
		t.Fatal(err)
	}
	if !createdBob.GetVerificationEmailSent() || createdBob.GetUser().GetName() == "" || len(createdBob.GetUser().GetRequiredActions()) != 0 {
		t.Fatalf("unexpected CreateUser(bob) response: %+v", createdBob)
	}
	bobName := createdBob.GetUser().GetName()
	bobUserID := createdBob.GetUser().GetUserId()
	bobVerifyToken := smtp.latestVerifyToken(t)

	// Activate Bob on Identity and confirm an ordinary user holding a valid aud="admin" JWT gets 403 on GetAccess and ListUsers.
	verifyBobRes, verifyBobRaw := doJSON(t, http.MethodPost, identityOrigin+"/v1/identity/account/verify-email", identityOrigin, fmt.Sprintf(`{"token":%q}`, bobVerifyToken))
	if verifyBobRes.StatusCode != http.StatusOK {
		t.Fatalf("Identity VerifyEmail(bob) status=%d body=%s", verifyBobRes.StatusCode, string(verifyBobRaw))
	}
	bobIdentityCookie := performIdentityAuthFlowLogin(t, identityOrigin, "bob@example.com", bobInitialPass, "")
	bobToken := exchangeEnvoyOIDCToken(t, identityOrigin, envoyCallbackURI, bobIdentityCookie)

	bobAccessRes, bobAccessRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", bobToken, "")
	assertErrorReason(t, bobAccessRes.StatusCode, bobAccessRaw, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	bobUsersRes, bobUsersRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/users", bobToken, "")
	assertErrorReason(t, bobUsersRes.StatusCode, bobUsersRaw, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// Case 2: CreateUser with omitted requirePasswordChange (defaults to UPDATE_PASSWORD) + SMTP failure -> HTTP 200 & verificationEmailSent = false!
	smtp.failDelivery.Store(true)
	charliePass := "CharlieSecretPass!2026"
	createCharlieRes, createCharlieRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/users", adminToken, fmt.Sprintf(
		`{"user":{"email":"charlie@example.com"},"password":%q}`,
		charliePass,
	))
	if createCharlieRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateUser(charlie with SMTP down) status=%d body=%s", createCharlieRes.StatusCode, string(createCharlieRaw))
	}
	createdCharlie := new(adminv1.CreateUserResponse)
	if err := protojson.Unmarshal(createCharlieRaw, createdCharlie); err != nil {
		t.Fatal(err)
	}
	if createdCharlie.GetVerificationEmailSent() {
		t.Fatal("expected verificationEmailSent == false when SMTP failed")
	}
	if !slices.Contains(createdCharlie.GetUser().GetRequiredActions(), identityv1.UserRequiredAction_USER_REQUIRED_ACTION_UPDATE_PASSWORD) {
		t.Fatalf("omitted requirePasswordChange did not default to UPDATE_PASSWORD: %v", createdCharlie.GetUser().GetRequiredActions())
	}
	charlieName := createdCharlie.GetUser().GetName()

	// Manual resend while SMTP is still failing -> 503 ADMIN_USER_ERROR_REASON_VERIFICATION_EMAIL_FAILED.
	resendFailRes, resendFailRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+charlieName+":sendVerificationEmail", adminToken, "{}")
	assertErrorReason(t, resendFailRes.StatusCode, resendFailRaw, http.StatusServiceUnavailable, "ADMIN_USER_ERROR_REASON_VERIFICATION_EMAIL_FAILED")

	// Restore SMTP and resend -> 200 OK.
	smtp.failDelivery.Store(false)
	msgBefore := smtp.messageCount()
	resendOKRes, resendOKRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+charlieName+":sendVerificationEmail", adminToken, "{}")
	if resendOKRes.StatusCode != http.StatusOK || smtp.messageCount() != msgBefore+1 {
		t.Fatalf("SendUserVerificationEmail status=%d body=%s", resendOKRes.StatusCode, string(resendOKRaw))
	}

	// Duplicate email CreateUser -> 409 ADMIN_USER_ERROR_REASON_USER_ALREADY_EXISTS and does NOT send email.
	msgBeforeDup := smtp.messageCount()
	dupRes, dupRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/users", adminToken, fmt.Sprintf(
		`{"user":{"email":"bob@example.com"},"password":%q}`, bobInitialPass,
	))
	assertErrorReason(t, dupRes.StatusCode, dupRaw, http.StatusConflict, "ADMIN_USER_ERROR_REASON_USER_ALREADY_EXISTS")
	if smtp.messageCount() != msgBeforeDup {
		t.Fatal("failed CreateUser unexpectedly triggered verification email")
	}

	// AC-B3: UpdateUser 7-field profile whitelist & readonly email enforcement.
	badMaskRes, badMaskRaw := doAdminJSON(t, http.MethodPatch, adminOrigin+"/v1/admin/"+bobName+"?updateMask=email", adminToken, `{"email":"hacked@example.com"}`)
	assertErrorReason(t, badMaskRes.StatusCode, badMaskRaw, http.StatusBadRequest, "INVALID_ARGUMENT")

	emptyMaskRes, emptyMaskRaw := doAdminJSON(t, http.MethodPatch, adminOrigin+"/v1/admin/"+bobName, adminToken, `{"profile":{"name":"NoMask"}}`)
	assertErrorReason(t, emptyMaskRes.StatusCode, emptyMaskRaw, http.StatusBadRequest, "INVALID_ARGUMENT")

	curBobRes, curBobRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	if curBobRes.StatusCode != http.StatusOK {
		t.Fatalf("GetUser(bob before update) status=%d", curBobRes.StatusCode)
	}
	currentBob := new(identityv1.User)
	if err := protojson.Unmarshal(curBobRaw, currentBob); err != nil {
		t.Fatal(err)
	}

	updRes, updRaw := doAdminJSON(
		t,
		http.MethodPatch,
		adminOrigin+"/v1/admin/"+bobName+"?updateMask=profile.name,profile.nickname,profile.locale",
		adminToken,
		fmt.Sprintf(`{"etag":%q,"email":"ignored@example.com","profile":{"name":"Robert Builder","nickname":"Bobby","locale":"zh-CN"}}`, currentBob.GetEtag()),
	)
	if updRes.StatusCode != http.StatusOK {
		t.Fatalf("UpdateUser status=%d body=%s", updRes.StatusCode, string(updRaw))
	}
	updatedBob := new(identityv1.User)
	if err := protojson.Unmarshal(updRaw, updatedBob); err != nil {
		t.Fatal(err)
	}
	if updatedBob.GetEmail() != "bob@example.com" || updatedBob.GetProfile().GetName() != "Robert Builder" || updatedBob.GetProfile().GetNickname() != "Bobby" || updatedBob.GetProfile().GetLocale() != "zh-CN" {
		t.Fatalf("unexpected updated Bob: %+v", updatedBob)
	}

	// AC-B3: RevokeUserSessions & SetUserPassword.
	revokeRes, _ := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":revokeSessions", adminToken, "{}")
	if revokeRes.StatusCode != http.StatusOK {
		t.Fatalf("RevokeUserSessions status=%d", revokeRes.StatusCode)
	}
	bobProfRevoked, _ := doJSON(t, http.MethodGet, identityOrigin+"/v1/identity/account/profile", identityOrigin, "", bobIdentityCookie)
	if bobProfRevoked.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected Bob Identity session to be 401 after RevokeUserSessions, got %d", bobProfRevoked.StatusCode)
	}

	bobResetPass := "BobResetPassword!2026"
	setPwdRes, setPwdRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":setPassword", adminToken, fmt.Sprintf(`{"newPassword":%q}`, bobResetPass))
	if setPwdRes.StatusCode != http.StatusOK {
		t.Fatalf("SetUserPassword status=%d body=%s", setPwdRes.StatusCode, string(setPwdRaw))
	}
	_ = performIdentityAuthFlowLogin(t, identityOrigin, "bob@example.com", bobResetPass, "")

	// AC-B5: Self-protection & Fellow-admin protection BEFORE calling Identity.
	adminResourceName := "users/" + adminUserID
	selfDisRes, selfDisRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+adminResourceName+":disable", adminToken, `{"etag":"any"}`)
	assertErrorReason(t, selfDisRes.StatusCode, selfDisRaw, http.StatusForbidden, "ADMIN_USER_ERROR_REASON_SELF_ACTION_FORBIDDEN")

	selfDelRes, selfDelRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+adminResourceName, adminToken, "")
	assertErrorReason(t, selfDelRes.StatusCode, selfDelRaw, http.StatusForbidden, "ADMIN_USER_ERROR_REASON_SELF_ACTION_FORBIDDEN")

	selfExpRes, selfExpRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+adminResourceName+":expunge", adminToken, "{}")
	assertErrorReason(t, selfExpRes.StatusCode, selfExpRaw, http.StatusForbidden, "ADMIN_USER_ERROR_REASON_SELF_ACTION_FORBIDDEN")

	// Forged operator metadata/headers cannot bypass self-protection (AC-B5).
	forgedSelfReq, _ := http.NewRequest(http.MethodDelete, adminOrigin+"/v1/admin/"+adminResourceName, nil)
	forgedSelfReq.Header.Set("Content-Type", "application/json")
	forgedSelfReq.Header.Set("Authorization", "Bearer "+adminToken)
	forgedSelfReq.Header.Set("X-User-Id", bobUserID)
	forgedSelfReq.Header.Set("X-Actor-Id", bobUserID)
	forgedSelfReq.Header.Set("Grpc-Metadata-X-User-Id", bobUserID)
	forgedSelfRes, err := http.DefaultClient.Do(forgedSelfReq)
	if err != nil {
		t.Fatal(err)
	}
	forgedSelfRaw, _ := io.ReadAll(forgedSelfRes.Body)
	_ = forgedSelfRes.Body.Close()
	assertErrorReason(t, forgedSelfRes.StatusCode, forgedSelfRaw, http.StatusForbidden, "ADMIN_USER_ERROR_REASON_SELF_ACTION_FORBIDDEN")
	// Grant Bob operator relation temporarily -> disabling/deleting/expunging Bob must return 403 TARGET_IS_ADMIN.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{{User: "user:" + bobUserID, Relation: "operator", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	peerDisRes, peerDisRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":disable", adminToken, fmt.Sprintf(`{"etag":%q}`, updatedBob.GetEtag()))
	assertErrorReason(t, peerDisRes.StatusCode, peerDisRaw, http.StatusForbidden, "ADMIN_USER_ERROR_REASON_TARGET_IS_ADMIN")

	peerDelRes, peerDelRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	assertErrorReason(t, peerDelRes.StatusCode, peerDelRaw, http.StatusForbidden, "ADMIN_USER_ERROR_REASON_TARGET_IS_ADMIN")

	// Remove Bob's operator tuple so normal user lifecycle operations can proceed on Bob.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{{User: "user:" + bobUserID, Relation: "operator", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}

	// AC-B3: DisableUser / EnableUser + ETag mismatch; also verify disabled user is denied on GetAccess!
	etagErrRes, etagErrRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":disable", adminToken, `{"etag":"stale-etag"}`)
	assertErrorReason(t, etagErrRes.StatusCode, etagErrRaw, http.StatusConflict, "ADMIN_USER_ERROR_REASON_ETAG_MISMATCH")

	getBobRes, getBobRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	if getBobRes.StatusCode != http.StatusOK {
		t.Fatalf("GetUser(bob) status=%d", getBobRes.StatusCode)
	}
	_ = protojson.Unmarshal(getBobRaw, updatedBob)

	disBobRes, disBobRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":disable", adminToken, fmt.Sprintf(`{"etag":%q,"reason":"security audit"}`, updatedBob.GetEtag()))
	if disBobRes.StatusCode != http.StatusOK {
		t.Fatalf("DisableUser(bob) status=%d body=%s", disBobRes.StatusCode, string(disBobRaw))
	}
	disabledBob := new(identityv1.User)
	_ = protojson.Unmarshal(disBobRaw, disabledBob)
	if disabledBob.GetStatus() != identityv1.UserStatus_USER_STATUS_DISABLED {
		t.Fatalf("DisableUser status = %v, want DISABLED", disabledBob.GetStatus())
	}

	enBobRes, enBobRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":enable", adminToken, fmt.Sprintf(`{"etag":%q}`, disabledBob.GetEtag()))
	if enBobRes.StatusCode != http.StatusOK {
		t.Fatalf("EnableUser(bob) status=%d body=%s", enBobRes.StatusCode, string(enBobRaw))
	}
	enabledBob := new(identityv1.User)
	_ = protojson.Unmarshal(enBobRaw, enabledBob)
	if enabledBob.GetStatus() != identityv1.UserStatus_USER_STATUS_ACTIVE {
		t.Fatalf("EnableUser status = %v, want ACTIVE", enabledBob.GetStatus())
	}

	// AC-B3 & AC-B6: Expunging active user fails with 409 INVALID_STATE; Soft-delete -> Trash query -> Undelete -> Soft-delete -> Expunge.
	expActiveRes, expActiveRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":expunge", adminToken, "{}")
	assertErrorReason(t, expActiveRes.StatusCode, expActiveRaw, http.StatusConflict, "ADMIN_USER_ERROR_REASON_INVALID_STATE")

	delBobRes, delBobRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	if delBobRes.StatusCode != http.StatusOK {
		t.Fatalf("DeleteUser(bob) status=%d body=%s", delBobRes.StatusCode, string(delBobRaw))
	}
	// Second soft-delete returns 404 USER_NOT_FOUND.
	delAgainRes, delAgainRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	assertErrorReason(t, delAgainRes.StatusCode, delAgainRaw, http.StatusNotFound, "ADMIN_USER_ERROR_REASON_USER_NOT_FOUND")

	// Default ListUsers hides Bob; Trash query (showDeleted=true & filter=delete_time != null) includes Bob.
	activeListRes, activeListRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/users?includeTotal=true", adminToken, "")
	if activeListRes.StatusCode != http.StatusOK {
		t.Fatalf("ListUsers status=%d", activeListRes.StatusCode)
	}
	activeList := new(adminv1.ListUsersResponse)
	_ = protojson.Unmarshal(activeListRaw, activeList)
	if activeList.TotalSize == nil || activeList.GetTotalSize() != 2 {
		t.Fatalf("ListUsers(includeTotal=true) totalSize = %v, want 2", activeList.TotalSize)
	}
	for _, u := range activeList.GetUsers() {
		if u.GetName() == bobName {
			t.Fatal("default ListUsers leaked soft-deleted Bob")
		}
	}

	trashURL := adminOrigin + "/v1/admin/users?showDeleted=true&filter=" + url.QueryEscape("delete_time != null")
	trashRes, trashRaw := doAdminJSON(t, http.MethodGet, trashURL, adminToken, "")
	if trashRes.StatusCode != http.StatusOK {
		t.Fatalf("ListUsers(trash) status=%d body=%s", trashRes.StatusCode, string(trashRaw))
	}
	trashList := new(adminv1.ListUsersResponse)
	_ = protojson.Unmarshal(trashRaw, trashList)
	if len(trashList.GetUsers()) != 1 || trashList.GetUsers()[0].GetName() != bobName {
		t.Fatalf("unexpected trash list: %+v", trashList.GetUsers())
	}

	// Undelete Bob, then soft-delete again for Expunge verification.
	undelRes, undelRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":undelete", adminToken, "{}")
	if undelRes.StatusCode != http.StatusOK {
		t.Fatalf("UndeleteUser(bob) status=%d body=%s", undelRes.StatusCode, string(undelRaw))
	}
	delBob2Res, _ := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	if delBob2Res.StatusCode != http.StatusOK {
		t.Fatalf("second lifecycle DeleteUser(bob) status=%d", delBob2Res.StatusCode)
	}

	// AC-B6: Operator without platform:default expunge_users permission (even with valid JWT + forged headers) gets 403 PERMISSION_DENIED.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{{User: "user:" + adminUserID, Relation: "super_admin", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	humanDeniedReq, _ := http.NewRequest(http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":expunge", strings.NewReader("{}"))
	humanDeniedReq.Header.Set("Content-Type", "application/json")
	humanDeniedReq.Header.Set("Authorization", "Bearer "+adminToken)
	humanDeniedReq.Header.Set("X-Permissions", "expunge_users")
	humanDeniedRes, err := http.DefaultClient.Do(humanDeniedReq)
	if err != nil {
		t.Fatal(err)
	}
	humanDeniedRaw, _ := io.ReadAll(humanDeniedRes.Body)
	_ = humanDeniedRes.Body.Close()
	assertErrorReason(t, humanDeniedRes.StatusCode, humanDeniedRaw, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{{User: "user:" + adminUserID, Relation: "super_admin", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}

	// AC-B6 & AC-B7: Remove service:admin service_expunge_users on platform:default -> Identity returns 403 PermissionDenied,
	// which Admin MUST translate to 503 DOWNSTREAM_UNAVAILABLE (never 401/403!) while keeping Admin access valid!
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{{User: "service:admin", Relation: "service_expunge_users", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	svcDeniedRes, svcDeniedRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":expunge", adminToken, "{}")
	assertErrorReason(t, svcDeniedRes.StatusCode, svcDeniedRaw, http.StatusServiceUnavailable, "ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE")

	// Admin access is STILL valid!
	sessAfterSvcDenied, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, "")
	if sessAfterSvcDenied.StatusCode != http.StatusOK {
		t.Fatalf("downstream 403 unexpectedly invalidated Admin access: status=%d", sessAfterSvcDenied.StatusCode)
	}

	// Restore service:admin service_expunge_users and verify ExpungeUser permanently deletes Bob!
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{{User: "service:admin", Relation: "service_expunge_users", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	expOKRes, expOKRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+bobName+":expunge", adminToken, "{}")
	if expOKRes.StatusCode != http.StatusOK {
		t.Fatalf("ExpungeUser(bob) status=%d body=%s", expOKRes.StatusCode, string(expOKRaw))
	}
	getExpungedRes, getExpungedRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/"+bobName, adminToken, "")
	assertErrorReason(t, getExpungedRes.StatusCode, getExpungedRaw, http.StatusNotFound, "ADMIN_USER_ERROR_REASON_USER_NOT_FOUND")

	// AC-8: OAuthClientService end-to-end orchestration (static protection, dynamic CRUD, secret rotation, 503 isolation).
	listCliRes, listCliRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/oauth-clients?includeTotal=true", adminToken, "")
	if listCliRes.StatusCode != http.StatusOK {
		t.Fatalf("ListOAuthClients status=%d body=%s", listCliRes.StatusCode, string(listCliRaw))
	}
	listClientsPayload := new(adminv1.ListOAuthClientsResponse)
	if err := protojson.Unmarshal(listCliRaw, listClientsPayload); err != nil {
		t.Fatal(err)
	}
	hasStaticAdmin := false
	for _, c := range listClientsPayload.GetClients() {
		if c.GetClientId() == "admin" && c.GetSource() == identityv1.ClientSource_CLIENT_SOURCE_STATIC {
			hasStaticAdmin = true
		}
	}
	if !hasStaticAdmin {
		t.Fatalf("expected static admin OAuthClient in ListOAuthClients: %+v", listClientsPayload.GetClients())
	}

	// Mutating a STATIC client returns 403 ADMIN_CLIENT_ERROR_REASON_STATIC_CLIENT_IMMUTABLE.
	staticDisRes, staticDisRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/oauthClients/admin:disable", adminToken, `{}`)
	assertErrorReason(t, staticDisRes.StatusCode, staticDisRaw, http.StatusForbidden, "ADMIN_CLIENT_ERROR_REASON_STATIC_CLIENT_IMMUTABLE")

	// Create a dynamic confidential Web OAuth client and receive one-time client_secret.
	createCliRes, createCliRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/oauth-clients", adminToken, `{
		"oauthClientId": "e2e-web-app",
		"initialSecretName": "初始生产密钥",
		"oauthClient": {
			"displayName": "E2E Web App",
			"applicationType": "APPLICATION_TYPE_WEB",
			"tokenEndpointAuthMethod": "TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC",
			"redirectUris": ["https://e2e.example.com/callback"],
			"allowedGrantTypes": ["authorization_code", "refresh_token"],
			"allowedScopes": ["openid", "profile", "email", "offline_access"],
			"trusted": false
		}
	}`)
	if createCliRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateOAuthClient status=%d body=%s", createCliRes.StatusCode, string(createCliRaw))
	}
	createdClientResp := new(adminv1.CreateOAuthClientResponse)
	if err := protojson.Unmarshal(createCliRaw, createdClientResp); err != nil {
		t.Fatal(err)
	}
	dynamicClientSecret := createdClientResp.GetClientSecret()
	dynamicClientName := createdClientResp.GetClient().GetName()
	if dynamicClientName != "oauthClients/e2e-web-app" || dynamicClientSecret == "" ||
		createdClientResp.GetClient().GetSource() != identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC ||
		len(createdClientResp.GetClient().GetSecrets()) != 1 {
		t.Fatalf("unexpected CreateOAuthClient response: %+v", createdClientResp)
	}
	initialSecretID := createdClientResp.GetClient().GetSecrets()[0].GetSecretId()

	// UpdateOAuthClient display_name with ETag optimistic concurrency.
	updCliRes, updCliRaw := doAdminJSON(
		t,
		http.MethodPatch,
		adminOrigin+"/v1/admin/"+dynamicClientName+"?updateMask=display_name",
		adminToken,
		fmt.Sprintf(`{"etag":%q,"displayName":"E2E Web App Renamed"}`, createdClientResp.GetClient().GetEtag()),
	)
	if updCliRes.StatusCode != http.StatusOK {
		t.Fatalf("UpdateOAuthClient status=%d body=%s", updCliRes.StatusCode, string(updCliRaw))
	}
	updatedClient := new(identityv1.OAuthClient)
	if err := protojson.Unmarshal(updCliRaw, updatedClient); err != nil || updatedClient.GetDisplayName() != "E2E Web App Renamed" {
		t.Fatalf("UpdateOAuthClient got=%+v err=%v", updatedClient, err)
	}

	// Zero-downtime secret rotation: add 2nd secret -> delete 1st secret -> deleting last active secret fails with 409 LAST_ACTIVE_SECRET.
	addSecRes, addSecRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+dynamicClientName+"/secrets", adminToken, `{"secretName":"轮换密钥"}`)
	if addSecRes.StatusCode != http.StatusOK {
		t.Fatalf("CreateOAuthClientSecret status=%d body=%s", addSecRes.StatusCode, string(addSecRaw))
	}
	createdSecResp := new(adminv1.CreateOAuthClientSecretResponse)
	if err := protojson.Unmarshal(addSecRaw, createdSecResp); err != nil {
		t.Fatal(err)
	}
	rotatedClientSecret := createdSecResp.GetSecretValue()
	rotatedSecretID := createdSecResp.GetSecret().GetSecretId()
	if rotatedClientSecret == "" || rotatedSecretID == "" {
		t.Fatalf("unexpected CreateOAuthClientSecret response: %+v", createdSecResp)
	}

	delOldSecRes, delOldSecRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+dynamicClientName+"/secrets/"+initialSecretID, adminToken, "")
	if delOldSecRes.StatusCode != http.StatusOK {
		t.Fatalf("DeleteOAuthClientSecret(old) status=%d body=%s", delOldSecRes.StatusCode, string(delOldSecRaw))
	}

	delLastSecRes, delLastSecRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+dynamicClientName+"/secrets/"+rotatedSecretID, adminToken, "")
	assertErrorReason(t, delLastSecRes.StatusCode, delLastSecRaw, http.StatusConflict, "ADMIN_CLIENT_ERROR_REASON_LAST_ACTIVE_SECRET")

	// Disable -> Enable -> Delete dynamic OAuth client.
	getCliRes, getCliRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/"+dynamicClientName, adminToken, "")
	if getCliRes.StatusCode != http.StatusOK {
		t.Fatalf("GetOAuthClient status=%d body=%s", getCliRes.StatusCode, string(getCliRaw))
	}
	fetchedClient := new(identityv1.OAuthClient)
	if err := protojson.Unmarshal(getCliRaw, fetchedClient); err != nil {
		t.Fatal(err)
	}

	disCliRes, disCliRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+dynamicClientName+":disable", adminToken, fmt.Sprintf(`{"etag":%q}`, fetchedClient.GetEtag()))
	if disCliRes.StatusCode != http.StatusOK {
		t.Fatalf("DisableOAuthClient status=%d body=%s", disCliRes.StatusCode, string(disCliRaw))
	}
	disabledClient := new(identityv1.OAuthClient)
	_ = protojson.Unmarshal(disCliRaw, disabledClient)
	if disabledClient.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
		t.Fatalf("DisableOAuthClient status = %v, want DISABLED", disabledClient.GetStatus())
	}

	enCliRes, enCliRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/"+dynamicClientName+":enable", adminToken, fmt.Sprintf(`{"etag":%q}`, disabledClient.GetEtag()))
	if enCliRes.StatusCode != http.StatusOK {
		t.Fatalf("EnableOAuthClient status=%d body=%s", enCliRes.StatusCode, string(enCliRaw))
	}
	enabledClient := new(identityv1.OAuthClient)
	_ = protojson.Unmarshal(enCliRaw, enabledClient)
	if enabledClient.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_ACTIVE {
		t.Fatalf("EnableOAuthClient status = %v, want ACTIVE", enabledClient.GetStatus())
	}

	// Removing service:admin service_manage_clients on platform:default translates downstream 403 to 503 DOWNSTREAM_UNAVAILABLE.
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Deletes: []fgaclient.ClientTupleKeyWithoutCondition{{User: "service:admin", Relation: "service_manage_clients", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}
	cliSvcDeniedRes, cliSvcDeniedRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/oauth-clients", adminToken, "")
	assertErrorReason(t, cliSvcDeniedRes.StatusCode, cliSvcDeniedRaw, http.StatusServiceUnavailable, "ADMIN_CLIENT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE")
	if _, err := fgaSDK.Write(t.Context()).Body(fgaclient.ClientWriteRequest{
		Writes: []fgaclient.ClientTupleKey{{User: "service:admin", Relation: "service_manage_clients", Object: "platform:default"}},
	}).Execute(); err != nil {
		t.Fatal(err)
	}

	delCliRes, delCliRaw := doAdminJSON(t, http.MethodDelete, adminOrigin+"/v1/admin/"+dynamicClientName, adminToken, "")
	if delCliRes.StatusCode != http.StatusOK {
		t.Fatalf("DeleteOAuthClient status=%d body=%s", delCliRes.StatusCode, string(delCliRaw))
	}
	getDelCliRes, getDelCliRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/"+dynamicClientName, adminToken, "")
	assertErrorReason(t, getDelCliRes.StatusCode, getDelCliRaw, http.StatusNotFound, "ADMIN_CLIENT_ERROR_REASON_NOT_FOUND")

	// AC-B7: Misconfigured service client_secret fails fast at startup Initialize AND isolates runtime calls to 503 (never 401/403)!
	badSecretVal := "wrong-client-secret-must-not-leak-32b"
	badSecretAdmin := buildAdminInstance(t, identityOrigin, identityGRPCAddr, badSecretVal, fgaURL, storeID, modelID, nil)
	if err := badSecretAdmin.init.Initialize(t.Context()); err == nil {
		t.Fatal("expected Initialize to fail fast with invalid Identity client_secret")
	}
	badCredRes, badCredRaw := doAdminJSON(t, http.MethodGet, badSecretAdmin.origin+"/v1/admin/users", adminToken, "")
	assertErrorReason(t, badCredRes.StatusCode, badCredRaw, http.StatusServiceUnavailable, "ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE")
	badAccessRes, badAccessRaw := doAdminJSON(t, http.MethodGet, badSecretAdmin.origin+"/v1/admin/access", adminToken, "")
	assertErrorReason(t, badAccessRes.StatusCode, badAccessRaw, http.StatusServiceUnavailable, "SECURITY_ERROR_REASON_UNAVAILABLE")

	// Healthy Admin instance still accepts the same human token!
	accessOnHealthy, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", adminToken, "")
	if accessOnHealthy.StatusCode != http.StatusOK {
		t.Fatalf("downstream token failure on bad instance affected healthy Admin access: status=%d", accessOnHealthy.StatusCode)
	}

	// Verify log redaction: neither user passwords nor client secrets appear in Admin logs!
	allLogs := adminApp.logs.String() + "\n" + badSecretAdmin.logs.String()
	for _, secret := range []string{
		oidcClientSecret,
		badSecretVal,
		bobInitialPass,
		bobResetPass,
		charliePass,
		dynamicClientSecret,
		rotatedClientSecret,
		adminToken,
	} {
		if strings.Contains(allLogs, secret) {
			t.Fatalf("sensitive credential %q leaked into Admin structured logs!", secret)
		}
	}
}
