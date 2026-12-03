package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	resourcemanagerv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	jwtkeypb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/jwt/v1"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/biz"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data"
	entmodel "github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/data/ent/projectmember"
	"github.com/Servora-Kit/plateau/app/resourcemanager/service/internal/service"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	authnjwt "github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	securityjwt "github.com/Servora-Kit/plateau/security/jwt"
	corepb "github.com/Servora-Kit/servora/api/gen/go/servora/core/v1"
	jwtlib "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	fgasdk "github.com/openfga/go-sdk"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
)

const (
	testIssuer   = "https://id.plateau.test"
	testAudience = "https://rm.plateau.test"
	testStoreID  = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	testModelID  = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
)

type fgaTuple struct {
	User     string `json:"user"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

// fakeOpenFGAServer evaluates platform.fga + resourcemanager.fga and enforces OpenFGA write conflict semantics.
type fakeOpenFGAServer struct {
	mu     sync.RWMutex
	tuples map[fgaTuple]struct{}
	srv    *httptest.Server
	client *fgaclient.OpenFgaClient
}

func newFakeOpenFGAServer(t *testing.T, seed ...fgaTuple) *fakeOpenFGAServer {
	t.Helper()
	f := &fakeOpenFGAServer{
		tuples: make(map[fgaTuple]struct{}, len(seed)),
	}
	for _, tp := range seed {
		f.tuples[tp] = struct{}{}
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handleHTTP))
	t.Cleanup(f.srv.Close)

	cli, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               f.srv.URL,
		StoreId:              testStoreID,
		AuthorizationModelId: testModelID,
		RetryParams:          &fgasdk.RetryParams{MaxRetry: 1, MinWaitInMs: 1},
	})
	if err != nil {
		t.Fatalf("NewSdkClient: %v", err)
	}
	f.client = cli
	return f
}

func (f *fakeOpenFGAServer) hasDirectLocked(user, rel, obj string) bool {
	_, ok := f.tuples[fgaTuple{User: user, Relation: rel, Object: obj}]
	return ok
}

func (f *fakeOpenFGAServer) hasTuple(user, rel, obj string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.hasDirectLocked(user, rel, obj)
}

func (f *fakeOpenFGAServer) evalPlatformLocked(user, rel, platObj string) bool {
	switch rel {
	case "super_admin":
		return f.hasDirectLocked(user, "super_admin", platObj)
	case "operator":
		return f.hasDirectLocked(user, "operator", platObj) || f.evalPlatformLocked(user, "super_admin", platObj)
	case "access_admin", "manage_users", "read_audit", "view_tenants", "manage_tenants":
		return f.evalPlatformLocked(user, "operator", platObj)
	case "expunge_users", "manage_clients", "manage_idps":
		return f.evalPlatformLocked(user, "super_admin", platObj)
	case "service_manage_users",
		"service_expunge_users",
		"service_manage_clients",
		"service_manage_idps",
		"service_read_audit",
		"service_read_resourcemanager",
		"service_manage_tenants":
		return f.hasDirectLocked(user, rel, platObj)
	default:
		return false
	}
}

func (f *fakeOpenFGAServer) evalOrgLocked(user, rel, orgObj string) bool {
	switch rel {
	case "owner":
		return f.hasDirectLocked(user, "owner", orgObj)
	case "admin":
		return f.hasDirectLocked(user, "admin", orgObj) || f.evalOrgLocked(user, "owner", orgObj)
	case "member":
		return f.hasDirectLocked(user, "member", orgObj) || f.evalOrgLocked(user, "admin", orgObj)
	case "platform_viewer":
		for tp := range f.tuples {
			if tp.Object == orgObj && tp.Relation == "platform" && f.evalPlatformLocked(user, "view_tenants", tp.User) {
				return true
			}
		}
		return false
	case "can_view":
		return f.evalOrgLocked(user, "member", orgObj)
	case "can_inspect":
		return f.evalOrgLocked(user, "member", orgObj) || f.evalOrgLocked(user, "platform_viewer", orgObj)
	case "can_manage", "can_manage_members", "can_create_project":
		return f.evalOrgLocked(user, "admin", orgObj)
	case "can_delete":
		return f.evalOrgLocked(user, "owner", orgObj)
	case "can_freeze":
		for tp := range f.tuples {
			if tp.Object == orgObj && tp.Relation == "platform" && f.evalPlatformLocked(user, "manage_tenants", tp.User) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (f *fakeOpenFGAServer) evalProjectLocked(user, rel, projObj string) bool {
	switch rel {
	case "admin":
		if f.hasDirectLocked(user, "admin", projObj) {
			return true
		}
		for tp := range f.tuples {
			if tp.Object == projObj && tp.Relation == "organization" && f.evalOrgLocked(user, "admin", tp.User) {
				return true
			}
		}
		return false
	case "editor":
		return f.hasDirectLocked(user, "editor", projObj) || f.evalProjectLocked(user, "admin", projObj)
	case "viewer":
		return f.hasDirectLocked(user, "viewer", projObj) || f.evalProjectLocked(user, "editor", projObj)
	case "can_view":
		return f.evalProjectLocked(user, "viewer", projObj)
	case "can_inspect":
		if f.evalProjectLocked(user, "viewer", projObj) {
			return true
		}
		for tp := range f.tuples {
			if tp.Object == projObj && tp.Relation == "organization" && f.evalOrgLocked(user, "platform_viewer", tp.User) {
				return true
			}
		}
		return false
	case "can_edit":
		return f.evalProjectLocked(user, "editor", projObj)
	case "can_admin", "can_manage_members", "can_delete":
		return f.evalProjectLocked(user, "admin", projObj)
	default:
		return false
	}
}

func (f *fakeOpenFGAServer) evalLocked(user, rel, obj string) bool {
	switch {
	case strings.HasPrefix(obj, "platform:"):
		return f.evalPlatformLocked(user, rel, obj)
	case strings.HasPrefix(obj, "organization:"):
		return f.evalOrgLocked(user, rel, obj)
	case strings.HasPrefix(obj, "project:"):
		return f.evalProjectLocked(user, rel, obj)
	default:
		return false
	}
}

func (f *fakeOpenFGAServer) listObjectsLocked(user, rel, objType string) []string {
	prefix := objType + ":"
	candidates := make(map[string]struct{})
	for tp := range f.tuples {
		if strings.HasPrefix(tp.Object, prefix) {
			candidates[tp.Object] = struct{}{}
		}
		if strings.HasPrefix(tp.User, prefix) {
			candidates[tp.User] = struct{}{}
		}
	}
	out := make([]string, 0, len(candidates))
	for obj := range candidates {
		if f.evalLocked(user, rel, obj) {
			out = append(out, obj)
		}
	}
	slices.Sort(out)
	return out
}

func (f *fakeOpenFGAServer) handleHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/write"):
		var body struct {
			Writes *struct {
				TupleKeys   []fgaTuple `json:"tuple_keys"`
				OnDuplicate string     `json:"on_duplicate"`
			} `json:"writes"`
			Deletes *struct {
				TupleKeys []fgaTuple `json:"tuple_keys"`
				OnMissing string     `json:"on_missing"`
			} `json:"deletes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "invalid_json", "message": err.Error()})
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()

		deleteSet := make(map[fgaTuple]struct{})
		if body.Deletes != nil {
			ignoreMissing := body.Deletes.OnMissing == "ignore"
			for _, del := range body.Deletes.TupleKeys {
				if _, exists := f.tuples[del]; !exists && !ignoreMissing {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]string{
						"code":    "write_failed_due_to_invalid_input",
						"message": "cannot delete a tuple which does not exist",
					})
					return
				}
				deleteSet[del] = struct{}{}
			}
		}
		if body.Writes != nil {
			ignoreDuplicate := body.Writes.OnDuplicate == "ignore"
			for _, wr := range body.Writes.TupleKeys {
				_, exists := f.tuples[wr]
				_, beingDeleted := deleteSet[wr]
				if exists && !beingDeleted && !ignoreDuplicate {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]string{
						"code":    "write_failed_due_to_invalid_input",
						"message": "cannot write a tuple which already exists",
					})
					return
				}
			}
		}
		for del := range deleteSet {
			delete(f.tuples, del)
		}
		if body.Writes != nil {
			for _, wr := range body.Writes.TupleKeys {
				f.tuples[wr] = struct{}{}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{})

	case strings.HasSuffix(r.URL.Path, "/batch-check"):
		var body struct {
			Checks []struct {
				TupleKey      fgaTuple `json:"tuple_key"`
				CorrelationID string   `json:"correlation_id"`
			} `json:"checks"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.RLock()
		res := make(map[string]map[string]bool, len(body.Checks))
		for _, item := range body.Checks {
			res[item.CorrelationID] = map[string]bool{
				"allowed": f.evalLocked(item.TupleKey.User, item.TupleKey.Relation, item.TupleKey.Object),
			}
		}
		f.mu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"result": res})

	case strings.HasSuffix(r.URL.Path, "/check"):
		var body struct {
			TupleKey fgaTuple `json:"tuple_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.RLock()
		allowed := f.evalLocked(body.TupleKey.User, body.TupleKey.Relation, body.TupleKey.Object)
		f.mu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"allowed": allowed})

	case strings.HasSuffix(r.URL.Path, "/list-objects"):
		var body struct {
			Type     string `json:"type"`
			Relation string `json:"relation"`
			User     string `json:"user"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.RLock()
		objects := f.listObjectsLocked(body.User, body.Relation, body.Type)
		f.mu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string][]string{"objects": objects})

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type apiErrorBody struct {
	Code    int    `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type rmTestHarness struct {
	t          *testing.T
	httpBase   string
	httpClient *http.Client
	orgGRPC    resourcemanagerv1.OrganizationServiceClient
	projGRPC   resourcemanagerv1.ProjectServiceClient
	memberGRPC resourcemanagerv1.MembershipServiceClient
	signer     *securityjwt.Signer
	fga        *fakeOpenFGAServer
	authorizer *openfga.Authorizer
	ent        *entmodel.Client
}

func newRMTestHarness(t *testing.T) *rmTestHarness {
	t.Helper()
	ctx := t.Context()

	// 1. In-memory SQLite Ent client.
	dbName := "rm_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	drv, err := entsql.Open("sqlite3", fmt.Sprintf("file:%s?mode=memory&cache=shared&_fk=1", dbName))
	if err != nil {
		t.Fatalf("open sqlite driver: %v", err)
	}
	entClient := entmodel.NewClient(entmodel.Driver(drv))
	if err := entClient.Schema.Create(ctx); err != nil {
		_ = entClient.Close()
		t.Fatalf("ent Schema.Create: %v", err)
	}
	t.Cleanup(func() { _ = entClient.Close() })

	// 2. Local in-process OpenFGA fake server with platform operator & service seed tuples.
	fga := newFakeOpenFGAServer(
		t,
		fgaTuple{User: "user:platform-ops", Relation: "operator", Object: "platform:default"},
		fgaTuple{User: "service:reader-svc", Relation: "service_read_resourcemanager", Object: "platform:default"},
		fgaTuple{User: "service:admin-svc", Relation: "service_read_resourcemanager", Object: "platform:default"},
		fgaTuple{User: "service:admin-svc", Relation: "service_manage_tenants", Object: "platform:default"},
	)
	authorizer, err := openfga.NewDefault(fga.client)
	if err != nil {
		t.Fatalf("openfga.NewDefault: %v", err)
	}

	// 3. Test RSA key pair + real security/jwt Verifier & security/authn/jwt Authenticator.
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(privKey),
	})
	signer, err := securityjwt.NewSigner(privPEM)
	if err != nil {
		t.Fatalf("securityjwt.NewSigner: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	pubPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubDER,
	}))
	verifier, err := securityjwt.NewFromConfig([]*jwtkeypb.VerificationKey{
		{
			Kid: signer.KID(),
			Source: &jwtkeypb.VerificationKey_PublicKeyPem{
				PublicKeyPem: pubPEM,
			},
		},
	})
	if err != nil {
		t.Fatalf("securityjwt.NewFromConfig: %v", err)
	}
	jwtAuthn, cleanupJWT, err := authnjwt.New(
		ctx,
		&jwtconfpb.JwtAuthnConfig{
			Issuer:   testIssuer,
			Audience: testAudience,
		},
		authnjwt.WithVerifier(verifier),
	)
	if err != nil {
		t.Fatalf("authnjwt.New: %v", err)
	}
	t.Cleanup(cleanupJWT)

	// 4. Wire data -> biz -> service -> HTTP & gRPC servers on ephemeral 127.0.0.1:0 ports.
	d, err := data.NewData(entClient, fga.client)
	if err != nil {
		t.Fatalf("data.NewData: %v", err)
	}
	authzRepo, err := data.NewAuthzRepo(d)
	if err != nil {
		t.Fatalf("data.NewAuthzRepo: %v", err)
	}
	orgRepo, err := data.NewOrganizationRepo(d)
	if err != nil {
		t.Fatalf("data.NewOrganizationRepo: %v", err)
	}
	projRepo, err := data.NewProjectRepo(d)
	if err != nil {
		t.Fatalf("data.NewProjectRepo: %v", err)
	}
	memberRepo, err := data.NewMembershipRepo(d)
	if err != nil {
		t.Fatalf("data.NewMembershipRepo: %v", err)
	}

	orgUC, err := biz.NewOrganizationUsecase(orgRepo, authzRepo, authorizer)
	if err != nil {
		t.Fatalf("biz.NewOrganizationUsecase: %v", err)
	}
	projUC, err := biz.NewProjectUsecase(projRepo, orgRepo, authzRepo, authorizer)
	if err != nil {
		t.Fatalf("biz.NewProjectUsecase: %v", err)
	}
	memberUC, err := biz.NewMembershipUsecase(memberRepo, orgRepo, projRepo, authzRepo, authorizer)
	if err != nil {
		t.Fatalf("biz.NewMembershipUsecase: %v", err)
	}

	orgSvc, err := service.NewOrganizationService(orgUC)
	if err != nil {
		t.Fatalf("service.NewOrganizationService: %v", err)
	}
	projSvc, err := service.NewProjectService(projUC)
	if err != nil {
		t.Fatalf("service.NewProjectService: %v", err)
	}
	memberSvc, err := service.NewMembershipService(memberUC)
	if err != nil {
		t.Fatalf("service.NewMembershipService: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditor := audit.Noop()
	srvCfg := &corepb.Server{
		Http: &corepb.Server_HTTP{
			Listen: &corepb.Server_Listen{
				Addr:    proto.String("127.0.0.1:0"),
				Timeout: durationpb.New(10 * time.Second),
			},
		},
		Grpc: &corepb.Server_GRPC{
			Listen: &corepb.Server_Listen{
				Addr:    proto.String("127.0.0.1:0"),
				Timeout: durationpb.New(10 * time.Second),
			},
		},
	}

	hs, err := NewHTTPServer(srvCfg, &corepb.Observability{}, nil, jwtAuthn, auditor, authorizer, orgSvc, projSvc, memberSvc, logger)
	if err != nil {
		t.Fatalf("NewHTTPServer: %v", err)
	}
	httpEndpoint, err := hs.Endpoint()
	if err != nil {
		t.Fatalf("hs.Endpoint: %v", err)
	}

	gs, err := NewGRPCServer(srvCfg, &corepb.Observability{}, nil, jwtAuthn, auditor, authorizer, orgSvc, projSvc, memberSvc, logger)
	if err != nil {
		t.Fatalf("NewGRPCServer: %v", err)
	}
	grpcEndpoint, err := gs.Endpoint()
	if err != nil {
		t.Fatalf("gs.Endpoint: %v", err)
	}

	srvCtx, cancelSrv := context.WithCancel(context.Background())
	httpDone := make(chan struct{})
	go func() {
		defer close(httpDone)
		_ = hs.Start(srvCtx)
	}()
	grpcDone := make(chan struct{})
	go func() {
		defer close(grpcDone)
		_ = gs.Start(srvCtx)
	}()
	t.Cleanup(func() {
		_ = hs.Stop(context.Background())
		_ = gs.Stop(context.Background())
		cancelSrv()
		<-httpDone
		<-grpcDone
	})

	conn, err := grpc.NewClient(grpcEndpoint.Host, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return &rmTestHarness{
		t:          t,
		httpBase:   strings.TrimRight(httpEndpoint.String(), "/"),
		httpClient: &http.Client{Timeout: 5 * time.Second},
		orgGRPC:    resourcemanagerv1.NewOrganizationServiceClient(conn),
		projGRPC:   resourcemanagerv1.NewProjectServiceClient(conn),
		memberGRPC: resourcemanagerv1.NewMembershipServiceClient(conn),
		signer:     signer,
		fga:        fga,
		authorizer: authorizer,
		ent:        entClient,
	}
}

func (h *rmTestHarness) humanToken(userID string) string {
	h.t.Helper()
	now := time.Now()
	tok, err := h.signer.Sign(&authnjwt.HumanClaims{
		AccessClaims: authnjwt.AccessClaims{
			RegisteredClaims: jwtlib.RegisteredClaims{
				Issuer:    testIssuer,
				Subject:   userID,
				Audience:  jwtlib.ClaimStrings{testAudience},
				ExpiresAt: jwtlib.NewNumericDate(now.Add(5 * time.Minute)),
				IssuedAt:  jwtlib.NewNumericDate(now),
				ID:        uuid.NewString(),
			},
			ClientID:  "console-web",
			TokenUse:  "access",
			ActorType: security.ActorTypeHuman,
		},
	})
	if err != nil {
		h.t.Fatalf("sign human token(%s): %v", userID, err)
	}
	return tok
}

func (h *rmTestHarness) serviceToken(clientID string) string {
	h.t.Helper()
	now := time.Now()
	tok, err := h.signer.Sign(&authnjwt.ServiceClaims{
		AccessClaims: authnjwt.AccessClaims{
			RegisteredClaims: jwtlib.RegisteredClaims{
				Issuer:    testIssuer,
				Subject:   clientID,
				Audience:  jwtlib.ClaimStrings{testAudience},
				ExpiresAt: jwtlib.NewNumericDate(now.Add(5 * time.Minute)),
				IssuedAt:  jwtlib.NewNumericDate(now),
				ID:        uuid.NewString(),
			},
			ClientID:  clientID,
			TokenUse:  "access",
			ActorType: security.ActorTypeService,
		},
	})
	if err != nil {
		h.t.Fatalf("sign service token(%s): %v", clientID, err)
	}
	return tok
}

func (h *rmTestHarness) grpcCtx(token string) context.Context {
	return metadata.AppendToOutgoingContext(h.t.Context(), "authorization", "Bearer "+token)
}

func (h *rmTestHarness) doHTTP(method, path, token string, body any) (int, []byte) {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			reader = strings.NewReader(v)
		case proto.Message:
			raw, err := protojson.Marshal(v)
			if err != nil {
				h.t.Fatalf("protojson.Marshal: %v", err)
			}
			reader = bytes.NewReader(raw)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				h.t.Fatalf("json.Marshal: %v", err)
			}
			reader = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequestWithContext(h.t.Context(), method, h.httpBase+path, reader)
	if err != nil {
		h.t.Fatalf("NewRequest(%s %s): %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		h.t.Fatalf("HTTP %s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatalf("read response body: %v", err)
	}
	return resp.StatusCode, raw
}

func (h *rmTestHarness) mustHTTPProto(method, path, token string, body any, out proto.Message) {
	h.t.Helper()
	statusCode, raw := h.doHTTP(method, path, token, body)
	if statusCode != http.StatusOK {
		h.t.Fatalf("HTTP %s %s status=%d want=200 body=%s", method, path, statusCode, string(raw))
	}
	if out != nil {
		if err := protojson.Unmarshal(raw, out); err != nil {
			h.t.Fatalf("protojson.Unmarshal(%s %s): %v body=%s", method, path, err, string(raw))
		}
	}
}

func (h *rmTestHarness) expectHTTPError(method, path, token string, body any, wantStatus int, wantReason string) {
	h.t.Helper()
	statusCode, raw := h.doHTTP(method, path, token, body)
	if statusCode != wantStatus {
		h.t.Fatalf("HTTP %s %s status=%d want=%d body=%s", method, path, statusCode, wantStatus, string(raw))
	}
	if wantReason != "" {
		var errBody apiErrorBody
		if err := json.Unmarshal(raw, &errBody); err != nil {
			h.t.Fatalf("decode error JSON(%s %s): %v body=%s", method, path, err, string(raw))
		}
		if errBody.Reason != wantReason {
			h.t.Fatalf("HTTP %s %s reason=%q want=%q body=%s", method, path, errBody.Reason, wantReason, string(raw))
		}
	}
}

func (h *rmTestHarness) createTeamOrg(token, slug, displayName, desc string) *resourcemanagerv1.Organization {
	h.t.Helper()
	payload := &resourcemanagerv1.Organization{
		Slug:        proto.String(slug),
		DisplayName: proto.String(displayName),
	}
	if desc != "" {
		payload.Description = proto.String(desc)
	}
	out := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/organizations", token, payload, out)
	return out
}

func (h *rmTestHarness) createProject(token, orgName, slug, displayName, desc string) *resourcemanagerv1.Project {
	h.t.Helper()
	payload := &resourcemanagerv1.Project{
		Slug:        proto.String(slug),
		DisplayName: proto.String(displayName),
	}
	if desc != "" {
		payload.Description = proto.String(desc)
	}
	out := new(resourcemanagerv1.Project)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+orgName+"/projects", token, payload, out)
	return out
}

func (h *rmTestHarness) addOrgMember(token, orgName, userID string, role resourcemanagerv1.OrganizationRole) *resourcemanagerv1.OrganizationMember {
	h.t.Helper()
	out := new(resourcemanagerv1.OrganizationMember)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+orgName+"/members",
		token,
		&resourcemanagerv1.OrganizationMember{
			UserId: proto.String(userID),
			Role:   role.Enum(),
		},
		out,
	)
	return out
}

