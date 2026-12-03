package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	"github.com/Servora-Kit/plateau/app/identity/service/internal/idp"
	jwtlib "github.com/golang-jwt/jwt/v5"
	fgaclient "github.com/openfga/go-sdk/client"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	grpcoauth "google.golang.org/grpc/credentials/oauth"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type upstreamOIDCMock struct {
	key    *rsa.PrivateKey
	server *httptest.Server
	mu     sync.Mutex
	codes  map[string]upstreamCodeGrant
}

type upstreamCodeGrant struct {
	clientID      string
	nonce         string
	codeChallenge string
	subject       string
	email         string
	emailVerified bool
	name          string
}

func newUpstreamOIDCMock(t *testing.T) *upstreamOIDCMock {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	check(t, err)
	u := &upstreamOIDCMock{
		key:   key,
		codes: make(map[string]upstreamCodeGrant),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		iss := u.server.URL
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                iss,
			"authorization_endpoint":                iss + "/authorize",
			"token_endpoint":                        iss + "/token",
			"jwks_uri":                              iss + "/jwks",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(u.key.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(u.key.E)).Bytes())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "up-kid-1", "n": n, "e": e,
			}},
		})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		cid, _, ok := r.BasicAuth()
		if !ok {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		_ = r.ParseForm()
		code := r.FormValue("code")
		verifier := r.FormValue("code_verifier")
		u.mu.Lock()
		grant, exists := u.codes[code]
		delete(u.codes, code)
		u.mu.Unlock()
		if !exists || grant.clientID != cid || oidc.NewSHACodeChallenge(verifier) != grant.codeChallenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		tok := jwtlib.NewWithClaims(jwtlib.SigningMethodRS256, jwtlib.MapClaims{
			"iss":            u.server.URL,
			"sub":            grant.subject,
			"aud":            grant.clientID,
			"exp":            now.Add(5 * time.Minute).Unix(),
			"iat":            now.Unix(),
			"nonce":          grant.nonce,
			"email":          grant.email,
			"email_verified": grant.emailVerified,
			"name":           grant.name,
		})
		tok.Header["kid"] = "up-kid-1"
		signed, err := tok.SignedString(u.key)
		if err != nil {
			http.Error(w, "sign error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "up-at-" + grant.subject,
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     signed,
		})
	})
	u.server = httptest.NewServer(mux)
	t.Cleanup(u.server.Close)
	return u
}

func (u *upstreamOIDCMock) putCode(code string, grant upstreamCodeGrant) {
	u.mu.Lock()
	u.codes[code] = grant
	u.mu.Unlock()
}

