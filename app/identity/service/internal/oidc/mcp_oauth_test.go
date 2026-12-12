package oidc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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
	jwtpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	identityauthn "github.com/HoronLee/plateau/app/identity/service/internal/authn"
	"github.com/HoronLee/plateau/app/identity/service/internal/biz"
	"github.com/HoronLee/plateau/app/identity/service/internal/data"
	entmodel "github.com/HoronLee/plateau/app/identity/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthauthorizationcode"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthconsent"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oauthtokensession"
	"github.com/HoronLee/plateau/app/identity/service/internal/data/ent/oidcauthorizationrequest"
	"github.com/HoronLee/plateau/security"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	corecrud "github.com/Servora-Kit/servora/crud"
	httpsession "github.com/Servora-Kit/servora/security/session"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	"github.com/alicebob/miniredis/v2"
	_ "github.com/mattn/go-sqlite3"
	fgaclient "github.com/openfga/go-sdk/client"
	goredis "github.com/redis/go-redis/v9"
	oidcprotocol "github.com/zitadel/oidc/v3/pkg/oidc"
)

// sqliteOAuthRepo implements biz.OAuthRepo on in-memory SQLite (without Postgres-only LevelReadCommitted / FOR UPDATE)
// so OIDCStorage + Provider protocol tests always run in CI without requiring IDENTITY_TEST_POSTGRES_DSN.
type sqliteOAuthRepo struct {
	ent *entmodel.Client
}

func (r *sqliteOAuthRepo) CompleteAuthorizationRequest(ctx context.Context, requestID, userID, loginID, ownerHash string, now time.Time) (bool, error) {
	req, err := r.ent.OIDCAuthorizationRequest.Get(ctx, requestID)
	if err != nil || req.Done || !req.ExpiresTime.After(now) {
		return false, biz.ErrOAuthGrantInvalid
	}
	login, err := r.ent.LoginSession.Get(ctx, loginID)
	if err != nil || login.UserID != userID || login.RevokedTime != nil {
		return false, biz.ErrOAuthGrantInvalid
	}
	consentExists, err := r.ent.OAuthConsent.Query().
		Where(oauthconsent.UserIDEQ(userID), oauthconsent.ClientIDEQ(req.ClientID)).
		Exist(ctx)
	if err != nil {
		return false, err
	}
	if !consentExists && !req.ConsentApproved {
		_, err = r.ent.OIDCAuthorizationRequest.UpdateOneID(requestID).SetConsentOwnerHash(ownerHash).Save(ctx)
		return true, err
	}
	_, err = r.ent.OIDCAuthorizationRequest.UpdateOneID(requestID).
		SetSubject(userID).
		SetLoginSessionID(loginID).
		SetAuthTime(login.CreateTime.UTC()).
		SetAmr(slices.Clone(login.Amr)).
		SetDone(true).
		Save(ctx)
	return false, err
}

func (r *sqliteOAuthRepo) SaveAuthorizationCode(ctx context.Context, requestID, codeID, codeHash string, _, expires time.Time) error {
	req, err := r.ent.OIDCAuthorizationRequest.Get(ctx, requestID)
	if err != nil || !req.Done || req.Subject == nil {
		return biz.ErrOAuthGrantInvalid
	}
	_, err = r.ent.OAuthAuthorizationCode.Create().
		SetID(codeID).
		SetAuthorizationRequestID(req.ID).
		SetCodeHash(codeHash).
		SetClientID(req.ClientID).
		SetSubject(*req.Subject).
		SetRedirectURI(req.RedirectURI).
		SetScopes(slices.Clone(req.Scopes)).
		SetPkceChallenge(req.PkceChallenge).
		SetPkceChallengeMethod(req.PkceChallengeMethod).
		SetExpiresTime(expires).
		Save(ctx)
	return err
}