func (h *rmTestHarness) addProjectMember(token, projName, userID string, role resourcemanagerv1.ProjectRole) *resourcemanagerv1.ProjectMember {
	h.t.Helper()
	out := new(resourcemanagerv1.ProjectMember)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+projName+"/members",
		token,
		&resourcemanagerv1.ProjectMember{
			UserId: proto.String(userID),
			Role:   role.Enum(),
		},
		out,
	)
	return out
}

// TestEnsurePersonalOrganizationLifecycle covers C2-AC3(a):
// idempotent EnsurePersonalOrganization, PERSONAL_IMMUTABLE delete protection,
// PERSONAL_ORGANIZATION_IMMUTABLE member protection, and gRPC service rejection.
func TestEnsurePersonalOrganizationLifecycle(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")

	first := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/organizations:ensurePersonal",
		aliceTok,
		&resourcemanagerv1.EnsurePersonalOrganizationRequest{DisplayName: proto.String("Alice Space")},
		first,
	)
	if first.GetKind() != resourcemanagerv1.OrganizationKind_ORGANIZATION_KIND_PERSONAL ||
		first.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE ||
		first.GetOwnerUserId() != "alice" ||
		first.GetDisplayName() != "Alice Space" {
		t.Fatalf("unexpected personal org: %+v", first)
	}

	// Repeat call is idempotent and returns the exact same organization.
	second := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/organizations:ensurePersonal",
		aliceTok,
		&resourcemanagerv1.EnsurePersonalOrganizationRequest{DisplayName: proto.String("Ignored Name")},
		second,
	)
	if second.GetOrganizationId() != first.GetOrganizationId() || second.GetName() != first.GetName() {
		t.Fatalf("EnsurePersonalOrganization not idempotent: first=%s second=%s", first.GetName(), second.GetName())
	}

	// Personal organization cannot be deleted.
	h.expectHTTPError(
		http.MethodDelete,
		"/v1/resourcemanager/"+first.GetName(),
		aliceTok,
		nil,
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_PERSONAL_IMMUTABLE.String(),
	)

	// Personal organization cannot accept team members.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+first.GetName()+"/members",
		aliceTok,
		&resourcemanagerv1.OrganizationMember{
			UserId: proto.String("bob"),
			Role:   resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER.Enum(),
		},
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_PERSONAL_ORGANIZATION_IMMUTABLE.String(),
	)

	// Service actor on gRPC cannot invoke EnsurePersonalOrganization.
	_, err := h.orgGRPC.EnsurePersonalOrganization(
		h.grpcCtx(h.serviceToken("admin-svc")),
		&resourcemanagerv1.EnsurePersonalOrganizationRequest{},
	)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("service EnsurePersonalOrganization code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
}

