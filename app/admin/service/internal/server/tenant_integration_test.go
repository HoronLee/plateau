package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	jwtkeypb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/jwt/v1"
	oidcpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/data"
	entmodel "github.com/Servora-Kit/plateau/app/admin/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	authnjwt "github.com/Servora-Kit/plateau/security/authn/jwt"
	authnsession "github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	httpsession "github.com/Servora-Kit/plateau/security/session"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	kgrpc "github.com/go-kratos/kratos/v3/transport/grpc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeRMServer struct {
	resourcemanagerv1.UnimplementedOrganizationServiceServer
	resourcemanagerv1.UnimplementedProjectServiceServer
	resourcemanagerv1.UnimplementedMembershipServiceServer

	authorizer *openfga.Authorizer

	mu       sync.Mutex
	orgs     map[string]*resourcemanagerv1.Organization
	projects map[string]*resourcemanagerv1.Project
	orgMem   map[string][]*resourcemanagerv1.OrganizationMember
	projMem  map[string][]*resourcemanagerv1.ProjectMember
}

func (f *fakeRMServer) checkService(ctx context.Context, relation string) error {
	actor, ok := security.ActorFrom(ctx)
	if !ok || actor.Type != security.ActorTypeService {
		return resourcemanagerv1.ErrorOrganizationErrorReasonDownstreamUnavailable("missing service actor")
	}
	allowed, err := f.authorizer.Check(ctx, actor, relation, "platform", "default")
	if err != nil {
		return err
	}
	if !allowed {
		return securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("permission denied")
	}
	return nil
}

func (f *fakeRMServer) ListOrganizations(ctx context.Context, req *resourcemanagerv1.ListOrganizationsRequest) (*resourcemanagerv1.ListOrganizationsResponse, error) {
	if err := f.checkService(ctx, "service_read_resourcemanager"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*resourcemanagerv1.Organization, 0, len(f.orgs))
	for _, org := range f.orgs {
		if org.GetDeleteTime() != nil && !req.GetShowDeleted() {
			continue
		}
		out = append(out, proto.Clone(org).(*resourcemanagerv1.Organization))
	}
	slices.SortFunc(out, func(a, b *resourcemanagerv1.Organization) int {
		return strings.Compare(a.GetOrganizationId(), b.GetOrganizationId())
	})
	var total *int64
	if req.GetIncludeTotal() {
		n := int64(len(out))
		total = &n
	}
	return &resourcemanagerv1.ListOrganizationsResponse{
		Organizations: out,
		TotalSize:     total,
	}, nil
}

