package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"github.com/Servora-Kit/servora/transport/rules"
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

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	oidcpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/oidc/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/biz"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/admin/service/internal/data"
	"github.com/HoronLee/plateau/app/admin/service/internal/service"
	"github.com/HoronLee/plateau/security"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	securityerrorspb "github.com/Servora-Kit/servora/api/go/servora/security/errors/v1"
	jwtkeypb "github.com/Servora-Kit/servora/api/go/servora/security/jwt/v1"
	clientv1 "github.com/Servora-Kit/servora/api/go/servora/transport/client/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	svrgrpc "github.com/Servora-Kit/servora/transport/server/grpc"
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
	const rmAudience = "https://api.plateau.test"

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
			"projects/proj-1": {
				{
					Name:       "projects/proj-1/members/human-usr_alice",
					Project:    "projects/proj-1",
					ActorType:  resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN.Enum(),
					ActorId:    proto.String("usr_alice"),
					Roles:      []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN, resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
					CreateTime: now,
				},
				{
					Name:       "projects/proj-1/members/service_account-sa_01",
					Project:    "projects/proj-1",
					ActorType:  resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
					ActorId:    proto.String("sa_01"),
					Roles:      []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
					CreateTime: now,
				},
			},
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
		svrgrpc.WithConfig(&serverv1.Server_GRPC{
			Listen: &serverv1.Server_Listen{Addr: proto.String(rmGRPCAddr), Timeout: durationpb.New(5 * time.Second)},
		}),
		svrgrpc.WithMiddleware(
			authnjwt.ServerFor[authnjwt.ServiceClaims](rmAuthn, rules.WithFuncs(resourcemanagerv1.AuthnRules)),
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
		HttpTimeout:  durationpb.New(5 * time.Second),
	}
	dialCfg := &clientv1.Client{
		Services: []*clientv1.Client_Service{
			{
				Name: "resourcemanager.service",
				Endpoints: []*clientv1.Client_Endpoint{
					{Protocol: "grpc", Endpoint: rmGRPCAddr, Timeout: durationpb.New(5 * time.Second)},
				},
			},
		},
	}
	dialer, closeDialer, err := data.NewDialer(dialCfg, nil, nil, oidcCfg, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDialer)

	d, err := data.NewData(dialer, fgaSDK)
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

	httpJWTAuthn := mustNewTestHTTPJWTAuthn(t, identitySrv.URL, oidcCfg)
	seedInit, err := biz.NewSeedInitializer(&adminconf.Admin{BootstrapAdminEmail: proto.String(adminBootstrapEml)}, stubUserRepo{}, stubSeedRepo{}, logger)
	if err != nil {
		t.Fatal(err)
	}
	accessUC, err := biz.NewAccessUsecase(authorizer, stubUserRepo{}, seedInit, logger)
	if err != nil {
		t.Fatal(err)
	}
	accessSvc, err := service.NewAccessService(accessUC)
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
		t.Fatal(err)
	}
	adminHTTP.Config.Handler = kratosHTTP
	adminHTTP.Start()

	mintHumanJWT := func(userID string) string {
		nowTs := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, authnjwt.AccessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    identitySrv.URL,
				Subject:   userID,
				Audience:  jwt.ClaimStrings{"admin"},
				IssuedAt:  jwt.NewNumericDate(nowTs),
				ExpiresAt: jwt.NewNumericDate(nowTs.Add(10 * time.Minute)),
				ID:        uuid.NewString(),
			},
			ClientID:  "admin",
			TokenUse:  "access",
			ActorType: security.ActorTypeHuman,
		})
		tok.Header["kid"] = keyID
		tok.Header["typ"] = "JWT"
		signed, signErr := tok.SignedString(rsaKey)
		if signErr != nil {
			t.Fatal(signErr)
		}
		return signed
	}

	viewerToken := mintHumanJWT("usr_viewer")
	operatorToken := mintHumanJWT("usr_operator")

	// 5. Verify GetAccess includes view_tenants & manage_tenants accurately per role.
	sessRes, sessRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", operatorToken, "")
	if sessRes.StatusCode != http.StatusOK {
		t.Fatalf("GetAccess(operator) status=%d body=%s", sessRes.StatusCode, string(sessRaw))
	}
	sessPayload := new(adminv1.GetAccessResponse)
	if err := protojson.Unmarshal(sessRaw, sessPayload); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sessPayload.GetPermissions(), []string{"access_admin", "view_tenants", "manage_tenants"}) {
		t.Fatalf("operator permissions = %v", sessPayload.GetPermissions())
	}

	// 6. Read-only viewer can inspect organizations (active & deleted), projects, and members, but cannot freeze.
	listRes, listRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations?include_total=true", viewerToken, "")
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

	allRes, allRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations?show_deleted=true", viewerToken, "")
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
	delProjFailRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations/org-deleted/projects", viewerToken, "")
	if delProjFailRes.StatusCode != http.StatusNotFound {
		t.Fatalf("ListProjects(deleted org without show_deleted) status=%d, want 404", delProjFailRes.StatusCode)
	}
	delProjOKRes, delProjRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations/org-deleted/projects?show_deleted=true", viewerToken, "")
	if delProjOKRes.StatusCode != http.StatusOK || !strings.Contains(string(delProjRaw), "proj-del") {
		t.Fatalf("ListProjects(deleted org with show_deleted) status=%d body=%s", delProjOKRes.StatusCode, string(delProjRaw))
	}

	// Members read-only inspection.
	orgMemRes, orgMemRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/organizations/org-personal/members", viewerToken, "")
	if orgMemRes.StatusCode != http.StatusOK || !strings.Contains(string(orgMemRaw), "usr_alice") {
		t.Fatalf("ListOrganizationMembers status=%d body=%s", orgMemRes.StatusCode, string(orgMemRaw))
	}
	projMemRes, projMemRaw := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/projects/proj-1/members", viewerToken, "")
	if projMemRes.StatusCode != http.StatusOK {
		t.Fatalf("ListProjectMembers status=%d body=%s", projMemRes.StatusCode, string(projMemRaw))
	}
	projMemPayload := new(adminv1.ListProjectMembersResponse)
	if err := protojson.Unmarshal(projMemRaw, projMemPayload); err != nil {
		t.Fatal(err)
	}
	if len(projMemPayload.GetProjectMembers()) != 2 ||
		projMemPayload.GetProjectMembers()[0].GetActorId() != "usr_alice" ||
		projMemPayload.GetProjectMembers()[1].GetActorType() != resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT ||
		projMemPayload.GetProjectMembers()[1].GetActorId() != "sa_01" {
		t.Fatalf("unexpected ListProjectMembers payload = %+v", projMemPayload.GetProjectMembers())
	}

	// Viewer lacks manage_tenants -> 403.
	viewerFreezeRes, _ := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", viewerToken, `{"etag":"etag-p1"}`)
	if viewerFreezeRes.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer FreezeOrganization status=%d, want 403", viewerFreezeRes.StatusCode)
	}

	// 7. Operator freezes personal org with empty reason (allowed), verifies ETag mismatch (409), invalid state (409), then unfreezes.
	staleRes, _ := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", operatorToken, `{"etag":"wrong-etag"}`)
	if staleRes.StatusCode != http.StatusConflict {
		t.Fatalf("FreezeOrganization(stale etag) status=%d, want 409", staleRes.StatusCode)
	}

	freezeRes, freezeRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", operatorToken, `{"etag":"etag-p1"}`)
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

	repeatFreezeRes, _ := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", operatorToken, `{"etag":"`+frozenOrg.GetEtag()+`","reason":"dup"}`)
	if repeatFreezeRes.StatusCode != http.StatusConflict {
		t.Fatalf("repeat FreezeOrganization status=%d, want 409", repeatFreezeRes.StatusCode)
	}

	unfreezeRes, unfreezeRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:unfreeze", operatorToken, `{"etag":"`+frozenOrg.GetEtag()+`"}`)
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

	// 8. Revoking service:admin's service_manage_tenants isolates downstream 403 as 503 while preserving human access check.
	fgaMu.Lock()
	fgaGrants["service:admin"]["service_manage_tenants"] = false
	fgaMu.Unlock()

	degradedRes, degradedRaw := doAdminJSON(t, http.MethodPost, adminOrigin+"/v1/admin/organizations/org-personal:freeze", operatorToken, `{"reason":"risk"}`)
	if degradedRes.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(degradedRaw), "ADMIN_TENANT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE") {
		t.Fatalf("revoked service perm status=%d body=%s, want 503 DOWNSTREAM_UNAVAILABLE", degradedRes.StatusCode, string(degradedRaw))
	}
	stillValidRes, _ := doAdminJSON(t, http.MethodGet, adminOrigin+"/v1/admin/access", operatorToken, "")
	if stillValidRes.StatusCode != http.StatusOK {
		t.Fatalf("human JWT access must remain valid after downstream 503, got %d", stillValidRes.StatusCode)
	}
}