func (r *sqliteOAuthRepo) Issue(ctx context.Context, grant biz.OAuthGrant, issue biz.OAuthTokenIssue) error {
	sessionID := grant.TokenSessionID
	familyID := "fam-" + issue.AccessID
	parentID := ""
	if sessionID != "" {
		session, err := r.ent.OAuthTokenSession.Get(ctx, sessionID)
		if err != nil || session.RevokedTime != nil {
			return biz.ErrOAuthGrantInvalid
		}
		familyID = session.RefreshFamilyID
		parentID = grant.RefreshTokenID
		if _, err := r.ent.OAuthRefreshToken.UpdateOneID(grant.RefreshTokenID).SetConsumedTime(issue.IssuedAt).Save(ctx); err != nil {
			return err
		}
	} else {
		var err error
		sessionID, err = biz.NewUserID()
		if err != nil {
			return err
		}
		if _, err := r.ent.OAuthAuthorizationCode.UpdateOneID(grant.CodeID).
			Where(oauthauthorizationcode.ConsumedTimeIsNil()).
			SetConsumedTime(issue.IssuedAt).
			SetTokenSessionID(sessionID).
			Save(ctx); err != nil {
			return biz.ErrOAuthGrantInvalid
		}
		resources := slices.Clone(grant.Resources)
		if resources == nil {
			resources = []string{}
		}
		if _, err := r.ent.OAuthTokenSession.Create().
			SetID(sessionID).
			SetUserID(grant.Subject).
			SetClientID(grant.ClientID).
			SetLoginSessionID(grant.LoginID).
			SetRefreshFamilyID(familyID).
			SetScopes(grant.Scopes).
			SetResources(resources).
			SetAuthTime(grant.AuthTime).
			SetAmr(grant.AMR).
			Save(ctx); err != nil {
			return err
		}
	}
	if _, err := r.ent.OAuthAccessToken.Create().
		SetID(issue.AccessID).
		SetTokenSessionID(sessionID).
		SetSubject(grant.Subject).
		SetClientID(grant.ClientID).
		SetScopes(grant.Scopes).
		SetAudiences(grant.Audiences).
		SetIssuedTime(issue.IssuedAt).
		SetExpiresTime(issue.AccessExpiresAt).
		Save(ctx); err != nil {
		return err
	}
	if issue.RefreshID != "" {
		b := r.ent.OAuthRefreshToken.Create().
			SetID(issue.RefreshID).
			SetTokenSessionID(sessionID).
			SetFamilyID(familyID).
			SetTokenHash(issue.RefreshHash).
			SetIssuedTime(issue.IssuedAt).
			SetExpiresTime(issue.RefreshExpiresAt)
		if parentID != "" {
			b.SetParentTokenID(parentID)
		}
		_, err := b.Save(ctx)
		return err
	}
	return nil
}

func (r *sqliteOAuthRepo) RevokeSession(ctx context.Context, sessionID string, now time.Time) error {
	_, err := r.ent.OAuthTokenSession.UpdateOneID(sessionID).SetRevokedTime(now).Save(ctx)
	return err
}

func (r *sqliteOAuthRepo) RevokeClient(ctx context.Context, userID, clientID string, now time.Time) error {
	_, err := r.ent.OAuthTokenSession.Update().
		Where(oauthtokensession.UserIDEQ(userID), oauthtokensession.ClientIDEQ(clientID)).
		SetRevokedTime(now).
		Save(ctx)
	return err
}

func (r *sqliteOAuthRepo) RevokeToken(ctx context.Context, tokenID, _, _ string, now time.Time) error {
	_, err := r.ent.OAuthAccessToken.UpdateOneID(tokenID).SetRevokedTime(now).Save(ctx)
	return err
}

func (r *sqliteOAuthRepo) PurgeStaticClient(context.Context, string, time.Time) error { return nil }