func (f *fakeRMServer) GetOrganization(ctx context.Context, req *resourcemanagerv1.GetOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	if err := f.checkService(ctx, "service_read_resourcemanager"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	org, ok := f.orgs[req.GetName()]
	if !ok {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonNotFound("organization not found")
	}
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (f *fakeRMServer) FreezeOrganization(ctx context.Context, req *resourcemanagerv1.FreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	if err := f.checkService(ctx, "service_manage_tenants"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	org, ok := f.orgs[req.GetName()]
	if !ok || org.GetDeleteTime() != nil {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonNotFound("organization not found")
	}
	if req.GetEtag() != "" && org.GetEtag() != req.GetEtag() {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonEtagMismatch("etag mismatch")
	}
	if org.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonInvalidState("organization is not active")
	}
	org.State = resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN
	org.FreezeReason = req.GetReason()
	org.Etag = org.Etag + "-f"
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (f *fakeRMServer) UnfreezeOrganization(ctx context.Context, req *resourcemanagerv1.UnfreezeOrganizationRequest) (*resourcemanagerv1.Organization, error) {
	if err := f.checkService(ctx, "service_manage_tenants"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	org, ok := f.orgs[req.GetName()]
	if !ok || org.GetDeleteTime() != nil {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonNotFound("organization not found")
	}
	if req.GetEtag() != "" && org.GetEtag() != req.GetEtag() {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonEtagMismatch("etag mismatch")
	}
	if org.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN {
		return nil, resourcemanagerv1.ErrorOrganizationErrorReasonInvalidState("organization is not frozen")
	}
	org.State = resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE
	org.FreezeReason = ""
	org.Etag = org.Etag + "-u"
	return proto.Clone(org).(*resourcemanagerv1.Organization), nil
}

func (f *fakeRMServer) ListProjects(ctx context.Context, req *resourcemanagerv1.ListProjectsRequest) (*resourcemanagerv1.ListProjectsResponse, error) {
	if err := f.checkService(ctx, "service_read_resourcemanager"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	org, ok := f.orgs[req.GetParent()]
	if !ok || (org.GetDeleteTime() != nil && !req.GetShowDeleted()) {
		return nil, resourcemanagerv1.ErrorProjectErrorReasonOrganizationNotFound("parent organization not found")
	}
	out := make([]*resourcemanagerv1.Project, 0)
	for _, proj := range f.projects {
		if proj.GetParent() != req.GetParent() {
			continue
		}
		if proj.GetDeleteTime() != nil && !req.GetShowDeleted() {
			continue
		}
		out = append(out, proto.Clone(proj).(*resourcemanagerv1.Project))
	}
	return &resourcemanagerv1.ListProjectsResponse{Projects: out}, nil
}

func (f *fakeRMServer) GetProject(ctx context.Context, req *resourcemanagerv1.GetProjectRequest) (*resourcemanagerv1.Project, error) {
	if err := f.checkService(ctx, "service_read_resourcemanager"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	proj, ok := f.projects[req.GetName()]
	if !ok {
		return nil, resourcemanagerv1.ErrorProjectErrorReasonNotFound("project not found")
	}
	return proto.Clone(proj).(*resourcemanagerv1.Project), nil
}

func (f *fakeRMServer) ListOrganizationMembers(ctx context.Context, req *resourcemanagerv1.ListOrganizationMembersRequest) (*resourcemanagerv1.ListOrganizationMembersResponse, error) {
	if err := f.checkService(ctx, "service_read_resourcemanager"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.orgs[req.GetParent()]; !ok {
		return nil, resourcemanagerv1.ErrorMembershipErrorReasonOrganizationNotFound("organization not found")
	}
	return &resourcemanagerv1.ListOrganizationMembersResponse{
		OrganizationMembers: slices.Clone(f.orgMem[req.GetParent()]),
	}, nil
}

func (f *fakeRMServer) ListProjectMembers(ctx context.Context, req *resourcemanagerv1.ListProjectMembersRequest) (*resourcemanagerv1.ListProjectMembersResponse, error) {
	if err := f.checkService(ctx, "service_read_resourcemanager"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.projects[req.GetParent()]; !ok {
		return nil, resourcemanagerv1.ErrorMembershipErrorReasonProjectNotFound("project not found")
	}
	return &resourcemanagerv1.ListProjectMembersResponse{
		ProjectMembers: slices.Clone(f.projMem[req.GetParent()]),
	}, nil
}

func TestAdminTenantOrchestrationEndToEndOverGRPC(t *testing.T) {
	t.Parallel()

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const keyID = "tenant-e2e-kid"
	const rmAudience = "https://rm.plateau.test"

	// 1. Minimal Identity OAuth2 server issuing multi-audience service tokens & JWKS.
	var identitySrv *httptest.Server
	identityMux := http.NewServeMux()
	identitySrv = httptest.NewServer(identityMux)
	t.Cleanup(identitySrv.Close)

	identityMux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 identitySrv.URL,
			"authorization_endpoint": identitySrv.URL + "/authorize",
			"token_endpoint":         identitySrv.URL + "/oauth/token",
			"jwks_uri":               identitySrv.URL + "/keys",
		})
	})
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
	identityMux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != oidcClientSecret {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, authnjwt.AccessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    identitySrv.URL,
				Subject:   "admin",
				Audience:  jwt.ClaimStrings{"identity", "audit", rmAudience},
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
				ID:        uuid.NewString(),
			},
			ClientID:  "admin",
			TokenUse:  "access",
			ActorType: security.ActorTypeService,
		})
		tok.Header["kid"] = keyID
		tok.Header["typ"] = "JWT"
		signed, signErr := tok.SignedString(rsaKey)
		if signErr != nil {
			t.Fatalf("SignedString: %v", signErr)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": signed,
			"token_type":   "Bearer",
			"expires_in":   600,
		})
	})

	// 2. Dynamic OpenFGA server covering both human & service:admin grants.
	var fgaMu sync.Mutex
	fgaGrants := map[string]map[string]bool{
		"user:usr_operator": {
			"access_admin":   true,
			"view_tenants":   true,
			"manage_tenants": true,
		},
		"user:usr_viewer": {
			"access_admin": true,
			"view_tenants": true,
		},
		"service:admin": {
			"service_read_resourcemanager": true,
			"service_manage_tenants":       true,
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
			fgaMu.Lock()
			allowed := body.TupleKey.Object == "platform:default" && fgaGrants[body.TupleKey.User][body.TupleKey.Relation]
			fgaMu.Unlock()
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
			fgaMu.Lock()
			for _, c := range body.Checks {
				allowed := c.TupleKey.Object == "platform:default" && fgaGrants[c.TupleKey.User][c.TupleKey.Relation]
				result[c.CorrelationID] = map[string]any{"allowed": allowed}
			}
			fgaMu.Unlock()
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
		t.Fatal(err)
	}
	authorizer, err := openfga.NewDefault(fgaSDK)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Start real Kratos gRPC server simulating resourcemanager.service with real Service JWT verification.
	rmJWTCfg := &jwtconfpb.JwtAuthnConfig{
		Issuer:   identitySrv.URL,
		Audience: rmAudience,
		Jwks:     &jwtkeypb.JWKS{Uri: identitySrv.URL + "/keys"},
	}
	rmAuthn, closeRMAuthn, err := authnjwt.NewDefault(rmJWTCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeRMAuthn)

	now := timestamppb.Now()
	rmImpl := &fakeRMServer{
		authorizer: authorizer,
		orgs: map[string]*resourcemanagerv1.Organization{
			"organizations/org-personal": {
				Name:           "organizations/org-personal",
				OrganizationId: "org-personal",
				Slug:           proto.String("alice-personal"),
				DisplayName:    proto.String("Alice Personal"),
				Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL,
				State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE,
				OwnerUserId:    "usr_alice",
				Etag:           "etag-p1",
				CreateTime:     now,
			},
			"organizations/org-deleted": {
				Name:           "organizations/org-deleted",
				OrganizationId: "org-deleted",
				Slug:           proto.String("archived-team"),
				DisplayName:    proto.String("Archived Team"),
				Kind:           resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_TEAM,
				State:          resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_DELETED,
				Etag:           "etag-d1",
				CreateTime:     now,
				DeleteTime:     now,
			},
		},
		projects: map[string]*resourcemanagerv1.Project{
			"projects/proj-1": {
				Name:        "projects/proj-1",
				ProjectId:   "proj-1",
				Parent:      "organizations/org-personal",
				Slug:        proto.String("web"),
				DisplayName: proto.String("Web App"),
				State:       resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE,
				Etag:        "petag-1",
				CreateTime:  now,
			},
			"projects/proj-del": {
				Name:        "projects/proj-del",
				ProjectId:   "proj-del",
				Parent:      "organizations/org-deleted",
				Slug:        proto.String("legacy"),
				DisplayName: proto.String("Legacy Project"),
				State:       resourcemanagerv1.ProjectState_PROJECT_STATE_DELETED,
				Etag:        "petag-2",
				CreateTime:  now,
				DeleteTime:  now,
			},
		},
		orgMem: map[string][]*resourcemanagerv1.OrganizationMember{
			"organizations/org-personal": {{
				Name:         "organizations/org-personal/members/usr_alice",
				Organization: "organizations/org-personal",
				UserId:       proto.String("usr_alice"),
				Role:         resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER.Enum(),
				CreateTime:   now,
			}},
		},
		projMem: map[string][]*resourcemanagerv1.ProjectMember{
			"projects/proj-1": {{
				Name:       "projects/proj-1/members/usr_alice",
				Project:    "projects/proj-1",
				UserId:     proto.String("usr_alice"),
				Role:       resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN.Enum(),
				CreateTime: now,
			}},
		},
	}

	rmListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rmGRPCAddr := rmListener.Addr().String()
	_ = rmListener.Close()

	logger := slog.New(slog.DiscardHandler)
	rmGRPC, err := svrgrpc.NewServer(
		svrgrpc.WithConfig(&corepb.Server_GRPC{
			Listen: &corepb.Server_Listen{Addr: proto.String(rmGRPCAddr), Timeout: durationpb.New(5 * time.Second)},
		}),
		svrgrpc.WithMiddleware(
			authnjwt.ServerFor[authnjwt.ServiceClaims](rmAuthn, security.WithRulesFuncs(resourcemanagerv1.AuthnRules)),
		),
		svrgrpc.WithServices(func(s *kgrpc.Server) {
			resourcemanagerv1.RegisterOrganizationServiceServer(s, rmImpl)
			resourcemanagerv1.RegisterProjectServiceServer(s, rmImpl)
			resourcemanagerv1.RegisterMembershipServiceServer(s, rmImpl)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = rmGRPC.Start(context.Background())
	}()
	t.Cleanup(func() {
		_ = rmGRPC.Stop(context.Background())
	})

	// Wait until gRPC port accepts connections.
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("tcp", rmGRPCAddr, 100*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rm gRPC server did not listen on %s", rmGRPCAddr)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 4. Assemble Admin HTTP server wired through real data.NewDialer + data.NewTenantRepo.
	adminHTTP := httptest.NewUnstartedServer(nil)
	t.Cleanup(adminHTTP.Close)
	adminOrigin := "http://" + adminHTTP.Listener.Addr().String()

	oidcCfg := &oidcpb.OIDCClient{
		Issuer:       proto.String(identitySrv.URL),
		ClientId:     proto.String("admin"),
		ClientSecret: proto.String(oidcClientSecret),
		RedirectUri:  adminOrigin + "/v1/admin/auth/callback",
		CookieSecret: oidcCookieSecret,
		Scopes:       []string{"openid", "profile", "email"},
		HttpTimeout:  durationpb.New(5 * time.Second),
	}
	dialCfg := &corepb.Data{
		Client: &corepb.Data_Client{
			Services: []*corepb.Data_Client_Service{
				{
					Name: "resourcemanager.service",
					Endpoints: []*corepb.Data_Client_Endpoint{
						{Protocol: "grpc", Endpoint: rmGRPCAddr, Timeout: durationpb.New(5 * time.Second)},
					},
				},
			},
		},
	}
	dialer, closeDialer, err := data.NewDialer(dialCfg, nil, nil, oidcCfg, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDialer)

	d, err := data.NewData(dialer, &entmodel.Client{}, fgaSDK)
	if err != nil {
		t.Fatal(err)
	}
	tenantRepo, err := data.NewTenantRepo(d)
	if err != nil {
		t.Fatal(err)
	}
	tenantUC, err := biz.NewTenantUsecase(tenantRepo)
	if err != nil {
		t.Fatal(err)
	}
	tenantSvc, err := service.NewTenantService(tenantUC)
	if err != nil {
		t.Fatal(err)
	}

	sessionMgr := scs.New()
	sessionMgr.Store = memstore.New()
	sessionMgr.Cookie.Name = "admin_session"
	sessionMgr.Cookie.Secure = false
	sessionAuthn, err := authnsession.NewUserAuthenticator(sessionMgr)
	if err != nil {
		t.Fatal(err)
	}

	authUC, err := biz.NewAuthUsecase(authorizer)
	if err != nil {
		t.Fatal(err)
	}
	seedInit, err := biz.NewSeedInitializer(&adminconf.Admin{BootstrapAdminEmail: proto.String(adminBootstrapEml)}, stubUserRepo{}, stubSeedRepo{}, logger)
	if err != nil {
		t.Fatal(err)
	}
	authSvc, err := service.NewAuthService(authUC, seedInit, oidcCfg, sessionMgr, logger)
	if err != nil {
		t.Fatal(err)
	}
	userUC, err := biz.NewUserUsecase(stubUserRepo{}, authorizer, logger)
	if err != nil {
		t.Fatal(err)
	}
	userSvc, err := service.NewUserService(userUC)
	if err != nil {
		t.Fatal(err)
	}
	clientUC, err := biz.NewOAuthClientUsecase(stubOAuthClientRepo{})
	if err != nil {
		t.Fatal(err)
	}
	oauthClientSvc, err := service.NewOAuthClientService(clientUC)
	if err != nil {
		t.Fatal(err)
	}
	idpUC, err := biz.NewIdentityProviderUsecase(stubIDPRepo{})
	if err != nil {
		t.Fatal(err)
	}
	idpSvc, err := service.NewIdentityProviderService(idpUC)
	if err != nil {
		t.Fatal(err)
	}
	auditUC, err := biz.NewAuditUsecase(stubAuditRepo{})
	if err != nil {
		t.Fatal(err)
	}
	auditSvc, err := service.NewAuditService(auditUC)
	if err != nil {
		t.Fatal(err)
	}

	recAuditor := &recordingAuditor{}
	mcpSrv := mustNewTestMCPServer(t, identitySrv.URL, adminOrigin, nil, recAuditor, authorizer, userSvc, oauthClientSvc, idpSvc, auditSvc, tenantSvc, logger)
	kratosHTTP, err := NewHTTPServer(
		&corepb.Server{Http: &corepb.Server_HTTP{Listen: &corepb.Server_Listen{Timeout: durationpb.New(10 * time.Second)}}},
		nil,
		&corepb.App{Name: "admin.service", Version: "test", ExternalUrl: adminOrigin},
		nil,
		sessionMgr,
		sessionAuthn,
		recAuditor,
		authorizer,
		authSvc,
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
	adminHTTP.Config.Handler = kratosHTTP
	adminHTTP.Start()

	mintFilter, err := httpsession.NewFilter(sessionMgr, httpsession.FilterConfig{
		PublicOrigin: adminOrigin,
		JSONPrefixes: []string{"/mint/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	mintSessionCookie := func(userID string) *http.Cookie {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, adminOrigin+"/mint/session", nil)
		mintFilter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := authnsession.SaveUser(r.Context(), sessionMgr, &identityv1.User{
				Name:   "users/" + userID,
				UserId: userID,
				Email:  proto.String(userID + "@plateau.test"),
			}); err != nil {
				t.Fatal(err)
			}
			w.WriteHeader(http.StatusNoContent)
		})).ServeHTTP(rec, req)
		cookie := cookieByName(rec.Result().Cookies(), "admin_session")
		if cookie == nil || cookie.Value == "" {
			t.Fatalf("failed to mint admin_session cookie for %s", userID)
		}
		return cookie
	}

	viewerCookie := mintSessionCookie("usr_viewer")
	operatorCookie := mintSessionCookie("usr_operator")

	// 5. Verify GetSession includes view_tenants & manage_tenants accurately per role.
	sessRes, sessRaw := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/auth/session", adminOrigin, "", operatorCookie)
	if sessRes.StatusCode != http.StatusOK {
		t.Fatalf("GetSession(operator) status=%d body=%s", sessRes.StatusCode, string(sessRaw))
	}
	sessPayload := new(adminv1.GetSessionResponse)
	if err := protojson.Unmarshal(sessRaw, sessPayload); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sessPayload.GetPermissions(), []string{"access_admin", "view_tenants", "manage_tenants"}) {
		t.Fatalf("operator permissions = %v", sessPayload.GetPermissions())
	}

	// 6. Read-only viewer can inspect organizations (active & deleted), projects, and members, but cannot freeze.
	listRes, listRaw := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations?include_total=true", adminOrigin, "", viewerCookie)
	if listRes.StatusCode != http.StatusOK {
		t.Fatalf("ListOrganizations(active) status=%d body=%s", listRes.StatusCode, string(listRaw))
	}
	activeList := new(adminv1.ListOrganizationsResponse)
	if err := protojson.Unmarshal(listRaw, activeList); err != nil {
		t.Fatal(err)
	}
	if len(activeList.GetOrganizations()) != 1 || activeList.GetOrganizations()[0].GetOrganizationId() != "org-personal" {
		t.Fatalf("active orgs = %+v", activeList.GetOrganizations())
	}

	allRes, allRaw := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations?show_deleted=true", adminOrigin, "", viewerCookie)
	if allRes.StatusCode != http.StatusOK {
		t.Fatalf("ListOrganizations(show_deleted) status=%d body=%s", allRes.StatusCode, string(allRaw))
	}
	allList := new(adminv1.ListOrganizationsResponse)
	if err := protojson.Unmarshal(allRaw, allList); err != nil {
		t.Fatal(err)
	}
	if len(allList.GetOrganizations()) != 2 {
		t.Fatalf("show_deleted org count = %d, want 2", len(allList.GetOrganizations()))
	}

	// Soft-deleted org project listing requires show_deleted=true (otherwise 404 ORGANIZATION_NOT_FOUND).
	delProjFailRes, _ := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations/org-deleted/projects", adminOrigin, "", viewerCookie)
	if delProjFailRes.StatusCode != http.StatusNotFound {
		t.Fatalf("ListProjects(deleted org without show_deleted) status=%d, want 404", delProjFailRes.StatusCode)
	}
	delProjOKRes, delProjRaw := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations/org-deleted/projects?show_deleted=true", adminOrigin, "", viewerCookie)
	if delProjOKRes.StatusCode != http.StatusOK || !strings.Contains(string(delProjRaw), "proj-del") {
		t.Fatalf("ListProjects(deleted org with show_deleted) status=%d body=%s", delProjOKRes.StatusCode, string(delProjRaw))
	}

	// Members read-only inspection.
	orgMemRes, orgMemRaw := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations/org-personal/members", adminOrigin, "", viewerCookie)
	if orgMemRes.StatusCode != http.StatusOK || !strings.Contains(string(orgMemRaw), "usr_alice") {
		t.Fatalf("ListOrganizationMembers status=%d body=%s", orgMemRes.StatusCode, string(orgMemRaw))
	}
	projMemRes, projMemRaw := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/projects/proj-1/members", adminOrigin, "", viewerCookie)
	if projMemRes.StatusCode != http.StatusOK || !strings.Contains(string(projMemRaw), "usr_alice") {
		t.Fatalf("ListProjectMembers status=%d body=%s", projMemRes.StatusCode, string(projMemRaw))
	}

	// Viewer lacks manage_tenants -> 403.
	viewerFreezeRes, _ := doJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", adminOrigin, `{"etag":"etag-p1"}`, viewerCookie)
	if viewerFreezeRes.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer FreezeOrganization status=%d, want 403", viewerFreezeRes.StatusCode)
	}

	// 7. Operator freezes personal org with empty reason (allowed), verifies ETag mismatch (409), invalid state (409), then unfreezes.
	staleRes, _ := doJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", adminOrigin, `{"etag":"wrong-etag"}`, operatorCookie)
	if staleRes.StatusCode != http.StatusConflict {
		t.Fatalf("FreezeOrganization(stale etag) status=%d, want 409", staleRes.StatusCode)
	}

	freezeRes, freezeRaw := doJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", adminOrigin, `{"etag":"etag-p1"}`, operatorCookie)
	if freezeRes.StatusCode != http.StatusOK {
		t.Fatalf("FreezeOrganization(empty reason) status=%d body=%s", freezeRes.StatusCode, string(freezeRaw))
	}
	frozenOrg := new(resourcemanagerv1.Organization)
	if err := protojson.Unmarshal(freezeRaw, frozenOrg); err != nil {
		t.Fatal(err)
	}
	if frozenOrg.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN || frozenOrg.GetFreezeReason() != "" {
		t.Fatalf("frozenOrg = %+v", frozenOrg)
	}

	repeatFreezeRes, _ := doJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", adminOrigin, `{"etag":"`+frozenOrg.GetEtag()+`","reason":"dup"}`, operatorCookie)
	if repeatFreezeRes.StatusCode != http.StatusConflict {
		t.Fatalf("repeat FreezeOrganization status=%d, want 409", repeatFreezeRes.StatusCode)
	}

	unfreezeRes, unfreezeRaw := doJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:unfreeze", adminOrigin, `{"etag":"`+frozenOrg.GetEtag()+`"}`, operatorCookie)
	if unfreezeRes.StatusCode != http.StatusOK {
		t.Fatalf("UnfreezeOrganization status=%d body=%s", unfreezeRes.StatusCode, string(unfreezeRaw))
	}
	activeOrg := new(resourcemanagerv1.Organization)
	if err := protojson.Unmarshal(unfreezeRaw, activeOrg); err != nil {
		t.Fatal(err)
	}
	if activeOrg.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE {
		t.Fatalf("activeOrg state = %v, want ACTIVE", activeOrg.GetState())
	}

	// 8. Revoking service:admin's service_manage_tenants isolates downstream 403 as 503 while preserving human session.
	fgaMu.Lock()
	fgaGrants["service:admin"]["service_manage_tenants"] = false
	fgaMu.Unlock()

	degradedRes, degradedRaw := doJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", adminOrigin, `{"reason":"risk"}`, operatorCookie)
	if degradedRes.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(degradedRaw), "ADMIN_TENANT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE") {
		t.Fatalf("revoked service perm status=%d body=%s, want 503 DOWNSTREAM_UNAVAILABLE", degradedRes.StatusCode, string(degradedRaw))
	}
	stillValidRes, _ := doJSON(t, http.MethodGet, adminOrigin+"/v1/admin/auth/session", adminOrigin, "", operatorCookie)
	if stillValidRes.StatusCode != http.StatusOK {
		t.Fatalf("human session must remain valid after downstream 503, got %d", stillValidRes.StatusCode)
	}
}
