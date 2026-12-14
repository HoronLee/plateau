package oidc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	jwtpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	identityconf "github.com/HoronLee/plateau/app/identity/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/identity/service/internal/data"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthaccesstoken"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthclientsecret"
	"github.com/HoronLee/plateau/security"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	corecrud "github.com/Servora-Kit/servora/crud"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	"github.com/alicebob/miniredis/v2"
	jwtlib "github.com/golang-jwt/jwt/v5"
	fgaclient "github.com/openfga/go-sdk/client"
	goredis "github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// sqliteOAuthClientRepo wraps data.OAuthClientRepo for in-memory SQLite protocol tests by avoiding Postgres-only FOR UPDATE locks on mutations while delegating Create/Get/List directly to the real Ent repository.
type sqliteOAuthClientRepo struct {
	base biz.OAuthClientRepo
	ent  *entmodel.Client
}

func (r *sqliteOAuthClientRepo) Create(ctx context.Context, res *identityv1.OAuthClient, sec *identityv1.OAuthClientSecret, hash string, now time.Time) (*identityv1.OAuthClient, error) {
	return r.base.Create(ctx, res, sec, hash, now)
}

func (r *sqliteOAuthClientRepo) Get(ctx context.Context, id string) (*identityv1.OAuthClient, error) {
	return r.base.Get(ctx, id)
}

func (r *sqliteOAuthClientRepo) List(ctx context.Context, q corecrud.ListQuery) (corecrud.ListResult[*identityv1.OAuthClient], error) {
	return r.base.List(ctx, q)
}

func (r *sqliteOAuthClientRepo) Update(ctx context.Context, id string, res *identityv1.OAuthClient, mask *fieldmaskpb.FieldMask, etag string, now time.Time) (*identityv1.OAuthClient, error) {
	cur, err := r.ent.OAuthClient.Get(ctx, id)
	if err != nil {
		return nil, biz.ErrNotFound
	}
	if cur.Etag != etag {
		return nil, biz.ErrMutationMiss
	}
	newEtag, _ := corecrud.NewUUIDv7()
	upd := r.ent.OAuthClient.UpdateOneID(id).SetEtag(newEtag).SetUpdateTime(now)
	for _, p := range mask.GetPaths() {
		if p == identityv1.OAuthClientFields.DisplayName.String() && res.DisplayName != nil {
			upd.SetDisplayName(res.GetDisplayName())
		}
	}
	if _, err := upd.Save(ctx); err != nil {
		return nil, err
	}
	return r.base.Get(ctx, id)
}

func (r *sqliteOAuthClientRepo) UpdateStatus(ctx context.Context, id, etag string, status identityv1.ClientStatus, now time.Time) (*identityv1.OAuthClient, error) {
	cur, err := r.ent.OAuthClient.Get(ctx, id)
	if err != nil {
		return nil, biz.ErrNotFound
	}
	if cur.Etag != etag {
		return nil, biz.ErrMutationMiss
	}
	st, err := biz.ClientStatusToStorage(status)
	if err != nil {
		return nil, err
	}
	newEtag, _ := corecrud.NewUUIDv7()
	if _, err := r.ent.OAuthClient.UpdateOneID(id).SetStatus(st).SetEtag(newEtag).SetUpdateTime(now).Save(ctx); err != nil {
		return nil, err
	}
	if st == biz.ClientStatusDisabled {
		if _, err := r.ent.OAuthAccessToken.Update().
			Where(oauthaccesstoken.ClientIDEQ(id), oauthaccesstoken.RevokedTimeIsNil()).
			SetRevokedTime(now).
			Save(ctx); err != nil {
			return nil, err
		}
	}
	return r.base.Get(ctx, id)
}

func (r *sqliteOAuthClientRepo) Delete(ctx context.Context, id, etag string, now time.Time) error {
	cur, err := r.ent.OAuthClient.Get(ctx, id)
	if err != nil {
		return biz.ErrNotFound
	}
	if cur.Etag != etag {
		return biz.ErrMutationMiss
	}
	if _, err := r.ent.OAuthAccessToken.Update().
		Where(oauthaccesstoken.ClientIDEQ(id), oauthaccesstoken.RevokedTimeIsNil()).
		SetRevokedTime(now).
		Save(ctx); err != nil {
		return err
	}
	if _, err := r.ent.OAuthClientSecret.Delete().Where(oauthclientsecret.ClientIDEQ(id)).Exec(ctx); err != nil {
		return err
	}
	return r.ent.OAuthClient.DeleteOneID(id).Exec(ctx)
}

