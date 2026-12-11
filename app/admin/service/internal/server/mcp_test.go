package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	crudpb "github.com/HoronLee/plateau/api/gen/go/plateau/crud/v1"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	jwtkeypb "github.com/HoronLee/plateau/api/gen/go/plateau/security/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/biz"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/admin/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	platmcp "github.com/HoronLee/plateau/transport/server/mcp"
	bootstrapv1 "github.com/Servora-Kit/servora/api/go/servora/bootstrap/v1"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

func mustNewTestMCPServer(
	t *testing.T,
	identityOrigin, adminOrigin string,
	obs *obsv1.Observability,
	auditor audit.Auditor,
	authorizer *openfga.Authorizer,
	userSvc *service.UserService,
	oauthClientSvc *service.OAuthClientService,
	idpSvc *service.IdentityProviderService,
	auditSvc *service.AuditService,
	tenantSvc *service.TenantService,
	logger *slog.Logger,
) *platmcp.Server {
	t.Helper()
	jwtCfg := &jwtconfpb.JwtAuthnConfig{
		Issuer:   identityOrigin,
		Audience: strings.TrimRight(adminOrigin, "/") + "/mcp",
		Jwks:     &jwtkeypb.JWKS{Uri: strings.TrimRight(identityOrigin, "/") + "/keys"},
	}
	jwtAuthn, closeJWT, err := authnjwt.NewDefault(jwtCfg)
	if err != nil {
		t.Fatalf("authnjwt.NewDefault() error = %v", err)
	}
	t.Cleanup(closeJWT)

	mcpSrv, err := NewMCPServer(
		obs,
		&bootstrapv1.App{Name: "admin.service", Version: "test", ExternalUrl: adminOrigin},
		jwtCfg,
		nil,
		jwtAuthn,
		auditor,
		authorizer,
		userSvc,
		oauthClientSvc,
		idpSvc,
		auditSvc,
		tenantSvc,
		logger,
	)
	if err != nil {
		t.Fatalf("NewMCPServer() error = %v", err)
	}
	return mcpSrv
}

func mustNewTestHTTPJWTAuthn(t *testing.T, identityOrigin string, oidcCfg *oidcpb.OIDCClient) *HTTPJWTAuthenticator {
	t.Helper()
	jwtCfg := &jwtconfpb.JwtAuthnConfig{
		Issuer:   identityOrigin,
		Audience: "https://admin.plateau.localhost/mcp",
		Jwks:     &jwtkeypb.JWKS{Uri: strings.TrimRight(identityOrigin, "/") + "/keys"},
	}
	httpAuthn, cleanup, err := NewHTTPJWTAuthenticator(jwtCfg, oidcCfg)
	if err != nil {
		t.Fatalf("NewHTTPJWTAuthenticator() error = %v", err)
	}
	t.Cleanup(cleanup)
	return httpAuthn
}

type recordingAuditor struct {
	mu     sync.Mutex
	events []cloudevents.Event
}

func (r *recordingAuditor) Emit(_ context.Context, e cloudevents.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e.Clone())
	return nil
}

func (r *recordingAuditor) snapshot() []cloudevents.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

type stubUserRepo struct{ biz.IdentityUserRepo }

func (stubUserRepo) GetUser(_ context.Context, req *identityv1.GetUserRequest) (*identityv1.User, error) {
	uid := strings.TrimPrefix(req.GetName(), "users/")
	return &identityv1.User{
		Name:   req.GetName(),
		UserId: uid,
		Email:  proto.String(uid + "@plateau.test"),
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE,
	}, nil
}

func (stubUserRepo) CreateUser(_ context.Context, req *identityv1.CreateUserRequest) (*identityv1.User, error) {
	uid := uuid.NewString()
	return &identityv1.User{
		Name:  "users/" + uid,
		Email: proto.String(req.GetUser().GetEmail()),
	}, nil
}

func (stubUserRepo) SendUserVerificationEmail(_ context.Context, _ *identityv1.SendUserVerificationEmailRequest) error {
	return nil
}

func (stubUserRepo) DeleteUser(_ context.Context, req *identityv1.DeleteUserRequest) (*identityv1.User, error) {
	return &identityv1.User{Name: req.GetName()}, nil
}

