package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	cappb "github.com/HoronLee/plateau/api/gen/go/plateau/security/cap/v1"
	sessionpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/session/v1"
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/identity/service/internal/data"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/idp"
	"github.com/HoronLee/plateau/app/identity/service/internal/oidc"
	"github.com/HoronLee/plateau/app/identity/service/internal/service"
	"github.com/HoronLee/plateau/security/authz/openfga"
	"github.com/HoronLee/plateau/security/cap"
	"github.com/HoronLee/plateau/security/password"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	dbv1 "github.com/Servora-Kit/servora/api/go/servora/infra/db/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	"github.com/alexedwards/scs/v2"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	fgaclient "github.com/openfga/go-sdk/client"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

const testPassword = "correct horse battery staple"
const serviceSecret = "integration-service-secret-at-least-32-bytes"

type serverFixture struct {
	db          *sql.DB
	ent         *entmodel.Client
	manager     *scs.SessionManager
	users       biz.UserRepo
	logins      biz.SessionRepo
	resets      biz.PasswordResetTokenRepo
	idpUC       *biz.IdentityProviderUsecase
	user        *identityv1.User
	http        *khttp.Server
	grpc        *kgrpc.Server
	web         *httptest.Server
	fga         *fgaclient.OpenFgaClient
	oidc        *oidc.OIDCStorage
	config      *identityconf.OIDC
	initializer *oidc.OIDCInitializer
	redis       *redis.Client
	capPrefix   string
	mailer      *testMailer
	auditor     *recordingAuditor
}

// The tests borrow Plateau Compose services and own only their schema/store.
func newServerFixture(t *testing.T) *serverFixture {
	t.Helper()
	return newServerFixtureWithIdpOptions(t)
}