func (r *sqliteOAuthClientRepo) CreateSecret(ctx context.Context, id string, sec *identityv1.OAuthClientSecret, hash string, now time.Time) (*identityv1.OAuthClientSecret, error) {
	saved, err := r.ent.OAuthClientSecret.Create().
		SetID(sec.GetSecretId()).
		SetClientID(id).
		SetName(sec.GetName()).
		SetSecretPrefix(sec.GetSecretPrefix()).
		SetSecretHash(hash).
		SetCreateTime(now).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return &identityv1.OAuthClientSecret{
		SecretId:     saved.ID,
		Name:         saved.Name,
		SecretPrefix: saved.SecretPrefix,
		CreateTime:   timestamppb.New(saved.CreateTime.UTC()),
	}, nil
}

func (r *sqliteOAuthClientRepo) DeleteSecret(ctx context.Context, id, secID string, now time.Time) error {
	cur, err := r.ent.OAuthClient.Get(ctx, id)
	if err != nil {
		return biz.ErrNotFound
	}
	secrets, err := r.ent.OAuthClientSecret.Query().Where(oauthclientsecret.ClientIDEQ(id)).All(ctx)
	if err != nil {
		return err
	}
	found := false
	targetActive := false
	remActive := 0
	for _, s := range secrets {
		act := s.ExpiresTime == nil || s.ExpiresTime.After(now)
		if s.ID == secID {
			found = true
			targetActive = act
			continue
		}
		if act {
			remActive++
		}
	}
	if !found {
		return biz.ErrNotFound
	}
	if cur.ActorType != string(security.ActorTypeServiceAccount) && ((targetActive && remActive < 1) || len(secrets) <= 1) {
		return biz.ErrLastActiveSecret
	}
	return r.ent.OAuthClientSecret.DeleteOneID(secID).Exec(ctx)
}