// TestTeamOrganizationCRUDSoftDeleteAndVisibility covers C2-AC3(b):
// create, get, cross-org isolation, list pagination, update_mask + etag + clearing optional description,
// soft delete blocked by active projects, show_deleted visibility split, and undelete.
func TestTeamOrganizationCRUDSoftDeleteAndVisibility(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	charlieTok := h.humanToken("charlie")
	daveTok := h.humanToken("dave")
	opsTok := h.humanToken("platform-ops")

	orgA := h.createTeamOrg(aliceTok, "acme-corp", "Acme Corp", "Initial description")
	orgA2 := h.createTeamOrg(aliceTok, "acme-labs", "Acme Labs", "")
	orgB := h.createTeamOrg(charlieTok, "beta-corp", "Beta Corp", "")

	// Duplicate active slug rejected.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/organizations",
		aliceTok,
		&resourcemanagerv1.Organization{Slug: proto.String("acme-corp"), DisplayName: proto.String("Dup")},
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_SLUG_ALREADY_EXISTS.String(),
	)

	// Cross-org isolation on GetOrganization.
	gotA := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName(), aliceTok, nil, gotA)
	if gotA.GetDisplayName() != "Acme Corp" || gotA.GetDescription() != "Initial description" {
		t.Fatalf("GetOrganization(orgA) = %+v", gotA)
	}
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+orgB.GetName(), aliceTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// ListOrganizations pagination & cross-org isolation: Alice sees orgA and orgA2, never orgB.
	page1 := new(resourcemanagerv1.ListOrganizationsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/organizations?pageSize=1&includeTotal=true", aliceTok, nil, page1)
	if page1.GetTotalSize() != 2 || len(page1.GetOrganizations()) != 1 || page1.GetNextPageToken() == "" {
		t.Fatalf("page1 = total:%d len:%d next:%q", page1.GetTotalSize(), len(page1.GetOrganizations()), page1.GetNextPageToken())
	}
	page2 := new(resourcemanagerv1.ListOrganizationsResponse)
	h.mustHTTPProto(
		http.MethodGet,
		"/v1/resourcemanager/organizations?pageSize=1&includeTotal=true&pageToken="+url.QueryEscape(page1.GetNextPageToken()),
		aliceTok,
		nil,
		page2,
	)
	if len(page2.GetOrganizations()) != 1 || page2.GetNextPageToken() != "" {
		t.Fatalf("page2 = len:%d next:%q", len(page2.GetOrganizations()), page2.GetNextPageToken())
	}
	listedIDs := []string{page1.GetOrganizations()[0].GetOrganizationId(), page2.GetOrganizations()[0].GetOrganizationId()}
	slices.Sort(listedIDs)
	wantIDs := []string{orgA.GetOrganizationId(), orgA2.GetOrganizationId()}
	slices.Sort(wantIDs)
	if !slices.Equal(listedIDs, wantIDs) {
		t.Fatalf("Alice paginated org IDs = %v, want %v", listedIDs, wantIDs)
	}

	// UpdateOrganization: stale etag rejected.
	h.expectHTTPError(
		http.MethodPatch,
		"/v1/resourcemanager/"+orgA.GetName()+"?updateMask=display_name",
		aliceTok,
		&resourcemanagerv1.Organization{
			DisplayName: proto.String("Stale Rename"),
			Etag:        "W/\"stale-etag\"",
		},
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_ETAG_MISMATCH.String(),
	)

	// Partial update preserves description and rotates etag.
	updated := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+orgA.GetName()+"?updateMask=display_name",
		aliceTok,
		&resourcemanagerv1.Organization{
			DisplayName: proto.String("Acme Corporation"),
			Etag:        orgA.GetEtag(),
		},
		updated,
	)
	if updated.GetDisplayName() != "Acme Corporation" || updated.GetDescription() != "Initial description" || updated.GetEtag() == orgA.GetEtag() {
		t.Fatalf("partial UpdateOrganization = %+v", updated)
	}

	// Clearing optional description via updateMask=description with omitted description field.
	cleared := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+orgA.GetName()+"?updateMask=description",
		aliceTok,
		map[string]any{"etag": updated.GetEtag()},
		cleared,
	)
	if cleared.Description != nil || cleared.GetDisplayName() != "Acme Corporation" {
		t.Fatalf("expected cleared description while preserving display_name, got %+v", cleared)
	}

	// Add plain member Dave and an active project before testing soft-delete rules.
	h.addOrgMember(aliceTok, orgA.GetName(), "dave", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER)
	proj := h.createProject(aliceTok, orgA.GetName(), "main-app", "Main App", "")

	// Soft delete blocked while active project exists.
	h.expectHTTPError(
		http.MethodDelete,
		"/v1/resourcemanager/"+orgA.GetName(),
		aliceTok,
		nil,
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_HAS_ACTIVE_PROJECTS.String(),
	)

	// Delete the project, then soft delete organization succeeds.
	deletedProj := new(resourcemanagerv1.Project)
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName(), aliceTok, nil, deletedProj)
	if deletedProj.GetState() != resourcemanagerv1.ProjectState_PROJECT_STATE_DELETED {
		t.Fatalf("deletedProj.state = %v, want DELETED", deletedProj.GetState())
	}

	deletedOrg := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+orgA.GetName()+"?etag="+url.QueryEscape(cleared.GetEtag()), aliceTok, nil, deletedOrg)
	if deletedOrg.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_DELETED || deletedOrg.GetDeleteTime() == nil {
		t.Fatalf("deletedOrg = %+v, want DELETED with delete_time", deletedOrg)
	}

	// show_deleted visibility: owner & platform ops see deleted; plain member cannot see deleted.
	listContains := func(token string, showDeleted bool, orgID string) bool {
		q := ""
		if showDeleted {
			q = "?showDeleted=true"
		}
		resp := new(resourcemanagerv1.ListOrganizationsResponse)
		h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/organizations"+q, token, nil, resp)
		for _, item := range resp.GetOrganizations() {
			if item.GetOrganizationId() == orgID {
				return true
			}
		}
		return false
	}

	if listContains(aliceTok, false, orgA.GetOrganizationId()) {
		t.Fatal("default ListOrganizations leaked soft-deleted org to owner")
	}
	if !listContains(aliceTok, true, orgA.GetOrganizationId()) {
		t.Fatal("owner ListOrganizations(showDeleted=true) omitted soft-deleted org")
	}
	if !listContains(opsTok, true, orgA.GetOrganizationId()) {
		t.Fatal("platform-ops ListOrganizations(showDeleted=true) omitted soft-deleted org")
	}
	if listContains(daveTok, true, orgA.GetOrganizationId()) {
		t.Fatal("plain member ListOrganizations(showDeleted=true) leaked soft-deleted org")
	}

	// GetOrganization on soft-deleted org: owner & platform-ops succeed; plain member gets 404.
	ownerDeletedGet := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName(), aliceTok, nil, ownerDeletedGet)
	opsDeletedGet := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName(), opsTok, nil, opsDeletedGet)
	h.expectHTTPError(
		http.MethodGet,
		"/v1/resourcemanager/"+orgA.GetName(),
		daveTok,
		nil,
		http.StatusNotFound,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_NOT_FOUND.String(),
	)

	// Undelete restores org to ACTIVE and Dave can read it again.
	restored := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+orgA.GetName()+":undelete",
		aliceTok,
		&resourcemanagerv1.UndeleteOrganizationRequest{Etag: deletedOrg.GetEtag()},
		restored,
	)
	if restored.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE || restored.GetDeleteTime() != nil {
		t.Fatalf("restored org = %+v, want ACTIVE without delete_time", restored)
	}
	daveAfter := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName(), daveTok, nil, daveAfter)
	if daveAfter.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE {
		t.Fatalf("member GetOrganization after undelete = %+v", daveAfter)
	}
}