func (stubUserRepo) ListUsers(_ context.Context, req *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
	if strings.Contains(req.GetFilter(), "displayName") {
		return nil, crudpb.ErrorCrudErrorReasonInvalidFilter("undeclared identifier 'displayName'")
	}
	return &identityv1.ListUsersResponse{}, nil
}

func (stubUserRepo) UpdateUser(_ context.Context, req *identityv1.UpdateUserRequest) (*identityv1.User, error) {
	if req.GetUser().GetEtag() == "" {
		return nil, identityv1.ErrorUserErrorReasonEtagMismatch("missing etag")
	}
	return &identityv1.User{
		Name:    req.GetUser().GetName(),
		Etag:    "etag-next",
		Profile: req.GetUser().GetProfile(),
	}, nil
}

type stubOAuthClientRepo struct {
	identityv1.OAuthClientServiceClient
}

func (stubOAuthClientRepo) RegisterOAuthClient(_ context.Context, req *identityv1.RegisterOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.RegisterOAuthClientResponse, error) {
	cid := req.GetOauthClientId()
	if cid == "" {
		cid = "dyn-mcp-client"
	}
	return &identityv1.RegisterOAuthClientResponse{
		Client: &identityv1.OAuthClient{
			Name:        "oauthClients/" + cid,
			ClientId:    cid,
			DisplayName: proto.String(req.GetOauthClient().GetDisplayName()),
		},
		ClientSecret: "one-time-plaintext-secret-xyz",
	}, nil
}

type stubIDPRepo struct{ biz.IdentityProviderRepo }

type stubAuditRepo struct{ biz.AuditEventRepo }

func (stubAuditRepo) ListEvents(_ context.Context, req *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	return &auditv1.ListEventsResponse{
		Events: []*auditv1.Event{{
			Name:     "events/evt_1",
			EventId:  "evt_1",
			ClientId: req.GetClientId(),
		}},
	}, nil
}

type stubSeedRepo struct{ biz.AdminSeedRepo }

func (stubSeedRepo) HasSuperAdmin(context.Context) (bool, error) {
	return true, nil
}

type stubTenantRepo struct{ biz.TenantRepo }

func (stubTenantRepo) ListOrganizations(_ context.Context, _ *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
	return &resourcemanagerv1.ListOrganizationsResponse{
		Organizations: []*resourcemanagerv1.Organization{{
			Name:           "organizations/org-1",
			OrganizationId: "org-1",
			State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
			Etag:           "etag-1",
		}},
	}, nil
}

func (stubTenantRepo) FreezeOrganization(_ context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	return &resourcemanagerv1.Organization{
		Name:         req.GetName(),
		State:        resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN,
		FreezeReason: req.GetReason(),
		Etag:         "etag-2",
	}, nil
}

func (stubTenantRepo) UnfreezeOrganization(_ context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	return &resourcemanagerv1.Organization{
		Name:  req.GetName(),
		State: resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
		Etag:  "etag-3",
	}, nil
}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (t bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+t.token)
	r2.Header.Set("X-Request-Id", "req-e2e-mcp")
	return t.base.RoundTrip(r2)
}