func TestServiceTokenProtocolAndClientReload(t *testing.T) {
	fixture := newProviderFixture(t)
	const secret = "service-secret-with-at-least-32-bytes"
	machine := &identityconf.OAuthClient{ClientId: proto.String("admin"), ClientSecret: proto.String(secret),
		AllowedGrantTypes: []string{"client_credentials"}, Audiences: []string{"identity", "service-b"}}
	fixture.config.Clients = append(fixture.config.Clients, machine)
	if err := fixture.bootstrap.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	requestToken := func(id, password string, values url.Values) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, testIssuer+"/oauth/token", strings.NewReader(values.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.SetBasicAuth(id, password)
		response := httptest.NewRecorder()
		fixture.provider.ServeHTTP(response, request)
		return response
	}
	values := url.Values{"grant_type": {"client_credentials"}}
	response := requestToken("admin", secret, values)
	if response.Code != http.StatusOK {
		t.Fatalf("machine token: %d %s", response.Code, response.Body.String())
	}
	var payload struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.AccessToken == "" || payload.RefreshToken != "" || payload.IDToken != "" || payload.TokenType != "Bearer" || payload.ExpiresIn > 300 || payload.ExpiresIn < 298 {
		t.Fatal("unexpected machine token response")
	}
	verifier, err := NewJWTVerifier(fixture.storage)
	if err != nil {
		t.Fatal(err)
	}
	authenticator, cleanup, err := identityauthn.NewServiceAuthenticator(fixture.config, verifier)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	claims := new(authnjwt.ServiceClaims)
	parsed, err := verifier.VerifySignature(t.Context(), payload.AccessToken, claims)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header["kid"] != fixture.storage.signingPrivate.id || parsed.Header["typ"] != "JWT" || claims.ClientID != "admin" || claims.Subject != "admin" || !slices.Equal([]string(claims.Audience), []string{"identity", "service-b"}) {
		t.Fatalf("machine claims=%+v header=%v", claims, parsed.Header)
	}
	stored := fixture.client.OAuthAccessToken.GetX(t.Context(), claims.ID)
	// The provider sets JWT iat after persistence, which can cross a second boundary.
	if ttl := stored.ExpiresTime.Sub(stored.IssuedTime); ttl != 5*time.Minute {
		t.Fatalf("machine TTL = %v, want 5m", ttl)
	}
	if claims.ExpiresAt == nil || claims.IssuedAt == nil || claims.ExpiresAt.Unix() != stored.ExpiresTime.Unix() ||
		claims.IssuedAt.Unix() < stored.IssuedTime.Unix() || !claims.IssuedAt.Before(claims.ExpiresAt.Time) {
		t.Fatalf("invalid machine JWT timestamps: iat=%v exp=%v, stored=%v..%v", claims.IssuedAt, claims.ExpiresAt, stored.IssuedTime, stored.ExpiresTime)
	}
	actor, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](t.Context(), authenticator, "Bearer "+payload.AccessToken)
	if err != nil || actor.ID != "admin" {
		t.Fatalf("service actor=%v error=%v", actor, err)
	}
	if stored.TokenSessionID != "" || string(stored.ActorType) != "service" {
		t.Fatal("machine token attached to a user session")
	}
	if count := fixture.client.OAuthTokenSession.Query().CountX(t.Context()); count != 0 {
		t.Fatal("machine grant created a user OAuth session")
	}
	assertOAuthError(t, requestToken("admin", "wrong", values), http.StatusUnauthorized, "invalid_client")
	assertOAuthError(t, requestToken(testClientID, testClientSecret, values), http.StatusBadRequest, "unauthorized_client")
	values.Set("resource", "attacker")
	values.Set("audience", "attacker")
	next := requestToken("admin", secret, values)
	if next.Code == http.StatusOK {
		var body struct {
			AccessToken string `json:"access_token"`
		}
		if err := json.Unmarshal(next.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		mapped := new(authnjwt.ServiceClaims)
		if _, err := verifier.VerifySignature(t.Context(), body.AccessToken, mapped); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal([]string(mapped.Audience), []string{"identity", "service-b"}) {
			t.Fatal("caller expanded token audience")
		}
	}
	machine.ClientSecret = proto.String("rotated-service-secret-with-at-least-32-bytes")
	if err := fixture.bootstrap.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertOAuthError(t, requestToken("admin", secret, url.Values{"grant_type": {"client_credentials"}}), http.StatusUnauthorized, "invalid_client")
	if got := requestToken("admin", machine.GetClientSecret(), url.Values{"grant_type": {"client_credentials"}}); got.Code != 200 {
		t.Fatalf("rotated secret rejected: %s", got.Body.String())
	}
	fixture.config.Clients = fixture.config.Clients[:1]
	if err := fixture.bootstrap.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertOAuthError(t, requestToken("admin", machine.GetClientSecret(), url.Values{"grant_type": {"client_credentials"}}), http.StatusUnauthorized, "invalid_client")
	if _, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](t.Context(), authenticator, "Bearer "+payload.AccessToken); err != nil {
		t.Fatalf("disabled client prematurely invalidated issued token: %v", err)
	}
	future := jwtlib.NewValidator(jwtlib.WithTimeFunc(func() time.Time { return claims.ExpiresAt.Add(time.Second) }), jwtlib.WithExpirationRequired())
	if err := future.Validate(claims); err == nil {
		t.Fatal("expired service token accepted")
	}
}