// TestFreezeUnfreezeHTTPAndGRPCAndOperatorBoundaries covers C2-AC3(c):
// platform operator freeze/unfreeze via HTTP HumanClaims and gRPC ServiceClaims,
// frozen reads allowed while all org/project/membership mutations fail with FROZEN/ORGANIZATION_FROZEN,
// org owner cannot freeze/unfreeze, platform operator cannot mutate customer org or projects.
func TestFreezeUnfreezeHTTPAndGRPCAndOperatorBoundaries(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	opsTok := h.humanToken("platform-ops")
	adminSvcCtx := h.grpcCtx(h.serviceToken("admin-svc"))
	readerSvcCtx := h.grpcCtx(h.serviceToken("reader-svc"))

	org := h.createTeamOrg(aliceTok, "freeze-org", "Freeze Org", "")
	h.addOrgMember(aliceTok, org.GetName(), "bob", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER)
	proj := h.createProject(aliceTok, org.GetName(), "prod-api", "Prod API", "")
	h.addProjectMember(aliceTok, proj.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)

	// Prepare a soft-deleted project to verify UndeleteProject is also blocked while org is frozen.
	deletedProj := h.createProject(aliceTok, org.GetName(), "old-api", "Old API", "")
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+deletedProj.GetName(), aliceTok, nil, deletedProj)

	// Platform operator can inspect customer org & project metadata, but cannot mutate customer org/projects.
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), opsTok, nil, new(resourcemanagerv1.Organization))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj.GetName(), opsTok, nil, new(resourcemanagerv1.Project))
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+org.GetName()+"?updateMask=display_name", opsTok, &resourcemanagerv1.Organization{DisplayName: proto.String("Ops Edit")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+org.GetName(), opsTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+"/projects", opsTok, &resourcemanagerv1.Project{DisplayName: proto.String("Ops Proj")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+proj.GetName()+"?updateMask=display_name", opsTok, &resourcemanagerv1.Project{DisplayName: proto.String("Ops Proj Edit")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName(), opsTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// Org owner cannot freeze own org.
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+":freeze", aliceTok, &resourcemanagerv1.FreezeOrganizationRequest{Reason: "self"}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// Platform operator freezes org via HTTP.
	frozen := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+org.GetName()+":freeze",
		opsTok,
		&resourcemanagerv1.FreezeOrganizationRequest{Reason: "billing overdue"},
		frozen,
	)
	if frozen.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN || frozen.GetFreezeReason() != "billing overdue" {
		t.Fatalf("FreezeOrganization via HTTP = %+v", frozen)
	}

	// Frozen org & projects remain readable.
	gotOrg := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), aliceTok, nil, gotOrg)
	if gotOrg.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN {
		t.Fatalf("GetOrganization while frozen = %+v", gotOrg)
	}
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj.GetName(), aliceTok, nil, new(resourcemanagerv1.Project))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName()+"/members", aliceTok, nil, new(resourcemanagerv1.ListOrganizationMembersResponse))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj.GetName()+"/members", aliceTok, nil, new(resourcemanagerv1.ListProjectMembersResponse))

	// ALL mutations on org, its projects, and its memberships are rejected with FROZEN / ORGANIZATION_FROZEN.
	orgFrozenReason := resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_FROZEN.String()
	projFrozenReason := resourcemanagerv1.ProjectErrorReason_PROJECT_ERROR_REASON_ORGANIZATION_FROZEN.String()
	memFrozenReason := resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_ORGANIZATION_FROZEN.String()

	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+org.GetName()+"?updateMask=display_name", aliceTok, &resourcemanagerv1.Organization{DisplayName: proto.String("Blocked")}, http.StatusConflict, orgFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+org.GetName(), aliceTok, nil, http.StatusConflict, orgFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+"/projects", aliceTok, &resourcemanagerv1.Project{DisplayName: proto.String("Blocked")}, http.StatusConflict, projFrozenReason)
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+proj.GetName()+"?updateMask=display_name", aliceTok, &resourcemanagerv1.Project{DisplayName: proto.String("Blocked")}, http.StatusConflict, projFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName(), aliceTok, nil, http.StatusConflict, projFrozenReason)
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+deletedProj.GetName()+":undelete", aliceTok, &resourcemanagerv1.UndeleteProjectRequest{}, http.StatusConflict, projFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+"/members", aliceTok, &resourcemanagerv1.OrganizationMember{UserId: proto.String("charlie"), Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER.Enum()}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+org.GetName()+"/members/bob?updateMask=role", aliceTok, &resourcemanagerv1.OrganizationMember{Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN.Enum()}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+org.GetName()+"/members/bob", aliceTok, nil, http.StatusConflict, memFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+proj.GetName()+"/members", aliceTok, &resourcemanagerv1.ProjectMember{UserId: proto.String("alice"), Role: resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN.Enum()}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+proj.GetName()+"/members/bob?updateMask=role", aliceTok, &resourcemanagerv1.ProjectMember{Role: resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR.Enum()}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName()+"/members/bob", aliceTok, nil, http.StatusConflict, memFrozenReason)

	// Org owner cannot unfreeze own org.
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+":unfreeze", aliceTok, &resourcemanagerv1.UnfreezeOrganizationRequest{}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// Platform operator unfreezes org via HTTP.
	unfrozen := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+":unfreeze", opsTok, &resourcemanagerv1.UnfreezeOrganizationRequest{}, unfrozen)
	if unfrozen.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE || unfrozen.GetFreezeReason() != "" {
		t.Fatalf("UnfreezeOrganization via HTTP = %+v", unfrozen)
	}

	// Read-only service cannot freeze via gRPC.
	if _, err := h.orgGRPC.FreezeOrganization(readerSvcCtx, &resourcemanagerv1.FreezeOrganizationRequest{Name: org.GetName(), Reason: "unauthorized"}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("reader-svc FreezeOrganization code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}

	// Service with service_manage_tenants freezes and unfreezes via gRPC.
	grpcFrozen, err := h.orgGRPC.FreezeOrganization(adminSvcCtx, &resourcemanagerv1.FreezeOrganizationRequest{
		Name:   org.GetName(),
		Reason: "compliance hold",
	})
	if err != nil || grpcFrozen.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN || grpcFrozen.GetFreezeReason() != "compliance hold" {
		t.Fatalf("gRPC FreezeOrganization = (%+v, %v)", grpcFrozen, err)
	}
	grpcUnfrozen, err := h.orgGRPC.UnfreezeOrganization(adminSvcCtx, &resourcemanagerv1.UnfreezeOrganizationRequest{
		Name: org.GetName(),
		Etag: grpcFrozen.GetEtag(),
	})
	if err != nil || grpcUnfrozen.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE || grpcUnfrozen.GetFreezeReason() != "" {
		t.Fatalf("gRPC UnfreezeOrganization = (%+v, %v)", grpcUnfrozen, err)
	}
}

// TestProjectCRUDLeastPrivilegeAndPerOrgSlugUniqueness covers C2-AC3(d):
// create, get, list isolation for plain Org member, Org owner/admin inheritance,
// project viewer/editor/admin least privilege, update with etag, soft delete & undelete, per-org slug uniqueness.
func TestProjectCRUDLeastPrivilegeAndPerOrgSlugUniqueness(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")     // orgA owner
	erinTok := h.humanToken("erin")       // orgA admin
	frankTok := h.humanToken("frank")     // plain orgA member (no project assignment)
	graceTok := h.humanToken("grace")     // orgA member + projA1 viewer
	heidiTok := h.humanToken("heidi")     // orgA member + projA1 editor
	ivanTok := h.humanToken("ivan")       // orgA member + projA1 admin
	charlieTok := h.humanToken("charlie") // orgB owner

	orgA := h.createTeamOrg(aliceTok, "proj-org-a", "Org A", "")
	orgB := h.createTeamOrg(charlieTok, "proj-org-b", "Org B", "")

	h.addOrgMember(aliceTok, orgA.GetName(), "erin", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN)
	for _, uid := range []string{"frank", "grace", "heidi", "ivan"} {
		h.addOrgMember(aliceTok, orgA.GetName(), uid, resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER)
	}

	projA1 := h.createProject(aliceTok, orgA.GetName(), "shared-slug", "App One", "Primary app")
	projA2 := h.createProject(erinTok, orgA.GetName(), "secret-app", "Secret App", "")

	// Per-org slug uniqueness: duplicate in orgA rejected, identical slug in orgB allowed.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+orgA.GetName()+"/projects",
		aliceTok,
		&resourcemanagerv1.Project{Slug: proto.String("shared-slug"), DisplayName: proto.String("Dup")},
		http.StatusConflict,
		resourcemanagerv1.ProjectErrorReason_PROJECT_ERROR_REASON_SLUG_ALREADY_EXISTS.String(),
	)
	projB1 := h.createProject(charlieTok, orgB.GetName(), "shared-slug", "Org B App", "")
	if projB1.GetSlug() != "shared-slug" {
		t.Fatalf("same slug in different org got %+v", projB1)
	}

	h.addProjectMember(aliceTok, projA1.GetName(), "grace", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)
	h.addProjectMember(aliceTok, projA1.GetName(), "heidi", resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR)
	h.addProjectMember(aliceTok, projA1.GetName(), "ivan", resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN)

	// Org owner (alice) and org admin (erin) inherit full project admin across all projects in orgA.
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"org_owner", aliceTok},
		{"org_admin", erinTok},
	} {
		listResp := new(resourcemanagerv1.ListProjectsResponse)
		h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName()+"/projects", tc.token, nil, listResp)
		if len(listResp.GetProjects()) != 2 {
			t.Fatalf("%s ListProjects len=%d want=2", tc.name, len(listResp.GetProjects()))
		}
		h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), tc.token, nil, new(resourcemanagerv1.Project))
	}

	// Plain Org member (frank) cannot see unassigned projects.
	frankList := new(resourcemanagerv1.ListProjectsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName()+"/projects", frankTok, nil, frankList)
	if len(frankList.GetProjects()) != 0 {
		t.Fatalf("plain member ListProjects len=%d want=0", len(frankList.GetProjects()))
	}
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), frankTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), frankTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// Assigned project viewer (grace): can inspect projA1 only; cannot edit, admin, delete, or see projA2.
	graceList := new(resourcemanagerv1.ListProjectsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName()+"/projects", graceTok, nil, graceList)
	if len(graceList.GetProjects()) != 1 || graceList.GetProjects()[0].GetProjectId() != projA1.GetProjectId() {
		t.Fatalf("viewer ListProjects = %+v, want only projA1", graceList.GetProjects())
	}
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), graceTok, nil, new(resourcemanagerv1.Project))
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), graceTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+projA1.GetName()+"?updateMask=display_name", graceTok, &resourcemanagerv1.Project{DisplayName: proto.String("Nope")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+projA1.GetName(), graceTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	if canEdit, err := h.authorizer.Check(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "grace"}, biz.RelationCanEdit, biz.ProjectResourceType, projA1.GetProjectId()); err != nil || canEdit {
		t.Fatalf("viewer can_edit = (%v, %v), want false", canEdit, err)
	}

	// Assigned project editor (heidi): can inspect & has can_edit, but cannot perform project admin/delete/member management.
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), heidiTok, nil, new(resourcemanagerv1.Project))
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+projA1.GetName()+"?updateMask=display_name", heidiTok, &resourcemanagerv1.Project{DisplayName: proto.String("Nope")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+projA1.GetName(), heidiTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+projA1.GetName()+"/members", heidiTok, &resourcemanagerv1.ProjectMember{UserId: proto.String("frank"), Role: resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER.Enum()}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	if canEdit, err := h.authorizer.Check(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "heidi"}, biz.RelationCanEdit, biz.ProjectResourceType, projA1.GetProjectId()); err != nil || !canEdit {
		t.Fatalf("editor can_edit = (%v, %v), want true", canEdit, err)
	}

	// Assigned project admin (ivan): cannot see projA2 or manage parent org, but CAN update with etag, soft delete & undelete projA1.
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), ivanTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+orgA.GetName()+"?updateMask=display_name", ivanTok, &resourcemanagerv1.Organization{DisplayName: proto.String("Nope")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	h.expectHTTPError(
		http.MethodPatch,
		"/v1/resourcemanager/"+projA1.GetName()+"?updateMask=display_name",
		ivanTok,
		&resourcemanagerv1.Project{DisplayName: proto.String("Stale"), Etag: "W/\"wrong\""},
		http.StatusConflict,
		resourcemanagerv1.ProjectErrorReason_PROJECT_ERROR_REASON_ETAG_MISMATCH.String(),
	)

	updatedProj := new(resourcemanagerv1.Project)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+projA1.GetName()+"?updateMask=display_name,description",
		ivanTok,
		map[string]any{"displayName": "App One Renamed", "etag": projA1.GetEtag()},
		updatedProj,
	)
	if updatedProj.GetDisplayName() != "App One Renamed" || updatedProj.Description != nil || updatedProj.GetEtag() == projA1.GetEtag() {
		t.Fatalf("UpdateProject = %+v", updatedProj)
	}

	deletedProj := new(resourcemanagerv1.Project)
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+projA1.GetName()+"?etag="+url.QueryEscape(updatedProj.GetEtag()), ivanTok, nil, deletedProj)
	if deletedProj.GetState() != resourcemanagerv1.ProjectState_PROJECT_STATE_DELETED || deletedProj.GetDeleteTime() == nil {
		t.Fatalf("DeleteProject = %+v", deletedProj)
	}

	// Deleted project hidden from viewer even on GetProject / showDeleted, visible to project admin.
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), graceTok, nil, http.StatusNotFound, resourcemanagerv1.ProjectErrorReason_PROJECT_ERROR_REASON_NOT_FOUND.String())
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), ivanTok, nil, new(resourcemanagerv1.Project))

	restoredProj := new(resourcemanagerv1.Project)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+projA1.GetName()+":undelete",
		ivanTok,
		&resourcemanagerv1.UndeleteProjectRequest{Etag: deletedProj.GetEtag()},
		restoredProj,
	)
	if restoredProj.GetState() != resourcemanagerv1.ProjectState_PROJECT_STATE_ACTIVE || restoredProj.GetDeleteTime() != nil {
		t.Fatalf("UndeleteProject = %+v", restoredProj)
	}
}