func newServerFixtureWithIdpOptions(t *testing.T, idpOpts ...idp.Option) *serverFixture {
	t.Helper()
	dsn := os.Getenv("IDENTITY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("IDENTITY_TEST_POSTGRES_DSN is required")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dbConfig := &dbv1.Database{Driver: "pgx", Source: dsn}
	admin, closeAdmin, err := data.NewSQLDB(dbConfig)
	check(t, err)
	schema := "server_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.ExecContext(t.Context(), "CREATE SCHEMA "+schema)
	check(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
		check(t, err)
		closeAdmin()
	})
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	dbConfig.Source += separator + "search_path=" + schema
	db, closeDB, err := data.NewSQLDB(dbConfig)
	check(t, err)
	t.Cleanup(closeDB)
	driver, err := data.NewEntDriver(dbConfig, db)
	check(t, err)
	client, closeEnt, err := data.NewDBClient(driver)
	check(t, err)
	t.Cleanup(closeEnt)
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:6379", Password: "redis"})
	t.Cleanup(func() { _ = rdb.Close() })
	check(t, rdb.Ping(t.Context()).Err())
	fgaURL := os.Getenv("IDENTITY_TEST_FGA_URL")
	if fgaURL == "" {
		t.Skip("IDENTITY_TEST_FGA_URL is required")
	}
	fga, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{ApiUrl: fgaURL, StoreId: os.Getenv("IDENTITY_TEST_FGA_STORE_ID"), AuthorizationModelId: os.Getenv("IDENTITY_TEST_FGA_MODEL_ID")})
	check(t, err)
	web := httptest.NewUnstartedServer(nil)
	t.Cleanup(web.Close)
	publicOrigin := "http://" + web.Listener.Addr().String()
	app := &bootstrapv1.App{ExternalUrl: publicOrigin}
	identityCfg := &identityconf.Identity{}
	config := newProtocolConfig(t, publicOrigin)
	cimdResolver, err := oidc.NewCIMDResolver(config)
	check(t, err)
	d, err := data.NewData(client, rdb, fga, cimdResolver, logger)
	check(t, err)
	users, err := data.NewUserRepository(d)
	check(t, err)
	passwords, err := data.NewCredentialRepository(d)
	check(t, err)
	logins, err := data.NewSessionRepository(d)
	check(t, err)
	resets, err := data.NewPasswordResetTokenRepository(d)
	check(t, err)
	verification, err := data.NewVerificationTokenRepo(d)
	check(t, err)
	tokens, err := data.NewOAuthRepository(d)
	check(t, err)
	oauthClients, err := data.NewOAuthClientRepository(d)
	check(t, err)
	consents, err := data.NewOAuthConsentRepository(d)
	check(t, err)
	fedRepo, err := data.NewFederatedIdentityRepository(d)
	check(t, err)
	sessions, err := biz.NewSessionUsecase(users, logins)
	check(t, err)
	authFlows, err := data.NewAuthFlowRepository(d)
	check(t, err)
	manager, closeSession, err := data.NewHTTPSessionManager(&sessionpb.Session{Lifetime: durationpb.New(24 * time.Hour), IdleTimeout: durationpb.New(time.Hour), Cookie: &sessionpb.Cookie{Name: proto.String("__Host-identity_session")}}, db, client)
	check(t, err)
	t.Cleanup(closeSession)
	captcha, err := cap.New(&cappb.CAP{SigningSecret: proto.String("test-cap-signing-secret-at-least-32-bytes"), RedisKeyPrefix: proto.String(schema + ":")}, rdb)
	check(t, err)
	idpRepo, err := data.NewIdentityProviderRepository(d, app)
	check(t, err)
	secretAEAD, err := biz.NewSecretAEAD(config)
	check(t, err)
	idpUC, err := biz.NewIdentityProviderUsecase(idpRepo, secretAEAD, app)
	check(t, err)
	mailer := &testMailer{}
	accountUC, err := biz.NewAccountUsecase(identityCfg, users, passwords, verification, resets, consents, fedRepo, captcha, mailer, app)
	check(t, err)
	userUC, err := biz.NewUserUsecase(accountUC, users, passwords, logins)
	check(t, err)
	oauthClientUC, err := biz.NewOAuthClientUsecase(oauthClients)
	check(t, err)
	sessionService, err := service.NewSessionService(sessions, manager)
	check(t, err)
	accountService, err := service.NewAccountService(accountUC, manager)
	check(t, err)
	userService, err := service.NewUserService(userUC)
	check(t, err)
	oauthClientService, err := service.NewOAuthClientService(oauthClientUC)
	check(t, err)
	idpService, err := service.NewIdentityProviderService(idpUC)
	check(t, err)
	sessionAuthn, err := identityauthn.NewSessionAuthenticator(sessions, manager)
	check(t, err)
	authorizer, err := openfga.NewDefault(fga)
	check(t, err)
	authentication, err := biz.NewAuthenticationUsecase(identityCfg, config, users, passwords, sessions, authFlows, consents, idpRepo, fedRepo)
	check(t, err)
	authnService, err := service.NewAuthnService(authentication, manager)
	check(t, err)
	idpRegistry, err := idp.NewRegistry(idpUC, idpOpts...)
	check(t, err)
	idpHandshake, err := idp.NewHandshakeManager(identityCfg, config, app)
	check(t, err)
	idpHandler, err := idp.NewHandler(idpRegistry, idpHandshake, authentication, accountUC, sessions, manager)
	check(t, err)
	storage, err := oidc.NewOIDCStorage(client, config, tokens, cimdResolver)
	check(t, err)
	initializer, err := oidc.NewOIDCInitializer(config, storage)
	check(t, err)
	check(t, initializer.Initialize(t.Context()))
	provider, err := oidc.NewProvider(config, storage, sessions, manager)
	check(t, err)
	verifier, err := oidc.NewJWTVerifier(storage)
	check(t, err)
	serviceAuthn, closeAuthn, err := identityauthn.NewServiceAuthenticator(config, verifier)
	check(t, err)
	t.Cleanup(closeAuthn)
	serverConfig := &serverv1.Server{Http: &serverv1.Server_HTTP{Listen: &serverv1.Server_Listen{Timeout: durationpb.New(15 * time.Second)}}, Grpc: &serverv1.Server_GRPC{Listen: &serverv1.Server_Listen{Timeout: durationpb.New(15 * time.Second)}}}
	auditor := &recordingAuditor{}
	httpServer, err := NewHTTPServer(serverConfig, nil, app, nil, captcha, provider, idpHandler, manager, sessionAuthn, auditor, authorizer, authnService, sessionService, accountService, logger)
	check(t, err)
	web.Config.Handler = httpServer
	web.Start()
	grpcServer, err := NewGRPCServer(serverConfig, nil, nil, serviceAuthn, auditor, authorizer, userService, oauthClientService, idpService, logger)
	check(t, err)
	email := "alice@example.com"
	hash, err := password.Hash(testPassword)
	check(t, err)
	person, err := users.Create(t.Context(), &identityv1.User{UserId: uuid.NewString(), Email: &email}, hash, email)
	check(t, err)
	verifyTokenHash := biz.HashOpaqueSecret("fixture-verify-" + person.GetUserId())
	check(t, verification.Create(t.Context(), person.GetUserId(), "", verifyTokenHash, time.Now().Add(time.Hour)))
	_, err = verification.ConsumeAndActivate(t.Context(), verifyTokenHash, time.Now())
	check(t, err)
	person, err = users.Get(t.Context(), person.GetUserId())
	check(t, err)
	return &serverFixture{db: db, ent: client, manager: manager, users: users, logins: logins, resets: resets, idpUC: idpUC, user: person, http: httpServer, grpc: grpcServer, web: web, fga: fga, oidc: storage, config: config, initializer: initializer, redis: rdb, capPrefix: schema + ":", mailer: mailer, auditor: auditor}
}