func TestServiceConfigValidation(t *testing.T) {
	valid := &identityconf.OAuthClient{ClientId: proto.String("service-a"), ClientSecret: proto.String("service-secret-with-at-least-32-bytes"), AllowedGrantTypes: []string{"client_credentials"}, Audiences: []string{"identity"}}
	if _, _, err := parseAndValidateConfiguredClient(valid, map[string]struct{}{}); err != nil {
		t.Fatal(err)
	}
	publicSPA := &identityconf.OAuthClient{
		ClientId:                proto.String("spa-client"),
		ApplicationType:         identityconf.ApplicationType_APPLICATION_TYPE_USER_AGENT,
		TokenEndpointAuthMethod: identityconf.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE,
		RedirectUris:            []string{"https://console.plateau.localhost/callback"},
		AllowedGrantTypes:       []string{"authorization_code"},
		AllowedScopes:           []string{"openid"},
	}
	if normalized, secret, err := parseAndValidateConfiguredClient(publicSPA, map[string]struct{}{}); err != nil || secret != "" ||
		normalized.GetApplicationType() != identityv1.ApplicationType_APPLICATION_TYPE_USER_AGENT ||
		normalized.GetTokenEndpointAuthMethod() != identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE {
		t.Fatalf("public SPA client parse = (%+v, %q, %v)", normalized, secret, err)
	}
	for _, mutate := range []func(*identityconf.OAuthClient){
		func(c *identityconf.OAuthClient) { c.AllowedGrantTypes = nil },
		func(c *identityconf.OAuthClient) { c.AllowedGrantTypes = []string{"password"} },
		func(c *identityconf.OAuthClient) { c.Audiences = nil },
		func(c *identityconf.OAuthClient) { c.Audiences = []string{" "} },
		func(c *identityconf.OAuthClient) { c.AllowedGrantTypes = []string{"refresh_token"} },
		func(c *identityconf.OAuthClient) { c.ApplicationType = identityconf.ApplicationType(99) },
		func(c *identityconf.OAuthClient) {
			c.TokenEndpointAuthMethod = identityconf.TokenEndpointAuthMethod(99)
		},
	} {
		c := proto.Clone(valid).(*identityconf.OAuthClient)
		mutate(c)
		if _, _, err := parseAndValidateConfiguredClient(c, map[string]struct{}{}); err == nil {
			t.Fatal("invalid machine configuration accepted")
		}
	}
	f := newProviderFixture(t)
	for _, ttl := range []time.Duration{0, -time.Second, 90 * time.Second} {
		config := proto.Clone(f.config).(*identityconf.OIDC)
		config.ServiceAccessTokenTtl = durationpb.New(ttl)
		storage, err := NewOIDCStorage(f.client, config, f.storage.tokens, f.storage.cimd)
		if ttl <= 0 && err == nil {
			t.Fatal("nonpositive token lifetime accepted")
		}
		if ttl > 0 && (err != nil || storage.serviceAccessTokenTTL != ttl) {
			t.Fatalf("explicit lifetime failed: %v", err)
		}
	}
}

func TestServiceClaimsAndOverlappingSigningKeys(t *testing.T) {
	f := newProviderFixture(t)
	verifier, err := NewJWTVerifier(f.storage)
	if err != nil {
		t.Fatal(err)
	}
	authenticator, cleanup, err := identityauthn.NewServiceAuthenticator(f.config, verifier)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	claims := func() jwtlib.MapClaims {
		return jwtlib.MapClaims{
			"iss": testIssuer, "sub": "admin", "client_id": "admin", "aud": "identity", "jti": "unique-token",
			"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(), "token_use": "access", "actor_type": "service",
		}
	}
	sign := func(key *signingKey, claims jwtlib.MapClaims) string {
		t.Helper()
		token := jwtlib.NewWithClaims(jwtlib.SigningMethodRS256, claims)
		token.Header["kid"] = key.id
		value, err := token.SignedString(key.key)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	oldToken := sign(f.storage.signingPrivate, claims())
	for _, mutate := range []func(jwtlib.MapClaims){
		func(c jwtlib.MapClaims) { c["actor_type"] = "human"; c["sub"] = f.userID },
		func(c jwtlib.MapClaims) { delete(c, "actor_type"); delete(c, "token_use") },
		func(c jwtlib.MapClaims) { c["token_use"] = "id" },
		func(c jwtlib.MapClaims) { c["sub"] = "different-service" },
		func(c jwtlib.MapClaims) { delete(c, "iat") },
		func(c jwtlib.MapClaims) { delete(c, "jti") },
	} {
		c := claims()
		mutate(c)
		if _, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](t.Context(), authenticator, "Bearer "+sign(f.storage.signingPrivate, c)); err == nil {
			t.Fatal("invalid service claims accepted")
		}
	}
	// A new mounted signing key creates a second public record; old tokens remain verifiable.
	config := testOIDCConfig(t)
	newStorage, err := NewOIDCStorage(f.client, config, f.storage.tokens, f.storage.cimd)
	if err != nil {
		t.Fatal(err)
	}
	initializer, err := NewOIDCInitializer(config, newStorage)
	if err != nil {
		t.Fatal(err)
	}
	if err := initializer.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	newToken := sign(newStorage.signingPrivate, claims())
	keys, err := newStorage.KeySet(t.Context())
	if err != nil || len(keys) != 2 {
		t.Fatalf("overlap key count=%d error=%v", len(keys), err)
	}
	for _, token := range []string{oldToken, newToken} {
		if _, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](t.Context(), authenticator, "Bearer "+token); err != nil {
			t.Fatalf("overlapping key rejected: %v", err)
		}
	}
	if _, err := f.client.OIDCSigningKey.UpdateOneID(f.storage.signingPrivate.id).SetRevokedTime(time.Now()).Save(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](t.Context(), authenticator, "Bearer "+oldToken); err == nil {
		t.Fatal("retired key accepted")
	}
}