// TestMembershipInvariantsAndCascadeRemoval covers C2-AC3(e):
// OWNER_ROLE_RESTRICTED for admin, LAST_OWNER_PROTECTED on update and remove,
// NOT_ORGANIZATION_MEMBER on AddProjectMember, UpdateProjectMember, RemoveProjectMember,
// and RemoveOrganizationMember cascading DB project_members + OpenFGA project role tuple deletion.
func TestMembershipInvariantsAndCascadeRemoval(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	erinTok := h.humanToken("erin")
	bobTok := h.humanToken("bob")

	org := h.createTeamOrg(aliceTok, "member-org", "Member Org", "")
	proj1 := h.createProject(aliceTok, org.GetName(), "p1", "Project 1", "")
	proj2 := h.createProject(aliceTok, org.GetName(), "p2", "Project 2", "")

	h.addOrgMember(aliceTok, org.GetName(), "erin", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN)

	// Org admin cannot grant OWNER role.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+org.GetName()+"/members",
		erinTok,
		&resourcemanagerv1.OrganizationMember{
			UserId: proto.String("bob"),
			Role:   resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER.Enum(),
		},
		http.StatusForbidden,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_OWNER_ROLE_RESTRICTED.String(),
	)

	// Last owner cannot be demoted or removed.
	h.expectHTTPError(
		http.MethodPatch,
		"/v1/resourcemanager/"+org.GetName()+"/members/alice?updateMask=role",
		aliceTok,
		&resourcemanagerv1.OrganizationMember{Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN.Enum()},
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_LAST_OWNER_PROTECTED.String(),
	)
	h.expectHTTPError(
		http.MethodDelete,
		"/v1/resourcemanager/"+org.GetName()+"/members/alice",
		aliceTok,
		nil,
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_LAST_OWNER_PROTECTED.String(),
	)

	// Org owner can grant OWNER to bob, then demote bob to MEMBER.
	bobOwner := h.addOrgMember(aliceTok, org.GetName(), "bob", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER)
	if bobOwner.GetRole() != resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_OWNER {
		t.Fatalf("bobOwner = %+v", bobOwner)
	}
	bobMember := new(resourcemanagerv1.OrganizationMember)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+org.GetName()+"/members/bob?updateMask=role",
		aliceTok,
		&resourcemanagerv1.OrganizationMember{Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER.Enum()},
		bobMember,
	)
	if bobMember.GetRole() != resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER {
		t.Fatalf("bob demoted role = %+v", bobMember)
	}

	// AddProjectMember rejects a user who is not an organization member.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+proj1.GetName()+"/members",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			UserId: proto.String("outsider"),
			Role:   resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER.Enum(),
		},
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_NOT_ORGANIZATION_MEMBER.String(),
	)

	// Add bob to proj1 (VIEWER) and proj2 (VIEWER), then update proj1 role to EDITOR.
	h.addProjectMember(aliceTok, proj1.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)
	h.addProjectMember(aliceTok, proj2.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)

	updatedProjMem := new(resourcemanagerv1.ProjectMember)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+proj1.GetName()+"/members/bob?updateMask=role",
		aliceTok,
		&resourcemanagerv1.ProjectMember{Role: resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR.Enum()},
		updatedProjMem,
	)
	if updatedProjMem.GetRole() != resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR {
		t.Fatalf("UpdateProjectMember = %+v", updatedProjMem)
	}
	if !h.fga.hasTuple("user:bob", "editor", "project:"+proj1.GetProjectId()) || h.fga.hasTuple("user:bob", "viewer", "project:"+proj1.GetProjectId()) {
		t.Fatal("OpenFGA project role tuple was not atomically replaced from viewer to editor")
	}

	// RemoveProjectMember revokes bob's access to proj2 immediately.
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+proj2.GetName()+"/members/bob", aliceTok, nil, nil)
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+proj2.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// Re-add bob to proj2 as ADMIN so cascade removal cleans up multiple project memberships at once.
	h.addProjectMember(aliceTok, proj2.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj1.GetName(), bobTok, nil, new(resourcemanagerv1.Project))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj2.GetName(), bobTok, nil, new(resourcemanagerv1.Project))

	// RemoveOrganizationMember cascades deletion of all project_members rows AND OpenFGA project role tuples.
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+org.GetName()+"/members/bob", aliceTok, nil, nil)

	// 1. Bob immediately loses org and project access over HTTP.
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+proj1.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+proj2.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	// 2. DB project_members rows for bob in proj1 & proj2 are deleted (verified via both API and SQLite table).
	remainingRows, err := h.ent.ProjectMember.Query().
		Where(projectmember.OrganizationIDEQ(org.GetOrganizationId()), projectmember.UserIDEQ("bob")).
		Count(t.Context())
	if err != nil || remainingRows != 0 {
		t.Fatalf("bob project_members SQLite count = (%d, %v), want 0", remainingRows, err)
	}
	for _, pname := range []string{proj1.GetName(), proj2.GetName()} {
		pMembers := new(resourcemanagerv1.ListProjectMembersResponse)
		h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+pname+"/members", aliceTok, nil, pMembers)
		for _, m := range pMembers.GetProjectMembers() {
			if m.GetUserId() == "bob" {
				t.Fatalf("bob project_members row survived RemoveOrganizationMember in %s", pname)
			}
		}
	}

	// 3. OpenFGA tuples for bob on org, proj1, and proj2 are completely removed.
	for _, rel := range []string{"owner", "admin", "member"} {
		if h.fga.hasTuple("user:bob", rel, "organization:"+org.GetOrganizationId()) {
			t.Fatalf("stale OpenFGA org tuple remained: user:bob %s organization:%s", rel, org.GetOrganizationId())
		}
	}
	for _, pid := range []string{proj1.GetProjectId(), proj2.GetProjectId()} {
		for _, rel := range []string{"admin", "editor", "viewer"} {
			if h.fga.hasTuple("user:bob", rel, "project:"+pid) {
				t.Fatalf("stale OpenFGA project tuple remained: user:bob %s project:%s", rel, pid)
			}
		}
	}
}