func TestMCPOAuth21ResourceIndicatorsAndCIMDFlow(t *testing.T) {
	ctx := context.Background()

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

	const (
		resMain  = "http://admin.plateau.localhost:8080/mcp"
		resExtra = "http://admin.plateau.localhost:8080/mcp-extra"
	)

	cfg := testOIDCConfig(t)
	cfg.AllowedResources = []string{resMain, resExtra}

	cimdResolver, err := NewCIMDResolver(cfg)
	if err != nil {
		t.Fatalf("NewCIMDResolver: %v", err)
	}
	dataStore, err := data.NewData(entClient, redisClient, &fgaclient.OpenFgaClient{}, cimdResolver, slog.Default())
	if err != nil {
		t.Fatalf("NewData: %v", err)
	}
	userRepo, err := data.NewUserRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	sessionRepo, err := data.NewSessionRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	consentRepo, err := data.NewOAuthConsentRepository(dataStore)
	if err != nil {
		t.Fatal(err)
	}
	sessionUC, err := biz.NewSessionUsecase(userRepo, sessionRepo)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	userID, _ := corecrud.NewUUIDv7()
	if _, err := entClient.User.Create().SetID(userID).SetStatus(biz.UserStatusActive).SetName("MCP User").SetEtag("etag-1").Save(ctx); err != nil {
		t.Fatal(err)
	}
	identID, _ := corecrud.NewUUIDv7()
	if _, err := entClient.LoginIdentifier.Create().SetID(identID).SetUserID(userID).SetType(biz.LoginIdentifierEmail).
		SetCanonicalValue("mcp@example.com").SetDisplayValue("mcp@example.com").SetVerifiedTime(now).Save(ctx); err != nil {
		t.Fatal(err)
	}
	loginID, _ := corecrud.NewUUIDv7()
	if _, err := entClient.LoginSession.Create().SetID(loginID).SetUserID(userID).SetAmr([]string{"pwd"}).SetCreateTime(now).Save(ctx); err != nil {
		t.Fatal(err)
	}

	const ownerToken = "mcp-consent-owner-token"
	ownerHash := biz.HashOpaqueSecret(ownerToken)
	manager := scs.New()
	manager.Store = memstore.New()
	manager.Cookie.Name = "__Host-identity_session"
	browserCtx, err := manager.Load(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	manager.Put(browserCtx, identityauthn.LoginReferenceKey, loginID)
	manager.Put(browserCtx, identityauthn.AuthFlowOwnerKey, ownerToken)
	sessionSecret, _, err := manager.Commit(browserCtx)
	if err != nil {
		t.Fatal(err)
	}

	oauthRepo := &sqliteOAuthRepo{ent: entClient}
	storage, err := NewOIDCStorage(entClient, cfg, oauthRepo, cimdResolver)
	if err != nil {
		t.Fatalf("NewOIDCStorage: %v", err)
	}
	bootstrap, err := NewOIDCInitializer(cfg, storage)
	if err != nil {
		t.Fatal(err)
	}
	if err := bootstrap.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	provider, err := NewProvider(cfg, storage, sessionUC, manager)
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}

	// 1. Both OIDC discovery and RFC 8414 /.well-known/oauth-authorization-server advertise CIMD support.
	for _, path := range []string{oidcprotocol.DiscoveryEndpoint, oidcprotocol.AuthorizationServerMetadataEndpoint} {
		resp := performRequest(provider, http.MethodGet, testIssuer+path, "", nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", path, resp.Code, resp.Body.String())
		}
		var doc struct {
			Issuer                            string `json:"issuer"`
			ClientIDMetadataDocumentSupported bool   `json:"client_id_metadata_document_supported"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &doc); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if doc.Issuer != testIssuer || !doc.ClientIDMetadataDocumentSupported {
			t.Fatalf("%s = %+v", path, doc)
		}
	}

	// 2. Host a CIMD document on loopback HTTP with registered port-less loopback redirect URI.
	var cimdURL string
	cimdServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":     cimdURL,
			"client_name":   "Claude Code",
			"redirect_uris": []string{"http://127.0.0.1/callback"},
			"logo_uri":      "https://claude.ai/logo.png",
		})
	}))
	defer cimdServer.Close()
	cimdURL = cimdServer.URL + "/mcp-client.json"

	dynamicRedirect := "http://127.0.0.1:54321/callback"
	verifier := "mcp-pkce-verifier-with-sufficient-entropy-0123456789"
	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])

	// 3. Unreachable CIMD metadata returns sanitized invalid_client (never server_error or internal dial IPs),
	//    and unknown RFC 8707 resource on /authorize redirects with error=invalid_target.
	deadCIMDQuery := url.Values{
		"client_id":             {"http://127.0.0.1:1/unreachable-client.json"},
		"redirect_uri":          {dynamicRedirect},
		"response_type":         {"code"},
		"state":                 {"state-dead-cimd"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {resMain},
	}
	deadCIMDResp := performRequest(provider, http.MethodGet, testIssuer+"/authorize?"+deadCIMDQuery.Encode(), "", nil)
	if strings.Contains(deadCIMDResp.Body.String(), "127.0.0.1:1") || strings.Contains(deadCIMDResp.Header().Get("Location"), "server_error") {
		t.Fatalf("unreachable CIMD leaked internal address or server_error: status=%d loc=%q body=%s",
			deadCIMDResp.Code, deadCIMDResp.Header().Get("Location"), deadCIMDResp.Body.String())
	}

	badAuthQuery := url.Values{
		"client_id":             {cimdURL},
		"redirect_uri":          {dynamicRedirect},
		"response_type":         {"code"},
		"state":                 {"state-bad-res"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {"https://unknown.example.com/mcp"},
	}
	badAuthResp := performRequest(provider, http.MethodGet, testIssuer+"/authorize?"+badAuthQuery.Encode(), "", nil)
	if badAuthResp.Code != http.StatusFound {
		t.Fatalf("bad resource authorize status = %d, body = %s", badAuthResp.Code, badAuthResp.Body.String())
	}
	badLoc, err := url.Parse(badAuthResp.Header().Get("Location"))
	if err != nil || badLoc.Query().Get("error") != "invalid_target" || badLoc.Query().Get("iss") != testIssuer {
		t.Fatalf("expected error=invalid_target redirect, got %q", badAuthResp.Header().Get("Location"))
	}

	// 4. Pure OAuth 2.1 /authorize without openid, nonce, or explicit scope (matching real MCP CIMD clients)
	//    automatically grants offline_access when the client supports refresh_token grant.
	authQuery := url.Values{
		"client_id":             {cimdURL},
		"redirect_uri":          {dynamicRedirect},
		"response_type":         {"code"},
		"state":                 {"state-mcp-ok"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {resMain, resExtra},
	}
	authResp := performRequest(provider, http.MethodGet, testIssuer+"/authorize?"+authQuery.Encode(), "", nil)
	if authResp.Code != http.StatusFound {
		t.Fatalf("authorize status = %d, body = %s", authResp.Code, authResp.Body.String())
	}
	cbLoc, err := url.Parse(authResp.Header().Get("Location"))
	if err != nil || cbLoc.Path != "/authorize/callback" {
		t.Fatalf("unexpected authorize location %q", authResp.Header().Get("Location"))
	}
	reqID := cbLoc.Query().Get("id")

	// 5. CIMD client is untrusted -> callback redirects to /consent/, view displays CIMD metadata.
	callCallback := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, testIssuer+cbLoc.RequestURI(), nil)
		r.AddCookie(&http.Cookie{Name: manager.Cookie.Name, Value: sessionSecret})
		w := httptest.NewRecorder()
		httpsession.LoadAndSave(manager)(provider).ServeHTTP(w, r)
		return w
	}

	consentRedirect := callCallback()
	if consentRedirect.Code != http.StatusFound || !strings.HasPrefix(consentRedirect.Header().Get("Location"), "/consent/?request_id=") {
		t.Fatalf("expected consent redirect, got %d %q", consentRedirect.Code, consentRedirect.Header().Get("Location"))
	}
	view, err := consentRepo.GetConsentView(ctx, userID, ownerHash, reqID, time.Now())
	if err != nil || view.GetClientName() != "Claude Code" || view.GetClientId() != cimdURL {
		t.Fatalf("GetConsentView = %+v, err = %v", view, err)
	}

	// Persist consent approval (exercising ListAuthorizedApps online/offline as well).
	consentID, _ := corecrud.NewUUIDv7()
	if _, err := entClient.OAuthConsent.Create().
		SetID(consentID).
		SetUserID(userID).
		SetClientID(cimdURL).
		SetGrantedScopes([]string{"offline_access"}).
		SetCreateTime(now).
		SetUpdateTime(now).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := entClient.OIDCAuthorizationRequest.Update().
		Where(oidcauthorizationrequest.IDEQ(reqID)).
		SetSubject(userID).
		SetConsentApproved(true).
		Save(ctx); err != nil {
		t.Fatal(err)
	}

	approvedCB := callCallback()
	if approvedCB.Code != http.StatusFound {
		t.Fatalf("approved callback status = %d, body = %s", approvedCB.Code, approvedCB.Body.String())
	}
	clientLoc, err := url.Parse(approvedCB.Header().Get("Location"))
	if err != nil || clientLoc.Query().Get("code") == "" || clientLoc.Query().Get("state") != "state-mcp-ok" {
		t.Fatalf("unexpected client redirect %q", approvedCB.Header().Get("Location"))
	}
	code := clientLoc.Query().Get("code")

	postToken := func(form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, testIssuer+"/oauth/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		provider.ServeHTTP(w, r)
		return w
	}

	// 6. Token exchange rejects unlisted resource with invalid_target without consuming the code.
	badTokenResp := postToken(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {cimdURL},
		"code":          {code},
		"redirect_uri":  {dynamicRedirect},
		"code_verifier": {verifier},
		"resource":      {"https://evil.example.com/mcp"},
	})
	assertOAuthError(t, badTokenResp, http.StatusBadRequest, "invalid_target")

	// 7. Valid public-client PKCE code exchange issues JWT bound to authorized resources and CIMD client_id.
	okTokenResp := postToken(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {cimdURL},
		"code":          {code},
		"redirect_uri":  {dynamicRedirect},
		"code_verifier": {verifier},
	})
	if okTokenResp.Code != http.StatusOK {
		t.Fatalf("token exchange status = %d, body = %s", okTokenResp.Code, okTokenResp.Body.String())
	}
	var issued tokenResponse
	if err := json.Unmarshal(okTokenResp.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if issued.AccessToken == "" || issued.RefreshToken == "" {
		t.Fatalf("expected access_token and refresh_token, got %+v", issued)
	}

	jwtVerifier, err := NewJWTVerifier(storage)
	if err != nil {
		t.Fatal(err)
	}
	newMCPAuthn := func(aud string) *authnjwt.Authenticator {
		authn, cleanup, err := authnjwt.New(ctx, &jwtpb.JwtAuthnConfig{
			Issuer:   testIssuer,
			Audience: aud,
		}, authnjwt.WithVerifier(jwtVerifier))
		if err != nil {
			t.Fatalf("authnjwt.New(%s): %v", aud, err)
		}
		t.Cleanup(cleanup)
		return authn
	}
	mainAuthn := newMCPAuthn(resMain)
	extraAuthn := newMCPAuthn(resExtra)

	claims, actor, err := authnjwt.AuthenticateClaimsFor[authnjwt.HumanClaims](ctx, mainAuthn, "Bearer "+issued.AccessToken)
	if err != nil {
		t.Fatalf("verify access token on main resource: %v", err)
	}
	if actor != (security.Actor{Type: security.ActorTypeHuman, ID: userID}) || claims.GetClientID() != cimdURL {
		t.Fatalf("claims client_id=%q actor=%+v", claims.GetClientID(), actor)
	}
	if _, _, err := authnjwt.AuthenticateClaimsFor[authnjwt.HumanClaims](ctx, extraAuthn, "Bearer "+issued.AccessToken); err != nil {
		t.Fatalf("verify access token on extra resource: %v", err)
	}

	// 8. Refresh token narrows audience to resMain only; resExtra must reject narrowed token,
	//    and requesting an ungranted resource on refresh returns invalid_target.
	ungrantedRefresh := postToken(url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {cimdURL},
		"refresh_token": {issued.RefreshToken},
		"resource":      {"https://evil.example.com/mcp"},
	})
	assertOAuthError(t, ungrantedRefresh, http.StatusBadRequest, "invalid_target")

	narrowResp := postToken(url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {cimdURL},
		"refresh_token": {issued.RefreshToken},
		"resource":      {resMain},
	})
	if narrowResp.Code != http.StatusOK {
		t.Fatalf("narrow refresh status = %d, body = %s", narrowResp.Code, narrowResp.Body.String())
	}
	var narrowed tokenResponse
	if err := json.Unmarshal(narrowResp.Body.Bytes(), &narrowed); err != nil {
		t.Fatal(err)
	}
	if _, _, err := authnjwt.AuthenticateClaimsFor[authnjwt.HumanClaims](ctx, mainAuthn, "Bearer "+narrowed.AccessToken); err != nil {
		t.Fatalf("narrowed token rejected by resMain: %v", err)
	}
	if _, _, err := authnjwt.AuthenticateClaimsFor[authnjwt.HumanClaims](ctx, extraAuthn, "Bearer "+narrowed.AccessToken); err == nil {
		t.Fatal("narrowed token should be rejected by resExtra")
	}

	// 9. ListAuthorizedApps degrades gracefully when remote CIMD host goes offline.
	appsOnline, err := consentRepo.ListAuthorizedApps(ctx, userID)
	if err != nil || len(appsOnline) != 1 || appsOnline[0].GetClientName() != "Claude Code" {
		t.Fatalf("ListAuthorizedApps online = %+v, err = %v", appsOnline, err)
	}

	cimdServer.Close()
	uncachedResolver, err := NewCIMDResolver(cfg)
	if err != nil {
		t.Fatal(err)
	}
	uncachedData, err := data.NewData(entClient, redisClient, &fgaclient.OpenFgaClient{}, uncachedResolver, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	uncachedConsentRepo, err := data.NewOAuthConsentRepository(uncachedData)
	if err != nil {
		t.Fatal(err)
	}
	appsOffline, err := uncachedConsentRepo.ListAuthorizedApps(ctx, userID)
	if err != nil || len(appsOffline) != 1 || appsOffline[0].GetClientName() != cimdURL {
		t.Fatalf("ListAuthorizedApps offline fallback = %+v, err = %v", appsOffline, err)
	}

	// Confirm CIMD URL was never inserted into oauth_clients table.
	if count, err := entClient.OAuthClient.Query().Count(ctx); err != nil || count != 1 {
		t.Fatalf("oauth_clients count = %d, err = %v, want only 1 static client", count, err)
	}
}