func newProtocolConfig(t *testing.T, issuer string) *identityconf.OIDC {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	check(t, err)
	dir := t.TempDir()
	signing := filepath.Join(dir, "signing.pem")
	check(t, os.WriteFile(signing, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0600))
	crypto := filepath.Join(dir, "crypto.key")
	value := make([]byte, 32)
	_, err = rand.Read(value)
	check(t, err)
	check(t, os.WriteFile(crypto, value, 0600))
	return &identityconf.OIDC{Issuer: proto.String(issuer), SigningKeyPath: proto.String(signing), CryptoKeyPath: proto.String(crypto), Clients: []*identityconf.OAuthClient{{ClientId: proto.String("admin"), ClientSecret: proto.String(serviceSecret), AllowedGrantTypes: []string{"client_credentials"}, Audiences: []string{"identity"}}}}
}

type testMailer struct{ verification, reset []string }

func (m *testMailer) SendVerification(_ context.Context, _, link string, _ int) error {
	m.verification = append(m.verification, link)
	return nil
}
func (m *testMailer) SendPasswordReset(_ context.Context, _, link string, _ int) error {
	m.reset = append(m.reset, link)
	return nil
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *serverFixture) request(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, f.web.URL+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.http.ServeHTTP(w, r)
	return w
}

func (f *serverFixture) sessionCookie(w *httptest.ResponseRecorder, fallback *http.Cookie) *http.Cookie {
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == f.manager.Cookie.Name {
			return cookie
		}
	}
	return fallback
}

func (f *serverFixture) createFlow(t *testing.T, oidcRequestID string, previous *http.Cookie) (string, *http.Cookie) {
	t.Helper()
	body := "{}"
	if oidcRequestID != "" {
		body = `{"oidcRequestId":"` + oidcRequestID + `"}`
	}
	w := f.request("POST", "/v1/identity/authn/flows", body, previous)
	if w.Code != http.StatusOK {
		t.Fatalf("CreateAuthFlow status=%d body=%s", w.Code, w.Body)
	}
	var payload struct {
		Flow struct {
			FlowID string `json:"flowId"`
		} `json:"flow"`
	}
	check(t, json.Unmarshal(w.Body.Bytes(), &payload))
	cookie := f.sessionCookie(w, previous)
	if payload.Flow.FlowID == "" || cookie == nil {
		t.Fatalf("CreateAuthFlow missing flowId or cookie: body=%s cookies=%v", w.Body, w.Result().Cookies())
	}
	return payload.Flow.FlowID, cookie
}

func (f *serverFixture) loginEmail(t *testing.T, email, password string, previous *http.Cookie) *http.Cookie {
	t.Helper()
	flowID, ownerCookie := f.createFlow(t, "", previous)
	w := f.request("POST", "/v1/identity/authn/flows/"+flowID+":submitPassword", `{"email":"`+email+`","password":"`+password+`"}`, ownerCookie)
	if w.Code != http.StatusOK {
		t.Fatalf("SubmitPassword status=%d body=%s", w.Code, w.Body)
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == f.manager.Cookie.Name {
			if ownerCookie != nil && cookie.Value == ownerCookie.Value {
				t.Fatal("SubmitPassword completed without rotating SCS session token")
			}
			return cookie
		}
	}
	t.Fatal("SubmitPassword did not deliver rotated session cookie")
	return nil
}

func (f *serverFixture) login(t *testing.T, password string, previous *http.Cookie) *http.Cookie {
	t.Helper()
	return f.loginEmail(t, "alice@example.com", password, previous)
}

var _ = identityv1.AuthFlowState_AUTH_FLOW_STATE_COMPLETED

type recordingAuditor struct {
	mu     sync.Mutex
	events []cloudevents.Event
}

func (r *recordingAuditor) Emit(_ context.Context, event cloudevents.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event.Clone())
	return nil
}

func (r *recordingAuditor) snapshot() []cloudevents.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]cloudevents.Event, len(r.events))
	for i, ev := range r.events {
		out[i] = ev.Clone()
	}
	return out
}