// TestTransportAuthNIsolationAndServiceGRPCReadAccess covers C2-AC3(f):
// HTTP rejects ServiceClaims (401); gRPC rejects HumanClaims (Unauthenticated);
// gRPC with service_read_resourcemanager reads Get/List Organization & Project;
// unregistered service receives PermissionDenied.
func TestTransportAuthNIsolationAndServiceGRPCReadAccess(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	readerSvcTok := h.serviceToken("reader-svc")
	unregisteredSvcTok := h.serviceToken("unregistered-svc")

	org := h.createTeamOrg(aliceTok, "grpc-org", "GRPC Org", "")
	proj := h.createProject(aliceTok, org.GetName(), "grpc-proj", "GRPC Project", "")

	// HTTP rejects missing token and ServiceClaims token with 401.
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/organizations", "", nil, http.StatusUnauthorized, "")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/organizations", readerSvcTok, nil, http.StatusUnauthorized, "")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), readerSvcTok, nil, http.StatusUnauthorized, "")

	// gRPC rejects missing token and HumanClaims token with Unauthenticated.
	if _, err := h.orgGRPC.GetOrganization(t.Context(), &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("gRPC missing token code=%v want=Unauthenticated (err=%v)", status.Code(err), err)
	}
	if _, err := h.orgGRPC.GetOrganization(h.grpcCtx(aliceTok), &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("gRPC HumanClaims token code=%v want=Unauthenticated (err=%v)", status.Code(err), err)
	}
	if _, err := h.projGRPC.GetProject(h.grpcCtx(aliceTok), &resourcemanagerv1.GetProjectRequest{Name: proj.GetName()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("gRPC HumanClaims GetProject code=%v want=Unauthenticated (err=%v)", status.Code(err), err)
	}

	// Authorized service (service_read_resourcemanager) reads organizations & projects over gRPC.
	readerCtx := h.grpcCtx(readerSvcTok)
	gotOrg, err := h.orgGRPC.GetOrganization(readerCtx, &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()})
	if err != nil || gotOrg.GetOrganizationId() != org.GetOrganizationId() {
		t.Fatalf("gRPC GetOrganization = (%+v, %v)", gotOrg, err)
	}
	listOrgs, err := h.orgGRPC.ListOrganizations(readerCtx, &resourcemanagerv1.ListOrganizationsRequest{})
	if err != nil || len(listOrgs.GetOrganizations()) != 1 || listOrgs.GetOrganizations()[0].GetOrganizationId() != org.GetOrganizationId() {
		t.Fatalf("gRPC ListOrganizations = (%+v, %v)", listOrgs, err)
	}
	gotProj, err := h.projGRPC.GetProject(readerCtx, &resourcemanagerv1.GetProjectRequest{Name: proj.GetName()})
	if err != nil || gotProj.GetProjectId() != proj.GetProjectId() {
		t.Fatalf("gRPC GetProject = (%+v, %v)", gotProj, err)
	}
	listProjs, err := h.projGRPC.ListProjects(readerCtx, &resourcemanagerv1.ListProjectsRequest{Parent: org.GetName()})
	if err != nil || len(listProjs.GetProjects()) != 1 || listProjs.GetProjects()[0].GetProjectId() != proj.GetProjectId() {
		t.Fatalf("gRPC ListProjects = (%+v, %v)", listProjs, err)
	}
	listOrgMems, err := h.memberGRPC.ListOrganizationMembers(readerCtx, &resourcemanagerv1.ListOrganizationMembersRequest{Parent: org.GetName()})
	if err != nil || len(listOrgMems.GetOrganizationMembers()) != 1 {
		t.Fatalf("gRPC ListOrganizationMembers = (%+v, %v)", listOrgMems, err)
	}
	listProjMems, err := h.memberGRPC.ListProjectMembers(readerCtx, &resourcemanagerv1.ListProjectMembersRequest{Parent: proj.GetName()})
	if err != nil || len(listProjMems.GetProjectMembers()) != 0 {
		t.Fatalf("gRPC ListProjectMembers = (%+v, %v)", listProjMems, err)
	}

	// Unregistered service receives PermissionDenied across read & write RPCs.
	unregCtx := h.grpcCtx(unregisteredSvcTok)
	if _, err := h.orgGRPC.GetOrganization(unregCtx, &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered service GetOrganization code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
	if _, err := h.orgGRPC.ListOrganizations(unregCtx, &resourcemanagerv1.ListOrganizationsRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered service ListOrganizations code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
	if _, err := h.projGRPC.GetProject(unregCtx, &resourcemanagerv1.GetProjectRequest{Name: proj.GetName()}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered service GetProject code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
	if _, err := h.projGRPC.ListProjects(unregCtx, &resourcemanagerv1.ListProjectsRequest{Parent: org.GetName()}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered service ListProjects code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
}