func TestExternalIdpGRPCManagementBrowserFederationAndOIDCAMR(t *testing.T) {
	upstreamOP := newUpstreamOIDCMock(t)
	f := newServerFixtureWithIdpOptions(t, idp.WithHTTPClient(&http.Client{Timeout: 5 * time.Second}))
	ctx := t.Context()

	// Setup gRPC client for IdentityProviderService & OAuthClientService.
	tokenCtx := context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: 5 * time.Second})
	ccCfg := clientcredentials.Config{
		ClientID: "admin", ClientSecret: serviceSecret,
		TokenURL: f.web.URL + "/oauth/token", AuthStyle: oauth2.AuthStyleInHeader,
	}
	source := ccCfg.TokenSource(tokenCtx)

	grpcEndpoint := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.grpc.ServeHTTP(w, r)
	}))
	grpcEndpoint.EnableHTTP2 = true
	grpcEndpoint.StartTLS()
	t.Cleanup(grpcEndpoint.Close)
	roots := grpcEndpoint.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	conn, err := grpc.NewClient(
		strings.TrimPrefix(grpcEndpoint.URL, "https://"),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})),
		grpc.WithPerRPCCredentials(grpcoauth.TokenSource{TokenSource: source}),
		grpc.WithDisableRetry(),
	)
	check(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	idpClient := identityv1.NewIdentityProviderServiceClient(conn)
	oauthClientRPC := identityv1.NewOAuthClientServiceClient(conn)

	// Without service_manage_idps OpenFGA tuple -> PermissionDenied.
	if _, err := idpClient.ListIdentityProviders(ctx, &identityv1.ListIdentityProvidersRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("ListIdentityProviders without tuple = %v, want PermissionDenied", err)
	}

	tuples := []fgaclient.ClientTupleKey{
		{User: "service:admin", Relation: "service_manage_idps", Object: "platform:default"},
		{User: "service:admin", Relation: "service_manage_clients", Object: "platform:default"},
	}
	_, err = f.fga.WriteTuples(ctx).Body(tuples).Execute()
	check(t, err)
	t.Cleanup(func() {
		var dels []fgaclient.ClientTupleKeyWithoutCondition
		for _, tp := range tuples {
			dels = append(dels, fgaclient.ClientTupleKeyWithoutCondition{User: tp.User, Relation: tp.Relation, Object: tp.Object})
		}
		_, _ = f.fga.DeleteTuples(context.Background()).Body(dels).Execute()
	})

	// 1. Admin creates external OIDC connector via gRPC.
	const idpSecret = "{{SECRET_IDP_CORP_SSO_998877}}"
	createdIdp, err := idpClient.CreateIdentityProvider(ctx, &identityv1.CreateIdentityProviderRequest{
		IdentityProviderId: "corp-sso",
		IdentityProvider: &identityv1.IdentityProvider{
			Template:           identityv1.IdentityProviderTemplate_IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC.Enum(),
			DisplayName:        new("Corporate SSO"),
			Issuer:             new(upstreamOP.server.URL),
			ClientId:           new("corp-rp-client"),
			ClientSecret:       new(idpSecret),
			AllowAutoSignup:    new(true),
			EmailLinkingPolicy: identityv1.EmailLinkingPolicy_EMAIL_LINKING_POLICY_PROMPT_PASSWORD.Enum(),
		},
	})
	check(t, err)
	if createdIdp.GetClientSecret() != "" || !createdIdp.GetHasClientSecret() {
		t.Fatalf("CreateIdentityProvider leaked or omitted secret metadata: %+v", createdIdp)
	}

	// Update display_name without rotating client_secret.
	updatedIdp, err := idpClient.UpdateIdentityProvider(ctx, &identityv1.UpdateIdentityProviderRequest{
		IdentityProvider: &identityv1.IdentityProvider{
			Name:        "identityProviders/corp-sso",
			DisplayName: new("Corporate SSO Prod"),
			Etag:        createdIdp.GetEtag(),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
	})
	check(t, err)
	if updatedIdp.GetDisplayName() != "Corporate SSO Prod" {
		t.Fatalf("UpdateIdentityProvider() = %+v", updatedIdp)
	}

	// Register a downstream first-party OIDC RP client to verify AMR=["fed"] propagation in Identity ID Token.
	rpRedirect := "http://127.0.0.1:19999/cb"
	_, err = oauthClientRPC.RegisterOAuthClient(ctx, &identityv1.RegisterOAuthClientRequest{
		OauthClientId: "first-party-web",
		OauthClient: &identityv1.OAuthClient{
			DisplayName:             new("First Party Web"),
			ApplicationType:         identityv1.ApplicationType_APPLICATION_TYPE_WEB.Enum(),
			TokenEndpointAuthMethod: identityv1.TokenEndpointAuthMethod_TOKEN_ENDPOINT_AUTH_METHOD_NONE.Enum(),
			RedirectUris:            []string{rpRedirect},
			AllowedGrantTypes:       []string{"authorization_code"},
			AllowedScopes:           []string{"openid", "profile", "email"},
			Trusted:                 new(true),
		},
	})
	check(t, err)

	// 2. Public discovery lists Corporate SSO Prod without secret fields.
	pubList := f.request("GET", "/v1/identity/authn/identity-providers", "", nil)
	if pubList.Code != http.StatusOK || !strings.Contains(pubList.Body.String(), "Corporate SSO Prod") {
		t.Fatalf("ListPublicIdentityProviders status=%d body=%s", pubList.Code, pubList.Body)
	}

	// 3. Downstream OIDC Authorize -> CreateAuthFlow -> Federated JIT Login -> Authorize Callback -> Token Exchange (`amr=["fed"]`).
	downstreamVerifier := oauth2.GenerateVerifier()
	downstreamChall := oidc.NewSHACodeChallenge(downstreamVerifier)
	authzRec := f.request("GET", fmt.Sprintf(
		"/authorize?client_id=first-party-web&redirect_uri=%s&response_type=code&scope=openid+profile+email&state=ds-st&nonce=ds-nonce&code_challenge=%s&code_challenge_method=S256",
		url.QueryEscape(rpRedirect), url.QueryEscape(downstreamChall),
	), "", nil)
	if authzRec.Code != http.StatusFound {
		t.Fatalf("GET /authorize status=%d body=%s", authzRec.Code, authzRec.Body)
	}
	preLoginRec := f.request("GET", authzRec.Header().Get("Location"), "", nil)
	if preLoginRec.Code != http.StatusFound {
		t.Fatalf("GET /authorize/callback (unauthenticated) status=%d body=%s", preLoginRec.Code, preLoginRec.Body)
	}
	loginLoc, err := url.Parse(preLoginRec.Header().Get("Location"))
	check(t, err)
	oidcReqID := loginLoc.Query().Get("request_id")
	if oidcReqID == "" {
		t.Fatalf("missing request_id in %s", preLoginRec.Header().Get("Location"))
	}

	flowID, ownerCookie := f.createFlow(t, oidcReqID, nil)
	startReq := httptest.NewRequest("GET", f.web.URL+"/v1/identity/authn/idp/corp-sso/start?flow="+url.QueryEscape(flowID), nil)
	startReq.AddCookie(ownerCookie)
	startRec := httptest.NewRecorder()
	f.http.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusFound {
		t.Fatalf("idp start status=%d body=%s", startRec.Code, startRec.Body)
	}
	var hsCookie *http.Cookie
	for _, ck := range startRec.Result().Cookies() {
		if ck.Name == "identity_idp_hs" {
			hsCookie = ck
		}
	}
	upAuthURL, err := url.Parse(startRec.Header().Get("Location"))
	check(t, err)
	upstreamOP.putCode("jit-code-1", upstreamCodeGrant{
		clientID:      "corp-rp-client",
		nonce:         upAuthURL.Query().Get("nonce"),
		codeChallenge: upAuthURL.Query().Get("code_challenge"),
		subject:       "corp-sub-frank",
		email:         "frank@corp.example",
		emailVerified: true,
		name:          "Frank Federated",
	})

	cbReq := httptest.NewRequest("GET", f.web.URL+"/v1/identity/authn/idp/corp-sso/callback?code=jit-code-1&state="+url.QueryEscape(upAuthURL.Query().Get("state")), nil)
	cbReq.AddCookie(ownerCookie)
	cbReq.AddCookie(hsCookie)
	cbRec := httptest.NewRecorder()
	f.http.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/authorize/callback?id="+oidcReqID {
		t.Fatalf("JIT callback status=%d loc=%q", cbRec.Code, cbRec.Header().Get("Location"))
	}
	frankSessionCookie := f.sessionCookie(cbRec, nil)

	// Follow /authorize/callback to obtain downstream authorization code and verify Identity ID Token AMR=["fed"].
	authzCBRec := f.request("GET", cbRec.Header().Get("Location"), "", frankSessionCookie)
	if authzCBRec.Code != http.StatusFound {
		t.Fatalf("GET /authorize/callback status=%d body=%s", authzCBRec.Code, authzCBRec.Body)
	}
	rpCallbackURL, err := url.Parse(authzCBRec.Header().Get("Location"))
	check(t, err)
	dsCode := rpCallbackURL.Query().Get("code")

	tokForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {"first-party-web"},
		"code":          {dsCode},
		"redirect_uri":  {rpRedirect},
		"code_verifier": {downstreamVerifier},
	}
	tokReq := httptest.NewRequest("POST", f.web.URL+"/oauth/token", strings.NewReader(tokForm.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRec := httptest.NewRecorder()
	f.http.ServeHTTP(tokRec, tokReq)
	if tokRec.Code != http.StatusOK {
		t.Fatalf("POST /oauth/token status=%d body=%s", tokRec.Code, tokRec.Body)
	}
	var dsTokens struct {
		IDToken string `json:"id_token"`
	}
	check(t, json.Unmarshal(tokRec.Body.Bytes(), &dsTokens))
	unverifiedClaims := jwtlib.MapClaims{}
	_, _, err = jwtlib.NewParser().ParseUnverified(dsTokens.IDToken, unverifiedClaims)
	check(t, err)
	amrSlice, _ := unverifiedClaims["amr"].([]any)
	if len(amrSlice) != 1 || amrSlice[0] != "fed" || unverifiedClaims["nonce"] != "ds-nonce" {
		t.Fatalf("downstream ID token claims = %v, want amr=[fed] nonce=ds-nonce", unverifiedClaims)
	}

	// 4. Account self-service: GetProfile(hasPassword=false) -> Unlink blocked (409) -> SetPassword -> Unlink succeeds!
	profRec := f.request("GET", "/v1/identity/account/profile", "", frankSessionCookie)
	if profRec.Code != http.StatusOK || strings.Contains(profRec.Body.String(), `"hasPassword":true`) {
		t.Fatalf("Frank initial profile = %s", profRec.Body)
	}
	unlinkBlocked := f.request("DELETE", "/v1/identity/account/identities/corp-sso", "", frankSessionCookie)
	if unlinkBlocked.Code != http.StatusConflict || !strings.Contains(unlinkBlocked.Body.String(), "ACCOUNT_ERROR_REASON_LAST_LOGIN_METHOD") {
		t.Fatalf("Unlink sole method status=%d body=%s", unlinkBlocked.Code, unlinkBlocked.Body)
	}
	const frankSetPwd = "{{SECRET_FRANK_SET_PWD_12345}}"
	setPwdRec := f.request("POST", "/v1/identity/account/set-password", fmt.Sprintf(`{"newPassword":%q}`, frankSetPwd), frankSessionCookie)
	if setPwdRec.Code != http.StatusOK {
		t.Fatalf("SetPassword status=%d body=%s", setPwdRec.Code, setPwdRec.Body)
	}
	frankSessionCookie = f.sessionCookie(setPwdRec, frankSessionCookie)
	unlinkOK := f.request("DELETE", "/v1/identity/account/identities/corp-sso", "", frankSessionCookie)
	if unlinkOK.Code != http.StatusOK {
		t.Fatalf("Unlink after SetPassword status=%d body=%s", unlinkOK.Code, unlinkOK.Body)
	}

	// 5. PROMPT_PASSWORD flow on existing local user alice@example.com -> ConfirmIdpLink -> AMR=["fed","pwd"].
	aliceFlowID, aliceOwnerCk := f.createFlow(t, "", nil)
	aliceStartReq := httptest.NewRequest("GET", f.web.URL+"/v1/identity/authn/idp/corp-sso/start?flow="+url.QueryEscape(aliceFlowID), nil)
	aliceStartReq.AddCookie(aliceOwnerCk)
	aliceStartRec := httptest.NewRecorder()
	f.http.ServeHTTP(aliceStartRec, aliceStartReq)
	var aliceHsCk *http.Cookie
	for _, ck := range aliceStartRec.Result().Cookies() {
		if ck.Name == "identity_idp_hs" {
			aliceHsCk = ck
		}
	}
	aliceUpURL, _ := url.Parse(aliceStartRec.Header().Get("Location"))
	upstreamOP.putCode("alice-prompt-code", upstreamCodeGrant{
		clientID:      "corp-rp-client",
		nonce:         aliceUpURL.Query().Get("nonce"),
		codeChallenge: aliceUpURL.Query().Get("code_challenge"),
		subject:       "corp-sub-alice",
		email:         "alice@example.com",
		emailVerified: true,
		name:          "Alice Corp",
	})
	aliceCBReq := httptest.NewRequest("GET", f.web.URL+"/v1/identity/authn/idp/corp-sso/callback?code=alice-prompt-code&state="+url.QueryEscape(aliceUpURL.Query().Get("state")), nil)
	aliceCBReq.AddCookie(aliceOwnerCk)
	aliceCBReq.AddCookie(aliceHsCk)
	aliceCBRec := httptest.NewRecorder()
	f.http.ServeHTTP(aliceCBRec, aliceCBReq)
	if aliceCBRec.Code != http.StatusFound || aliceCBRec.Header().Get("Location") != "/login/?flow="+url.QueryEscape(aliceFlowID) {
		t.Fatalf("Alice PROMPT_PASSWORD callback = (%d, %q)", aliceCBRec.Code, aliceCBRec.Header().Get("Location"))
	}

	// GetAuthFlow returns CONFIRM_IDP_LINK with pendingIdpLink metadata.
	getPending := f.request("GET", "/v1/identity/authn/flows/"+aliceFlowID, "", aliceOwnerCk)
	if getPending.Code != http.StatusOK || !strings.Contains(getPending.Body.String(), "AUTH_FLOW_STATE_CONFIRM_IDP_LINK") {
		t.Fatalf("GetAuthFlow(CONFIRM_IDP_LINK) = (%d, %s)", getPending.Code, getPending.Body)
	}

	confirmRec := f.request("POST", "/v1/identity/authn/flows/"+aliceFlowID+":confirmIdpLink",
		fmt.Sprintf(`{"password":%q}`, testPassword), aliceOwnerCk)
	if confirmRec.Code != http.StatusOK {
		t.Fatalf("ConfirmIdpLink status=%d body=%s", confirmRec.Code, confirmRec.Body)
	}
	var confirmPayload struct {
		Flow struct {
			State        string   `json:"state"`
			CompletedAMR []string `json:"completedAmr"`
		} `json:"flow"`
	}
	check(t, json.Unmarshal(confirmRec.Body.Bytes(), &confirmPayload))
	if confirmPayload.Flow.State != "AUTH_FLOW_STATE_COMPLETED" || !slices.Equal(confirmPayload.Flow.CompletedAMR, []string{"fed", "pwd"}) {
		t.Fatalf("ConfirmIdpLink payload = %+v", confirmPayload)
	}

	// 6. Verify CloudEvents audit log contains zero plaintext secrets.
	for _, ev := range f.auditor.snapshot() {
		raw, _ := json.Marshal(ev)
		for _, secret := range []string{idpSecret, frankSetPwd, testPassword} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("audit event %s leaked secret %q: %s", ev.Subject(), secret, string(raw))
			}
		}
	}
}