func TestAdminMCPPilotDiscoveryRoleFilteringAuditRedactionAndIsolation(t *testing.T) {
	t.Parallel()

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	const keyID = "mcp-e2e-kid"

	// 1. Host a CIMD client metadata document on loopback HTTP.
	var cimdSrv *httptest.Server
	cimdMux := http.NewServeMux()
	cimdSrv = httptest.NewServer(cimdMux)
	t.Cleanup(cimdSrv.Close)
	cimdClientID := cimdSrv.URL + "/oauth/client.json"
	redirectURI := "http://127.0.0.1:43123/callback"
	cimdMux.HandleFunc("/oauth/client.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":                  cimdClientID,
			"client_name":                "Claude Code CLI",
			"redirect_uris":              []string{redirectURI},
			"grant_types":                []string{"authorization_code"},
			"response_types":             []string{"code"},
			"token_endpoint_auth_method": "none",
		})
	})

	// 2. Host an OAuth 2.1 + PKCE + RFC 8707 + CIMD Authorization Server with real RS256 JWKS.
	type authCodeGrant struct {
		userID        string
		clientID      string
		codeChallenge string
		resource      string
	}
	var (
		codeMu      sync.Mutex
		codes       = make(map[string]authCodeGrant)
		identitySrv *httptest.Server
	)
	identityMux := http.NewServeMux()
	identitySrv = httptest.NewServer(identityMux)
	t.Cleanup(identitySrv.Close)

	signAccessJWT := func(actorType security.ActorType, sub, clientID, aud string) string {
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, authnjwt.AccessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    identitySrv.URL,
				Subject:   sub,
				Audience:  jwt.ClaimStrings{aud},
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
				ID:        uuid.NewString(),
			},
			ClientID:  clientID,
			TokenUse:  "access",
			ActorType: actorType,
		})
		tok.Header["kid"] = keyID
		tok.Header["typ"] = "JWT"
		signed, signErr := tok.SignedString(rsaKey)
		if signErr != nil {
			t.Fatalf("SignedString: %v", signErr)
		}
		return signed
	}

	discoveryHandler := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                identitySrv.URL,
			"authorization_endpoint":                identitySrv.URL + "/authorize",
			"token_endpoint":                        identitySrv.URL + "/oauth/token",
			"jwks_uri":                              identitySrv.URL + "/keys",
			"code_challenge_methods_supported":      []string{"S256"},
			"client_id_metadata_document_supported": true,
		})
	}
	identityMux.HandleFunc("/.well-known/oauth-authorization-server", discoveryHandler)
	identityMux.HandleFunc("/.well-known/openid-configuration", discoveryHandler)
	identityMux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": keyID,
				"n":   base64.RawURLEncoding.EncodeToString(rsaKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.E)).Bytes()),
			}},
		})
	})
	identityMux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		cid := q.Get("client_id")
		// Fetch and verify CIMD metadata document.
		resp, fetchErr := cimdSrv.Client().Get(cid)
		if fetchErr != nil || resp.StatusCode != http.StatusOK {
			http.Error(w, "invalid_client", http.StatusBadRequest)
			return
		}
		var doc struct {
			ClientID string `json:"client_id"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&doc)
		_ = resp.Body.Close()
		if doc.ClientID != cid {
			http.Error(w, "client_id mismatch", http.StatusBadRequest)
			return
		}
		code := "code_" + uuid.NewString()
		codeMu.Lock()
		codes[code] = authCodeGrant{
			userID:        q.Get("login_hint"),
			clientID:      cid,
			codeChallenge: q.Get("code_challenge"),
			resource:      q.Get("resource"),
		}
		codeMu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	identityMux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		code := r.PostForm.Get("code")
		codeMu.Lock()
		grant, ok := codes[code]
		delete(codes, code)
		codeMu.Unlock()
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != grant.codeChallenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		target := r.PostForm.Get("resource")
		if target == "" {
			target = grant.resource
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": signAccessJWT(security.ActorTypeHuman, grant.userID, grant.clientID, target),
			"token_type":   "Bearer",
			"expires_in":   600,
		})
	})

	// 3. Host an OpenFGA server modeling three roles:
	//    - usr_full_admin: all platform:default relations
	//    - usr_auditor: only read_audit on platform:default
	//    - usr_tenant_viewer: only view_tenants on platform:default
	fgaGrants := map[string]map[string]bool{
		"user:usr_full_admin": {
			"access_admin":   true,
			"manage_users":   true,
			"expunge_users":  true,
			"manage_clients": true,
			"manage_idps":    true,
			"read_audit":     true,
			"view_tenants":   true,
			"manage_tenants": true,
		},
		"user:usr_auditor": {
			"access_admin": true,
			"read_audit":   true,
		},
		"user:usr_tenant_viewer": {
			"access_admin": true,
			"view_tenants": true,
		},
	}
	fgaMux := http.NewServeMux()
	fgaMux.HandleFunc("/stores/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/check"):
			var body struct {
				TupleKey struct {
					User     string `json:"user"`
					Relation string `json:"relation"`
					Object   string `json:"object"`
				} `json:"tuple_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			allowed := body.TupleKey.Object == "platform:default" && fgaGrants[body.TupleKey.User][body.TupleKey.Relation]
			_ = json.NewEncoder(w).Encode(map[string]any{"allowed": allowed})
		case strings.HasSuffix(r.URL.Path, "/batch-check"):
			var body struct {
				Checks []struct {
					CorrelationID string `json:"correlation_id"`
					TupleKey      struct {
						User     string `json:"user"`
						Relation string `json:"relation"`
						Object   string `json:"object"`
					} `json:"tuple_key"`
				} `json:"checks"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			result := make(map[string]any, len(body.Checks))
			for _, c := range body.Checks {
				allowed := c.TupleKey.Object == "platform:default" && fgaGrants[c.TupleKey.User][c.TupleKey.Relation]
				result[c.CorrelationID] = map[string]any{"allowed": allowed}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": result})
		default:
			http.NotFound(w, r)
		}
	})
	fgaSrv := httptest.NewServer(fgaMux)
	t.Cleanup(fgaSrv.Close)

	fgaSDK, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               fgaSrv.URL,
		StoreId:              "01HVMMBCMGZNT3SED4Z17ECXCA",
		AuthorizationModelId: "01HVMMBCMGZNT3SED4Z17ECXCB",
	})
	if err != nil {
		t.Fatalf("NewSdkClient: %v", err)
	}
	authorizer, err := openfga.NewDefault(fgaSDK)
	if err != nil {
		t.Fatalf("openfga.NewDefault: %v", err)
	}

	// 4. Assemble real Admin HTTP server (both /v1/admin/* Bearer routes with aud="admin" and /mcp Bearer routes).
	adminHTTP := httptest.NewUnstartedServer(nil)
	t.Cleanup(adminHTTP.Close)
	adminOrigin := "http://" + adminHTTP.Listener.Addr().String()
	logger := slog.New(slog.DiscardHandler)

	oidcCfg := &oidcpb.OIDCClient{
		Issuer:       proto.String(identitySrv.URL),
		ClientId:     proto.String("admin"),
		ClientSecret: proto.String(oidcClientSecret),
		HttpTimeout:  durationpb.New(5 * time.Second),
	}
	httpJWTAuthn := mustNewTestHTTPJWTAuthn(t, identitySrv.URL, oidcCfg)
	seedInit, err := biz.NewSeedInitializer(&adminconf.Admin{
		BootstrapAdminEmail: proto.String(adminBootstrapEml),
	}, stubUserRepo{}, stubSeedRepo{}, logger)
	if err != nil {
		t.Fatalf("NewSeedInitializer: %v", err)
	}
	accessUC, err := biz.NewAccessUsecase(authorizer, stubUserRepo{}, seedInit, logger)
	if err != nil {
		t.Fatalf("NewAccessUsecase: %v", err)
	}
	accessSvc, err := service.NewAccessService(accessUC)
	if err != nil {
		t.Fatalf("NewAccessService: %v", err)
	}
	userUC, _ := biz.NewUserUsecase(stubUserRepo{}, authorizer, logger)
	userSvc, _ := service.NewUserService(userUC)
	clientUC, _ := biz.NewOAuthClientUsecase(stubOAuthClientRepo{})
	oauthClientSvc, _ := service.NewOAuthClientService(clientUC)
	idpUC, _ := biz.NewIdentityProviderUsecase(stubIDPRepo{})
	idpSvc, _ := service.NewIdentityProviderService(idpUC)
	auditUC, _ := biz.NewAuditUsecase(stubAuditRepo{})
	auditSvc, _ := service.NewAuditService(auditUC)
	tenantUC, _ := biz.NewTenantUsecase(stubTenantRepo{})
	tenantSvc, _ := service.NewTenantService(tenantUC)

	recAuditor := &recordingAuditor{}
	mcpSrv := mustNewTestMCPServer(t, identitySrv.URL, adminOrigin, nil, recAuditor, authorizer, userSvc, oauthClientSvc, idpSvc, auditSvc, tenantSvc, logger)

	kratosHTTP, err := NewHTTPServer(
		&serverv1.Server{Http: &serverv1.Server_HTTP{Listen: &serverv1.Server_Listen{Timeout: durationpb.New(10 * time.Second)}}},
		nil,
		nil,
		httpJWTAuthn,
		recAuditor,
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
		t.Fatalf("NewHTTPServer: %v", err)
	}
	adminHTTP.Config.Handler = kratosHTTP
	adminHTTP.Start()

	// 5. RFC 9728 Protected Resource Metadata discovery -> AS discovery -> CIMD + PKCE + RFC 8707 exchange.
	mcpResourceURL := adminOrigin + "/mcp"
	probeResp, err := adminHTTP.Client().Post(mcpResourceURL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("unauthenticated probe error = %v", err)
	}
	_ = probeResp.Body.Close()
	if probeResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("probe status = %d, want 401", probeResp.StatusCode)
	}
	challenges, err := oauthex.ParseWWWAuthenticate(probeResp.Header.Values("WWW-Authenticate"))
	if err != nil || len(challenges) == 0 {
		t.Fatalf("ParseWWWAuthenticate: %v, %v", challenges, err)
	}
	prm, err := oauthex.GetProtectedResourceMetadata(context.Background(), challenges[0].Params["resource_metadata"], mcpResourceURL, adminHTTP.Client())
	if err != nil {
		t.Fatalf("GetProtectedResourceMetadata: %v", err)
	}
	// Also verify path-inserted /.well-known/oauth-protected-resource/mcp works per RFC 9728 §3.1.
	if _, err := oauthex.GetProtectedResourceMetadata(context.Background(), adminOrigin+"/.well-known/oauth-protected-resource/mcp", mcpResourceURL, adminHTTP.Client()); err != nil {
		t.Fatalf("path-inserted GetProtectedResourceMetadata: %v", err)
	}

	asResp, err := identitySrv.Client().Get(prm.AuthorizationServers[0] + "/.well-known/oauth-authorization-server")
	if err != nil {
		t.Fatalf("fetch AS metadata: %v", err)
	}
	var asMeta struct {
		AuthorizationEndpoint             string `json:"authorization_endpoint"`
		TokenEndpoint                     string `json:"token_endpoint"`
		ClientIDMetadataDocumentSupported bool   `json:"client_id_metadata_document_supported"`
	}
	_ = json.NewDecoder(asResp.Body).Decode(&asMeta)
	_ = asResp.Body.Close()
	if !asMeta.ClientIDMetadataDocumentSupported {
		t.Fatal("expected client_id_metadata_document_supported=true")
	}

	acquireMCPToken := func(userID string) string {
		verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		sum := sha256.Sum256([]byte(verifier))
		challenge := base64.RawURLEncoding.EncodeToString(sum[:])

		noRedirect := &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		authURL, _ := url.Parse(asMeta.AuthorizationEndpoint)
		q := authURL.Query()
		q.Set("response_type", "code")
		q.Set("client_id", cimdClientID)
		q.Set("redirect_uri", redirectURI)
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
		q.Set("state", "st-1")
		q.Set("resource", mcpResourceURL)
		q.Set("login_hint", userID)
		authURL.RawQuery = q.Encode()

		redirResp, err := noRedirect.Get(authURL.String())
		if err != nil {
			t.Fatalf("authorize GET: %v", err)
		}
		_ = redirResp.Body.Close()
		loc, err := url.Parse(redirResp.Header.Get("Location"))
		if err != nil || loc.Query().Get("code") == "" {
			t.Fatalf("authorize redirect Location = %q, err = %v", redirResp.Header.Get("Location"), err)
		}

		tokResp, err := identitySrv.Client().PostForm(asMeta.TokenEndpoint, url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {loc.Query().Get("code")},
			"client_id":     {cimdClientID},
			"redirect_uri":  {redirectURI},
			"code_verifier": {verifier},
			"resource":      {mcpResourceURL},
		})
		if err != nil {
			t.Fatalf("token POST: %v", err)
		}
		defer func() { _ = tokResp.Body.Close() }()
		var payload struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.NewDecoder(tokResp.Body).Decode(&payload)
		if payload.AccessToken == "" {
			t.Fatal("empty access_token")
		}
		return payload.AccessToken
	}

	adminToken := acquireMCPToken("usr_full_admin")
	auditorToken := acquireMCPToken("usr_auditor")
	tenantViewerToken := acquireMCPToken("usr_tenant_viewer")

	connectMCP := func(token string) *mcp.ClientSession {
		c := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1.0.0"}, nil)
		sess, connErr := c.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint: mcpResourceURL,
			HTTPClient: &http.Client{
				Transport: bearerTransport{base: http.DefaultTransport, token: token},
			},
		}, nil)
		if connErr != nil {
			t.Fatalf("mcp Connect: %v", connErr)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return sess
	}

	adminSess := connectMCP(adminToken)
	auditorSess := connectMCP(auditorToken)
	tenantViewerSess := connectMCP(tenantViewerToken)

	if gotInstr := adminSess.InitializeResult().Instructions; !strings.Contains(gotInstr, "lowerCamelCase") || !strings.Contains(gotInstr, "snake_case") || !strings.Contains(gotInstr, "organizations/{organization}") {
		t.Fatalf("MCP InitializeResult.Instructions = %q, want Admin calling conventions", gotInstr)
	}

	// 6. Role-filtered tools/list comparison: 40 tools for full admin, 4 for auditor, 7 for tenant viewer.
	adminTools, err := adminSess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("adminSess.ListTools: %v", err)
	}
	if len(adminTools.Tools) != 40 {
		t.Fatalf("full admin tool count = %d, want 40 (whoami + 12 user + 9 client + 7 idp + 3 audit + 8 tenant)", len(adminTools.Tools))
	}

	auditorTools, err := auditorSess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("auditorSess.ListTools: %v", err)
	}
	auditorToolNames := make([]string, 0, len(auditorTools.Tools))
	for _, tl := range auditorTools.Tools {
		auditorToolNames = append(auditorToolNames, tl.Name)
	}
	slices.Sort(auditorToolNames)
	wantAuditorTools := []string{"admin_get_event", "admin_list_events", "admin_list_services", "whoami"}
	if !slices.Equal(auditorToolNames, wantAuditorTools) {
		t.Fatalf("auditor tools = %v, want %v", auditorToolNames, wantAuditorTools)
	}

	tenantViewerTools, err := tenantViewerSess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tenantViewerSess.ListTools: %v", err)
	}
	tenantViewerToolNames := make([]string, 0, len(tenantViewerTools.Tools))
	for _, tl := range tenantViewerTools.Tools {
		tenantViewerToolNames = append(tenantViewerToolNames, tl.Name)
	}
	slices.Sort(tenantViewerToolNames)
	wantTenantViewerTools := []string{
		"admin_get_organization",
		"admin_get_project",
		"admin_list_organization_members",
		"admin_list_organizations",
		"admin_list_project_members",
		"admin_list_projects",
		"whoami",
	}
	if !slices.Equal(tenantViewerToolNames, wantTenantViewerTools) {
		t.Fatalf("tenant viewer tools = %v, want %v", tenantViewerToolNames, wantTenantViewerTools)
	}

	// 7. Read & write tools/call (including secret redaction in audit and one-time secret return).
	ctx := context.Background()
	rawPass := "TopSecretPass!2026"
	createUserRes, err := adminSess.CallTool(ctx, &mcp.CallToolParams{
		Name: "admin_create_user",
		Arguments: map[string]any{
			"user":     map[string]any{"email": "alice@plateau.local"},
			"password": rawPass,
		},
	})
	if err != nil || createUserRes.IsError {
		t.Fatalf("CallTool(admin_create_user) = %+v, %v", createUserRes, err)
	}

	updateUserRes, err := adminSess.CallTool(ctx, &mcp.CallToolParams{
		Name: "admin_update_user",
		Arguments: map[string]any{
			"user": map[string]any{
				"name":    "users/" + uuid.NewString(),
				"etag":    "etag-v1",
				"profile": map[string]any{"givenName": "Alice"},
			},
			"updateMask": "profile.givenName",
		},
	})
	if err != nil || updateUserRes.IsError {
		t.Fatalf("CallTool(admin_update_user partial with etag) = %+v, %v", updateUserRes, err)
	}

	badFilterRes, err := adminSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_list_users",
		Arguments: map[string]any{"filter": `displayName = "Alice"`},
	})
	if err != nil || !badFilterRes.IsError || !strings.Contains(badFilterRes.Content[0].(*mcp.TextContent).Text, "undeclared identifier 'displayName'") {
		t.Fatalf("CallTool(admin_list_users invalid filter) = %+v, %v; want preserved diagnostic message", badFilterRes, err)
	}

	createClientRes, err := adminSess.CallTool(ctx, &mcp.CallToolParams{
		Name: "admin_create_oauth_client",
		Arguments: map[string]any{
			"oauthClient": map[string]any{
				"displayName":             "CI Runner",
				"applicationType":         "APPLICATION_TYPE_WEB",
				"tokenEndpointAuthMethod": "TOKEN_ENDPOINT_AUTH_METHOD_CLIENT_SECRET_BASIC",
				"allowedGrantTypes":       []string{"client_credentials"},
			},
		},
	})
	if err != nil || createClientRes.IsError {
		t.Fatalf("CallTool(admin_create_oauth_client) = %+v, %v", createClientRes, err)
	}
	if !strings.Contains(createClientRes.Content[0].(*mcp.TextContent).Text, "one-time-plaintext-secret-xyz") {
		t.Fatalf("expected one-time plaintext clientSecret in tool output, got %s", createClientRes.Content[0].(*mcp.TextContent).Text)
	}

	listAuditRes, err := auditorSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_list_events",
		Arguments: map[string]any{"clientId": cimdClientID},
	})
	if err != nil || listAuditRes.IsError {
		t.Fatalf("CallTool(admin_list_events) = %+v, %v", listAuditRes, err)
	}

	// Tenant read & freeze/unfreeze tools (empty reason is allowed).
	listOrgsRes, err := tenantViewerSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_list_organizations",
		Arguments: map[string]any{},
	})
	if err != nil || listOrgsRes.IsError {
		t.Fatalf("CallTool(admin_list_organizations) = %+v, %v", listOrgsRes, err)
	}
	freezeRes, err := adminSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_freeze_organization",
		Arguments: map[string]any{"name": "organizations/org-1", "etag": "etag-1"},
	})
	if err != nil || freezeRes.IsError {
		t.Fatalf("CallTool(admin_freeze_organization empty reason) = %+v, %v", freezeRes, err)
	}
	unfreezeRes, err := adminSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_unfreeze_organization",
		Arguments: map[string]any{"name": "organizations/org-1", "etag": "etag-2"},
	})
	if err != nil || unfreezeRes.IsError {
		t.Fatalf("CallTool(admin_unfreeze_organization) = %+v, %v", unfreezeRes, err)
	}

	// 8. Direct call to unauthorized tool returns IsError=true PERMISSION_DENIED and emits denied audit event.
	deniedRes, err := auditorSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_delete_user",
		Arguments: map[string]any{"name": "users/" + uuid.NewString()},
	})
	if err != nil {
		t.Fatalf("CallTool(admin_delete_user) protocol error = %v", err)
	}
	if !deniedRes.IsError || !strings.Contains(deniedRes.Content[0].(*mcp.TextContent).Text, "PERMISSION_DENIED") {
		t.Fatalf("expected PERMISSION_DENIED tool error, got %+v", deniedRes)
	}

	deniedFreezeRes, err := tenantViewerSess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "admin_freeze_organization",
		Arguments: map[string]any{"name": "organizations/org-1"},
	})
	if err != nil || !deniedFreezeRes.IsError || !strings.Contains(deniedFreezeRes.Content[0].(*mcp.TextContent).Text, "PERMISSION_DENIED") {
		t.Fatalf("expected PERMISSION_DENIED for viewer freezing org, got %+v, %v", deniedFreezeRes, err)
	}

	// 9. Assert CloudEvents carry ExtClientID = cimdClientID, canonical resource metadata, and redact sensitive fields.
	events := recAuditor.snapshot()
	var sawCreateUser, sawDeniedDelete, sawFreezeOrg, sawDeniedFreeze bool
	for _, ev := range events {
		ext := ev.Extensions()
		switch ev.Subject() {
		case "/plateau.admin.v1.UserService/CreateUser":
			sawCreateUser = true
			if ext[audit.ExtClientID] != cimdClientID || ext[audit.ExtActorID] != "usr_full_admin" {
				t.Fatalf("CreateUser audit extensions = %+v", ext)
			}
			if strings.Contains(string(ev.Data()), rawPass) {
				t.Fatalf("CreateUser audit leaked plaintext password: %s", string(ev.Data()))
			}
		case "/plateau.admin.v1.UserService/DeleteUser":
			sawDeniedDelete = true
			if ev.Type() != audit.AuthzDeniedEventType || ext[audit.ExtClientID] != cimdClientID || ext[audit.ExtActorID] != "usr_auditor" {
				t.Fatalf("DeleteUser denied audit = type:%q ext:%+v", ev.Type(), ext)
			}
		case "/plateau.admin.v1.TenantService/FreezeOrganization":
			if ev.Type() == audit.AuthzDeniedEventType {
				sawDeniedFreeze = true
				if ext[audit.ExtActorID] != "usr_tenant_viewer" {
					t.Fatalf("FreezeOrganization denied audit actor = %v, want usr_tenant_viewer", ext[audit.ExtActorID])
				}
			} else {
				sawFreezeOrg = true
				if ext[audit.ExtClientID] != cimdClientID || ext[audit.ExtResourceType] != resourcemanagerv1.OrganizationResourceType || ext[audit.ExtResourceName] != "organizations/org-1" {
					t.Fatalf("FreezeOrganization audit extensions = %+v", ext)
				}
			}
		}
	}
	if !sawCreateUser || !sawDeniedDelete || !sawFreezeOrg || !sawDeniedFreeze {
		t.Fatalf("missing expected audit events: sawCreateUser=%v sawDeniedDelete=%v sawFreezeOrg=%v sawDeniedFreeze=%v total=%d", sawCreateUser, sawDeniedDelete, sawFreezeOrg, sawDeniedFreeze, len(events))
	}

	// 10. Strict dual-audience credential isolation:
	//     - MCP Bearer token (aud=<origin>/mcp) MUST be rejected by /v1/admin/* HTTP API endpoints (want aud="admin");
	//     - HTTP Bearer token (aud="admin") works on /v1/admin/access (200) MUST be rejected by /mcp (401);
	//     - Service JWT MUST be rejected by both /v1/admin/* and /mcp.
	browserReq, _ := http.NewRequest(http.MethodGet, adminOrigin+"/v1/admin/users", nil)
	browserReq.Header.Set("Authorization", "Bearer "+adminToken)
	browserResp, err := adminHTTP.Client().Do(browserReq)
	if err != nil {
		t.Fatalf("GET /v1/admin/users with MCP bearer error = %v", err)
	}
	_ = browserResp.Body.Close()
	if browserResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /v1/admin/users with MCP bearer status = %d, want 401", browserResp.StatusCode)
	}

	httpAdminToken := signAccessJWT(security.ActorTypeHuman, "usr_full_admin", "admin", "admin")
	httpAccessReq, _ := http.NewRequest(http.MethodGet, adminOrigin+"/v1/admin/access", nil)
	httpAccessReq.Header.Set("Authorization", "Bearer "+httpAdminToken)
	httpAccessResp, err := adminHTTP.Client().Do(httpAccessReq)
	if err != nil {
		t.Fatalf("GET /v1/admin/access with aud=admin bearer error = %v", err)
	}
	_ = httpAccessResp.Body.Close()
	if httpAccessResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/admin/access with aud=admin bearer status = %d, want 200", httpAccessResp.StatusCode)
	}

	wrongAudReq, _ := http.NewRequest(http.MethodPost, mcpResourceURL, strings.NewReader(`{}`))
	wrongAudReq.Header.Set("Authorization", "Bearer "+httpAdminToken)
	wrongAudResp, err := adminHTTP.Client().Do(wrongAudReq)
	if err != nil {
		t.Fatalf("POST /mcp with aud=admin token error = %v", err)
	}
	_ = wrongAudResp.Body.Close()
	if wrongAudResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /mcp with aud=admin token status = %d, want 401", wrongAudResp.StatusCode)
	}

	httpServiceToken := signAccessJWT(security.ActorTypeService, "admin", "admin", "admin")
	httpSvcReq, _ := http.NewRequest(http.MethodGet, adminOrigin+"/v1/admin/access", nil)
	httpSvcReq.Header.Set("Authorization", "Bearer "+httpServiceToken)
	httpSvcResp, err := adminHTTP.Client().Do(httpSvcReq)
	if err != nil {
		t.Fatalf("GET /v1/admin/access with service token error = %v", err)
	}
	_ = httpSvcResp.Body.Close()
	if httpSvcResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /v1/admin/access with service token status = %d, want 401", httpSvcResp.StatusCode)
	}

	serviceToken := signAccessJWT(security.ActorTypeService, "admin", "admin", mcpResourceURL)
	svcReq, _ := http.NewRequest(http.MethodPost, mcpResourceURL, strings.NewReader(`{}`))
	svcReq.Header.Set("Authorization", "Bearer "+serviceToken)
	svcResp, err := adminHTTP.Client().Do(svcReq)
	if err != nil {
		t.Fatalf("POST /mcp with service token error = %v", err)
	}
	_ = svcResp.Body.Close()
	if svcResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /mcp with service token status = %d, want 401", svcResp.StatusCode)
	}
}