func TestServiceAccountTokenIssuanceTenantAuthnAndRevocationLifecycle(t *testing.T) {
	ctx := t.Context()
	driver, err := entsql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared&_fk=1", t.Name()))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	entClient, cleanupDB, err := data.NewDBClient(driver)
	if err != nil {
		t.Fatalf("NewDBClient: %v", err)
	}
	t.Cleanup(cleanupDB)

	miniRedis := miniredis.RunT(t)
	redisClient := goredis.NewClient(&goredis.Options{Addr: miniRedis.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })

	const cloudAudience = "https://api.plateau.localhost"
	cfg := testOIDCConfig(t)
	cfg.AllowedResources = []string{cloudAudience}

	cimdResolver, err := NewCIMDResolver(cfg)
	if err != nil {
		t.Fatal(err)
	}
	dataStore, err := data.NewData(entClient, redisClient, &fgaclient.OpenFgaClient{}, cimdResolver, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	userRepo, err := data.NewUserRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	sessionRepo, err := data.NewSessionRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	oauthRepo, err := data.NewOAuthRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	baseClientRepo, err := data.NewOAuthClientRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	clientUC, err := biz.NewOAuthClientUsecase(&sqliteOAuthClientRepo{base: baseClientRepo, ent: entClient})
	if err != nil {
		t.Fatal(err)
	}
	sessionUC, err := biz.NewSessionUsecase(userRepo, sessionRepo)
	if err != nil {
		t.Fatal(err)
	}

	manager := scs.New()
	manager.Store = memstore.New()
	storage, err := NewOIDCStorage(entClient, cfg, oauthRepo, cimdResolver)
	if err != nil {
		t.Fatal(err)
	}
	initializer, err := NewOIDCInitializer(cfg, storage)
	if err != nil {
		t.Fatal(err)
	}
	if err := initializer.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	provider, err := NewProvider(cfg, storage, sessionUC, manager)
	if err != nil {
		t.Fatal(err)
	}

	plan := corecrud.MustBuildResourcePlan[*identityv1.OAuthClient](identityv1.OAuthClientCRUDDescriptor())
	const saSubjectID = "01912345-6789-7abc-8def-0123456789ab"
	const saClientID = "sa_" + saSubjectID

	// 1. Register ServiceAccount with skip_initial_secret = true -> 0 keys, /oauth/token cannot exchange yet.
	prepSA, err := plan.PrepareCreate(&identityv1.OAuthClient{
		DisplayName:             new("CI Pipeline SA"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{biz.GrantTypeClientCredentials},
		Audiences:               []string{cloudAudience},
		ActorType:               identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
		SubjectId:               new(saSubjectID),
	})
	if err != nil {
		t.Fatal(err)
	}
	saClient, initSecret, err := clientUC.RegisterOAuthClient(ctx, saClientID, prepSA, "", true)
	if err != nil || initSecret != "" || len(saClient.GetSecrets()) != 0 {
		t.Fatalf("RegisterOAuthClient(SA) = (%+v, %q, %v)", saClient, initSecret, err)
	}
	saName := identityv1.NewOAuthClientName(saClientID)

	requestClientCredentials := func(cid, secret string) *httptest.ResponseRecorder {
		form := url.Values{"grant_type": {"client_credentials"}}
		req := httptest.NewRequest(http.MethodPost, testIssuer+"/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(cid, secret)
		rec := httptest.NewRecorder()
		provider.ServeHTTP(rec, req)
		return rec
	}
	exchangeClientCredentials := func(cid, secret string) string {
		t.Helper()
		rec := requestClientCredentials(cid, secret)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /oauth/token failed: %d %s", cid, rec.Code, rec.Body.String())
		}
		var out tokenResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode client_credentials response: %v", err)
		}
		if out.AccessToken == "" || out.RefreshToken != "" || out.IDToken != "" {
			t.Fatalf("unexpected client_credentials response: %+v", out)
		}
		return out.AccessToken
	}
	introspect := func(cid, secret, tok string) introspectionResponse {
		t.Helper()
		form := url.Values{"token": {tok}, "token_type_hint": {"access_token"}}
		req := httptest.NewRequest(http.MethodPost, testIssuer+"/oauth/introspect", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(cid, secret)
		rec := httptest.NewRecorder()
		provider.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("introspect status = %d body = %s", rec.Code, rec.Body.String())
		}
		var out introspectionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Issue key 1 and exchange token.
	key1Meta, key1Secret, err := clientUC.CreateOAuthClientSecret(ctx, saName, "Key 1", nil)
	if err != nil {
		t.Fatal(err)
	}
	accessToken1 := exchangeClientCredentials(saClientID, key1Secret)

	// Verify JWT claims: actor_type=="service_account", sub==saSubjectID, client_id=="sa_<sa_id>", aud==[cloudAudience].
	verifier, err := NewJWTVerifier(storage)
	if err != nil {
		t.Fatal(err)
	}
	decodedClaims := new(authnjwt.TenantClaims)
	if _, err := verifier.VerifySignature(ctx, accessToken1, decodedClaims); err != nil {
		t.Fatalf("VerifySignature(SA token): %v", err)
	}
	if decodedClaims.ActorType != security.ActorTypeServiceAccount ||
		decodedClaims.Subject != saSubjectID ||
		decodedClaims.ClientID != saClientID ||
		decodedClaims.TokenUse != "access" ||
		!slices.Equal([]string(decodedClaims.Audience), []string{cloudAudience}) {
		t.Fatalf("unexpected SA JWT claims: %+v", decodedClaims)
	}

	// AuthenticateFor[TenantClaims] succeeds; AuthenticateFor[ServiceClaims] rejects SA token!
	cloudAuthn, closeCloudAuthn, err := authnjwt.New(ctx, &jwtpb.JwtAuthnConfig{
		Issuer:   testIssuer,
		Audience: cloudAudience,
	}, authnjwt.WithVerifier(verifier))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeCloudAuthn)

	tenantActor, err := authnjwt.AuthenticateFor[authnjwt.TenantClaims](ctx, cloudAuthn, "Bearer "+accessToken1)
	if err != nil || tenantActor != (security.Actor{Type: security.ActorTypeServiceAccount, ID: saSubjectID}) {
		t.Fatalf("AuthenticateFor[TenantClaims](SA) = (%+v, %v)", tenantActor, err)
	}
	if _, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](ctx, cloudAuthn, "Bearer "+accessToken1); err == nil {
		t.Fatal("AuthenticateFor[ServiceClaims] accepted a service_account token")
	}

	// Conversely, a regular SERVICE token is rejected by AuthenticateFor[TenantClaims]!
	prepRegularSvc, err := plan.PrepareCreate(&identityv1.OAuthClient{
		DisplayName:             new("Internal Service"),
		ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
		TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC.Enum(),
		AllowedGrantTypes:       []string{biz.GrantTypeClientCredentials},
		Audiences:               []string{cloudAudience},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, regSvcSecret, err := clientUC.RegisterOAuthClient(ctx, "internal-svc", prepRegularSvc, "", false)
	if err != nil {
		t.Fatal(err)
	}
	regSvcToken := exchangeClientCredentials("internal-svc", regSvcSecret)
	if _, err := authnjwt.AuthenticateFor[authnjwt.TenantClaims](ctx, cloudAuthn, "Bearer "+regSvcToken); err == nil {
		t.Fatal("AuthenticateFor[TenantClaims] accepted an internal service token")
	}
	svcActor, err := authnjwt.AuthenticateFor[authnjwt.ServiceClaims](ctx, cloudAuthn, "Bearer "+regSvcToken)
	if err != nil || svcActor != (security.Actor{Type: security.ActorTypeService, ID: "internal-svc"}) {
		t.Fatalf("AuthenticateFor[ServiceClaims](service) = (%+v, %v)", svcActor, err)
	}

	// Persisted row in oauth_access_tokens stores actor_type="service_account", subject=saSubjectID, client_id=saClientID.
	storedRow := entClient.OAuthAccessToken.GetX(ctx, decodedClaims.ID)
	if string(storedRow.ActorType) != "service_account" || storedRow.Subject != saSubjectID || storedRow.ClientID != saClientID {
		t.Fatalf("persisted OAuthAccessToken = %+v", storedRow)
	}

	// /oauth/introspect reports active: true with sub=saSubjectID and client_id=saClientID.
	intro1 := introspect(saClientID, key1Secret, accessToken1)
	if !intro1.Active || intro1.Subject != saSubjectID || intro1.ClientID != saClientID {
		t.Fatalf("introspect(active SA token) = %+v", intro1)
	}

	// /userinfo rejects service_account token.
	uiReq := httptest.NewRequest(http.MethodGet, testIssuer+"/userinfo", nil)
	uiReq.Header.Set("Authorization", "Bearer "+accessToken1)
	uiRec := httptest.NewRecorder()
	provider.ServeHTTP(uiRec, uiReq)
	if uiRec.Code == http.StatusOK {
		t.Fatalf("/userinfo unexpectedly accepted service_account token: %s", uiRec.Body.String())
	}

	// DisableOAuthClient -> immediately blocks /oauth/token and marks /oauth/introspect active=false!
	disabledSA, err := clientUC.DisableOAuthClient(ctx, saName, "")
	if err != nil {
		t.Fatal(err)
	}
	assertOAuthError(t, requestClientCredentials(saClientID, key1Secret), http.StatusUnauthorized, "invalid_client")
	// Re-check activeAccessToken directly as well since introspect endpoint itself requires active client auth:
	if _, err := storage.activeAccessToken(ctx, decodedClaims.ID, saSubjectID); !isStorageNotFound(err) {
		t.Fatalf("activeAccessToken after DisableOAuthClient = %v, want storageNotFoundError", err)
	}

	// EnableOAuthClient -> restores /oauth/token issuance, while previously revoked token stays inactive in /oauth/introspect!
	if _, err := clientUC.EnableOAuthClient(ctx, saName, disabledSA.GetEtag()); err != nil {
		t.Fatal(err)
	}
	if introRevoked := introspect(saClientID, key1Secret, accessToken1); introRevoked.Active {
		t.Fatalf("revoked token became active again after EnableOAuthClient: %+v", introRevoked)
	}
	accessToken2 := exchangeClientCredentials(saClientID, key1Secret)
	if intro2 := introspect(saClientID, key1Secret, accessToken2); !intro2.Active || intro2.Subject != saSubjectID {
		t.Fatalf("introspect(new SA token after Enable) = %+v", intro2)
	}

	// Delete key1 down to 0 secrets -> /oauth/token immediately fails with invalid_client; create key2 -> works again.
	if err := clientUC.DeleteOAuthClientSecret(ctx, saName, key1Meta.GetSecretId()); err != nil {
		t.Fatalf("DeleteOAuthClientSecret(SA down to 0) = %v", err)
	}
	assertOAuthError(t, requestClientCredentials(saClientID, key1Secret), http.StatusUnauthorized, "invalid_client")
	_, key2Secret, err := clientUC.CreateOAuthClientSecret(ctx, saName, "Key 2", nil)
	if err != nil {
		t.Fatal(err)
	}
	accessToken3 := exchangeClientCredentials(saClientID, key2Secret)
	claims3 := new(authnjwt.TenantClaims)
	if _, err := verifier.VerifySignature(ctx, accessToken3, claims3); err != nil {
		t.Fatal(err)
	}

	// DeleteOAuthClient -> permanently removes credentials and revokes active tokens immediately.
	if err := clientUC.DeleteOAuthClient(ctx, saName, ""); err != nil {
		t.Fatal(err)
	}
	assertOAuthError(t, requestClientCredentials(saClientID, key2Secret), http.StatusUnauthorized, "invalid_client")
	if _, err := storage.activeAccessToken(ctx, claims3.ID, saSubjectID); !isStorageNotFound(err) {
		t.Fatalf("activeAccessToken after DeleteOAuthClient = %v, want storageNotFoundError", err)
	}
}
