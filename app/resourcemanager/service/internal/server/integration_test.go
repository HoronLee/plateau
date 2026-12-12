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
	"sync/atomic"
	"testing"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	resourcemanagerv1 "github.com/HoronLee/plateau/api/gen/go/plateau/resourcemanager/v1"
	jwtconfpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/biz"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data"
	entmodel "github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/data/ent/projectmember"
	"github.com/HoronLee/plateau/app/resourcemanager/service/internal/service"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	authnjwt "github.com/HoronLee/plateau/security/authn/jwt"
	"github.com/HoronLee/plateau/security/authz/openfga"
	obsv1 "github.com/Servora-Kit/servora/api/go/servora/obs/v1"
	jwtkeypb "github.com/Servora-Kit/servora/api/go/servora/security/jwt/v1"
	serverv1 "github.com/Servora-Kit/servora/api/go/servora/transport/server/v1"
	securityjwt "github.com/Servora-Kit/servora/security/jwt"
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
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	testIssuer          = "https://id.plateau.test"
	testAudience        = "https://api.plateau.test"
	testStoreID         = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	testModelID         = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	testMaxSecretsPerSA = 5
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

func (f *fakeOpenFGAServer) hasDirectOrWildcardLocked(user, rel, obj string) bool {
	if f.hasDirectLocked(user, rel, obj) {
		return true
	}
	if idx := strings.IndexByte(user, ':'); idx > 0 {
		return f.hasDirectLocked(user[:idx+1]+"*", rel, obj)
	}
	return false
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
	case "service_read_users":
		return f.hasDirectLocked(user, "service_read_users", platObj) || f.hasDirectLocked(user, "service_manage_users", platObj)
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
	if !strings.HasPrefix(user, "user:") && rel != "platform_viewer" && rel != "can_freeze" && rel != "frozen" {
		// In resourcemanager.fga, organization owner/admin/member accept [user] only.
		if rel == "owner" || rel == "admin" || rel == "member" || rel == "can_view" || rel == "can_manage" || rel == "can_manage_members" || rel == "can_create_project" || rel == "can_delete" {
			return false
		}
	}
	switch rel {
	case "frozen":
		if !strings.HasPrefix(user, "user:") && !strings.HasPrefix(user, "service_account:") {
			return false
		}
		return f.hasDirectOrWildcardLocked(user, "frozen", orgObj)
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
		return f.evalOrgLocked(user, "admin", orgObj) && !f.evalOrgLocked(user, "frozen", orgObj)
	case "can_delete":
		return f.evalOrgLocked(user, "owner", orgObj) && !f.evalOrgLocked(user, "frozen", orgObj)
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
	case "deleted":
		if !strings.HasPrefix(user, "user:") && !strings.HasPrefix(user, "service_account:") {
			return false
		}
		return f.hasDirectOrWildcardLocked(user, "deleted", projObj)
	case "write_blocked":
		if f.evalProjectLocked(user, "deleted", projObj) {
			return true
		}
		for tp := range f.tuples {
			if tp.Object == projObj && tp.Relation == "organization" && f.evalOrgLocked(user, "frozen", tp.User) {
				return true
			}
		}
		return false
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
		return f.evalProjectLocked(user, "viewer", projObj) && !f.evalProjectLocked(user, "deleted", projObj)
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
		return f.evalProjectLocked(user, "editor", projObj) && !f.evalProjectLocked(user, "write_blocked", projObj)
	case "can_admin", "can_manage_members", "can_delete":
		return f.evalProjectLocked(user, "admin", projObj) && !f.evalProjectLocked(user, "write_blocked", projObj)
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

// fakeIdentityOAuthClientRepo simulates identity.v1.OAuthClientServiceClient in memory for integration tests.
type fakeIdentityOAuthClientRepo struct {
	identityv1.OAuthClientServiceClient
	mu             sync.RWMutex
	clients        map[string]*identityv1.OAuthClient
	getCalls       atomic.Int64
	secretSequence atomic.Int64
}

func newFakeIdentityOAuthClientRepo() *fakeIdentityOAuthClientRepo {
	return &fakeIdentityOAuthClientRepo{
		clients: make(map[string]*identityv1.OAuthClient),
	}
}

func (f *fakeIdentityOAuthClientRepo) clientSnapshot(clientID string) (*identityv1.OAuthClient, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	c, ok := f.clients[identityv1.NewOAuthClientName(clientID).MustFormat()]
	if !ok {
		return nil, false
	}
	return proto.CloneOf(c), true
}

func (f *fakeIdentityOAuthClientRepo) RegisterOAuthClient(_ context.Context, req *identityv1.RegisterOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.RegisterOAuthClientResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	clientID := strings.TrimSpace(req.GetOauthClientId())
	name := identityv1.NewOAuthClientName(clientID).MustFormat()
	if _, exists := f.clients[name]; exists {
		return nil, identityv1.ErrorClientErrorReasonAlreadyExists("client %q already exists", clientID)
	}
	now := timestamppb.Now()
	stored := proto.CloneOf(req.GetOauthClient())
	stored.Name = name
	stored.ClientId = clientID
	stored.Source = identityv1.ClientSource_CLIENT_SOURCE_DYNAMIC
	stored.Status = identityv1.ClientStatus_CLIENT_STATUS_ACTIVE
	stored.CreateTime = now
	stored.UpdateTime = now
	stored.Etag = `W/"id-1"`

	var rawSecret string
	if !req.GetSkipInitialSecret() {
		rawSecret = "pcs_init_" + uuid.NewString()
		stored.Secrets = []*identityv1.OAuthClientSecret{
			{
				SecretId:     "sec_init",
				Name:         "Default",
				SecretPrefix: rawSecret[:12],
				CreateTime:   now,
			},
		}
	}
	f.clients[name] = stored
	return &identityv1.RegisterOAuthClientResponse{
		Client:       proto.CloneOf(stored),
		ClientSecret: rawSecret,
	}, nil
}

func (f *fakeIdentityOAuthClientRepo) GetOAuthClient(_ context.Context, req *identityv1.GetOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	f.getCalls.Add(1)
	f.mu.RLock()
	defer f.mu.RUnlock()
	c, ok := f.clients[req.GetName()]
	if !ok {
		return nil, identityv1.ErrorClientErrorReasonNotFound("client not found")
	}
	return proto.CloneOf(c), nil
}

func (f *fakeIdentityOAuthClientRepo) DisableOAuthClient(_ context.Context, req *identityv1.DisableOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.clients[req.GetName()]
	if !ok {
		return nil, identityv1.ErrorClientErrorReasonNotFound("client not found")
	}
	c.Status = identityv1.ClientStatus_CLIENT_STATUS_DISABLED
	c.UpdateTime = timestamppb.Now()
	return proto.CloneOf(c), nil
}

func (f *fakeIdentityOAuthClientRepo) EnableOAuthClient(_ context.Context, req *identityv1.EnableOAuthClientRequest, _ ...grpc.CallOption) (*identityv1.OAuthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.clients[req.GetName()]
	if !ok {
		return nil, identityv1.ErrorClientErrorReasonNotFound("client not found")
	}
	if c.Status == identityv1.ClientStatus_CLIENT_STATUS_ACTIVE {
		return nil, identityv1.ErrorClientErrorReasonInvalidState("client already active")
	}
	c.Status = identityv1.ClientStatus_CLIENT_STATUS_ACTIVE
	c.UpdateTime = timestamppb.Now()
	return proto.CloneOf(c), nil
}

func (f *fakeIdentityOAuthClientRepo) DeleteOAuthClient(_ context.Context, req *identityv1.DeleteOAuthClientRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.clients[req.GetName()]; !ok {
		return nil, identityv1.ErrorClientErrorReasonNotFound("client not found")
	}
	delete(f.clients, req.GetName())
	return &emptypb.Empty{}, nil
}

func (f *fakeIdentityOAuthClientRepo) CreateOAuthClientSecret(_ context.Context, req *identityv1.CreateOAuthClientSecretRequest, _ ...grpc.CallOption) (*identityv1.CreateOAuthClientSecretResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.clients[req.GetName()]
	if !ok {
		return nil, identityv1.ErrorClientErrorReasonNotFound("client not found")
	}
	if len(c.Secrets) >= testMaxSecretsPerSA {
		return nil, identityv1.ErrorClientErrorReasonSecretLimitExceeded("secret limit exceeded")
	}
	now := time.Now().UTC()
	var expProto *timestamppb.Timestamp
	if req.GetExpiresTime() != nil {
		if err := req.GetExpiresTime().CheckValid(); err != nil || !req.GetExpiresTime().AsTime().After(now) {
			return nil, identityv1.ErrorClientErrorReasonInvalidConfig("expires_time must be in the future")
		}
		expProto = proto.CloneOf(req.GetExpiresTime())
	}
	seq := f.secretSequence.Add(1)
	secID := fmt.Sprintf("sec_%03d", seq)
	rawSecret := fmt.Sprintf("pcs_secret_%03d_%s", seq, strings.ReplaceAll(uuid.NewString(), "-", ""))
	label := strings.TrimSpace(req.GetSecretName())
	if label == "" {
		label = "Default"
	}
	createdAt := timestamppb.New(now.Add(time.Duration(seq) * time.Millisecond))
	sec := &identityv1.OAuthClientSecret{
		SecretId:     secID,
		Name:         label,
		SecretPrefix: rawSecret[:12],
		ExpiresTime:  expProto,
		CreateTime:   createdAt,
	}
	c.Secrets = append(c.Secrets, sec)
	c.UpdateTime = createdAt
	return &identityv1.CreateOAuthClientSecretResponse{
		Secret:      proto.CloneOf(sec),
		SecretValue: rawSecret,
	}, nil
}

func (f *fakeIdentityOAuthClientRepo) DeleteOAuthClientSecret(_ context.Context, req *identityv1.DeleteOAuthClientSecretRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.clients[req.GetName()]
	if !ok {
		return nil, identityv1.ErrorClientErrorReasonNotFound("client not found")
	}
	idx := slices.IndexFunc(c.Secrets, func(s *identityv1.OAuthClientSecret) bool {
		return s.GetSecretId() == req.GetSecretId()
	})
	if idx < 0 {
		return nil, identityv1.ErrorClientErrorReasonNotFound("secret not found")
	}
	c.Secrets = slices.Delete(c.Secrets, idx, idx+1)
	return &emptypb.Empty{}, nil
}

type apiErrorBody struct {
	Code    int    `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type fakeIdentityUserRepo struct {
	identityv1.UserServiceClient
	mu    sync.RWMutex
	users map[string]*identityv1.User
}

func newFakeIdentityUserRepo() *fakeIdentityUserRepo {
	return &fakeIdentityUserRepo{
		users: make(map[string]*identityv1.User),
	}
}

func (f *fakeIdentityUserRepo) seedUser(id, email, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.users[id] = &identityv1.User{
		Name:   identityv1.NewUserName(id).MustFormat(),
		UserId: id,
		Email:  proto.String(email),
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE,
		Profile: &identityv1.UserProfile{
			Name: proto.String(name),
		},
	}
}

func (f *fakeIdentityUserRepo) ListUsers(_ context.Context, req *identityv1.ListUsersRequest, _ ...grpc.CallOption) (*identityv1.ListUsersResponse, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	filter := req.GetFilter()
	var out []*identityv1.User
	for _, u := range f.users {
		if strings.HasPrefix(filter, "email = ") {
			target := strings.Trim(strings.TrimPrefix(filter, "email = "), `"`)
			if strings.EqualFold(u.GetEmail(), target) {
				out = append(out, proto.CloneOf(u))
			}
			continue
		}
		if strings.Contains(filter, `"`+u.GetUserId()+`"`) {
			out = append(out, proto.CloneOf(u))
		}
	}
	return &identityv1.ListUsersResponse{Users: out}, nil
}

type rmTestHarness struct {
	t          *testing.T
	httpBase   string
	httpClient *http.Client
	orgGRPC    resourcemanagerv1.OrganizationServiceClient
	projGRPC   resourcemanagerv1.ProjectServiceClient
	memberGRPC resourcemanagerv1.MembershipServiceClient
	saGRPC     resourcemanagerv1.ServiceAccountServiceClient
	signer     *securityjwt.Signer
	fga        *fakeOpenFGAServer
	identity   *fakeIdentityOAuthClientRepo
	users      *fakeIdentityUserRepo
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
	jwtCfg := &jwtconfpb.JwtAuthnConfig{
		Issuer:   testIssuer,
		Audience: testAudience,
	}
	jwtAuthn, cleanupJWT, err := authnjwt.New(
		ctx,
		jwtCfg,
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
	saRepo, err := data.NewServiceAccountRepo(d)
	if err != nil {
		t.Fatalf("data.NewServiceAccountRepo: %v", err)
	}
	identityRepo := newFakeIdentityOAuthClientRepo()
	userRepo := newFakeIdentityUserRepo()

	orgUC, err := biz.NewOrganizationUsecase(orgRepo, authzRepo, authorizer)
	if err != nil {
		t.Fatalf("biz.NewOrganizationUsecase: %v", err)
	}
	projUC, err := biz.NewProjectUsecase(projRepo, orgRepo, saRepo, identityRepo, authzRepo, authorizer)
	if err != nil {
		t.Fatalf("biz.NewProjectUsecase: %v", err)
	}
	memberUC, err := biz.NewMembershipUsecase(memberRepo, orgRepo, projRepo, saRepo, userRepo, authzRepo, authorizer)
	if err != nil {
		t.Fatalf("biz.NewMembershipUsecase: %v", err)
	}
	saUC, err := biz.NewServiceAccountUsecase(saRepo, projRepo, orgRepo, identityRepo, authzRepo, authorizer, jwtCfg)
	if err != nil {
		t.Fatalf("biz.NewServiceAccountUsecase: %v", err)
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
	saSvc, err := service.NewServiceAccountService(saUC)
	if err != nil {
		t.Fatalf("service.NewServiceAccountService: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditor := audit.Noop()
	srvCfg := &serverv1.Server{}
	if err := protojson.Unmarshal([]byte(`{
		"http": {
			"apiDocs": {
				"enable": true,
				"basePath": "/docs/resourcemanager"
			},
			"listen": {
				"addr": "127.0.0.1:0",
				"timeout": "10s"
			}
		},
		"grpc": {
			"listen": {
				"addr": "127.0.0.1:0",
				"timeout": "10s"
			}
		}
	}`), srvCfg); err != nil {
		t.Fatalf("unmarshal test Server config: %v", err)
	}

	hs, err := NewHTTPServer(srvCfg, &obsv1.Observability{}, nil, jwtAuthn, auditor, authorizer, orgSvc, projSvc, memberSvc, saSvc, logger)
	if err != nil {
		t.Fatalf("NewHTTPServer: %v", err)
	}
	httpEndpoint, err := hs.Endpoint()
	if err != nil {
		t.Fatalf("hs.Endpoint: %v", err)
	}

	gs, err := NewGRPCServer(srvCfg, &obsv1.Observability{}, nil, jwtAuthn, auditor, authorizer, orgSvc, projSvc, memberSvc, saSvc, logger)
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
		projGRPC:   resourcemanagerv1.ProjectServiceClient(resourcemanagerv1.NewProjectServiceClient(conn)),
		memberGRPC: resourcemanagerv1.NewMembershipServiceClient(conn),
		saGRPC:     resourcemanagerv1.NewServiceAccountServiceClient(conn),
		signer:     signer,
		fga:        fga,
		identity:   identityRepo,
		users:      userRepo,
		authorizer: authorizer,
		ent:        entClient,
	}
}

func (h *rmTestHarness) humanToken(userID string) string {
	h.t.Helper()
	now := time.Now()
	tok, err := h.signer.Sign(&authnjwt.TenantClaims{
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

func (h *rmTestHarness) serviceAccountToken(saID string) string {
	h.t.Helper()
	now := time.Now()
	tok, err := h.signer.Sign(&authnjwt.TenantClaims{
		AccessClaims: authnjwt.AccessClaims{
			RegisteredClaims: jwtlib.RegisteredClaims{
				Issuer:    testIssuer,
				Subject:   saID,
				Audience:  jwtlib.ClaimStrings{testAudience},
				ExpiresAt: jwtlib.NewNumericDate(now.Add(5 * time.Minute)),
				IssuedAt:  jwtlib.NewNumericDate(now),
				ID:        uuid.NewString(),
			},
			ClientID:  "sa_" + saID,
			TokenUse:  "access",
			ActorType: security.ActorTypeServiceAccount,
		},
	})
	if err != nil {
		h.t.Fatalf("sign service account token(%s): %v", saID, err)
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

func (h *rmTestHarness) createServiceAccount(token, projName, accountID, displayName, desc string) *resourcemanagerv1.ServiceAccount {
	h.t.Helper()
	payload := &resourcemanagerv1.ServiceAccount{}
	if displayName != "" {
		payload.DisplayName = proto.String(displayName)
	}
	if desc != "" {
		payload.Description = proto.String(desc)
	}
	out := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+projName+"/serviceAccounts?accountId="+url.QueryEscape(accountID),
		token,
		payload,
		out,
	)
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

func (h *rmTestHarness) addProjectMember(token, projName, userID string, roles ...resourcemanagerv1.ProjectRole) *resourcemanagerv1.ProjectMember {
	h.t.Helper()
	return h.addProjectActorMember(token, projName, resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN, userID, roles...)
}

func (h *rmTestHarness) addProjectActorMember(token, projName string, actorType resourcemanagerv1.MemberActorType, actorID string, roles ...resourcemanagerv1.ProjectRole) *resourcemanagerv1.ProjectMember {
	h.t.Helper()
	out := new(resourcemanagerv1.ProjectMember)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+projName+"/members",
		token,
		&resourcemanagerv1.ProjectMember{
			ActorType: actorType.Enum(),
			ActorId:   proto.String(actorID),
			Roles:     roles,
		},
		out,
	)
	return out
}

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

	h.expectHTTPError(
		http.MethodDelete,
		"/v1/resourcemanager/"+first.GetName(),
		aliceTok,
		nil,
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_PERSONAL_IMMUTABLE.String(),
	)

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

	_, err := h.orgGRPC.EnsurePersonalOrganization(
		h.grpcCtx(h.serviceToken("admin-svc")),
		&resourcemanagerv1.EnsurePersonalOrganizationRequest{},
	)
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("service EnsurePersonalOrganization code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
}

func TestTeamOrganizationCRUDSoftDeleteAndVisibility(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	charlieTok := h.humanToken("charlie")
	daveTok := h.humanToken("dave")
	opsTok := h.humanToken("platform-ops")

	orgA := h.createTeamOrg(aliceTok, "acme-corp", "Acme Corp", "Initial description")
	orgA2 := h.createTeamOrg(aliceTok, "acme-labs", "Acme Labs", "")
	orgB := h.createTeamOrg(charlieTok, "beta-corp", "Beta Corp", "")

	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/organizations",
		aliceTok,
		&resourcemanagerv1.Organization{Slug: proto.String("acme-corp"), DisplayName: proto.String("Dup")},
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_SLUG_ALREADY_EXISTS.String(),
	)

	gotA := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName(), aliceTok, nil, gotA)
	if gotA.GetDisplayName() != "Acme Corp" || gotA.GetDescription() != "Initial description" {
		t.Fatalf("GetOrganization(orgA) = %+v", gotA)
	}
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+orgB.GetName(), aliceTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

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

	h.addOrgMember(aliceTok, orgA.GetName(), "dave", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER)
	proj := h.createProject(aliceTok, orgA.GetName(), "main-app", "Main App", "")

	h.expectHTTPError(
		http.MethodDelete,
		"/v1/resourcemanager/"+orgA.GetName(),
		aliceTok,
		nil,
		http.StatusConflict,
		resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_HAS_ACTIVE_PROJECTS.String(),
	)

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
	sa := h.createServiceAccount(aliceTok, proj.GetName(), "freeze-sa", "Freeze SA", "")

	deletedProj := h.createProject(aliceTok, org.GetName(), "old-api", "Old API", "")
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+deletedProj.GetName(), aliceTok, nil, deletedProj)

	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), opsTok, nil, new(resourcemanagerv1.Organization))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj.GetName(), opsTok, nil, new(resourcemanagerv1.Project))
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+org.GetName()+"?updateMask=display_name", opsTok, &resourcemanagerv1.Organization{DisplayName: proto.String("Ops Edit")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+org.GetName(), opsTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+"/projects", opsTok, &resourcemanagerv1.Project{DisplayName: proto.String("Ops Proj")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+proj.GetName()+"?updateMask=display_name", opsTok, &resourcemanagerv1.Project{DisplayName: proto.String("Ops Proj Edit")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName(), opsTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+":freeze", aliceTok, &resourcemanagerv1.FreezeOrganizationRequest{Reason: "self"}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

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

	gotOrg := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), aliceTok, nil, gotOrg)
	if gotOrg.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_FROZEN {
		t.Fatalf("GetOrganization while frozen = %+v", gotOrg)
	}
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj.GetName(), aliceTok, nil, new(resourcemanagerv1.Project))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName()+"/members", aliceTok, nil, new(resourcemanagerv1.ListOrganizationMembersResponse))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj.GetName()+"/members", aliceTok, nil, new(resourcemanagerv1.ListProjectMembersResponse))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+sa.GetName(), aliceTok, nil, new(resourcemanagerv1.ServiceAccount))

	orgFrozenReason := resourcemanagerv1.OrganizationErrorReason_ORGANIZATION_ERROR_REASON_FROZEN.String()
	projFrozenReason := resourcemanagerv1.ProjectErrorReason_PROJECT_ERROR_REASON_ORGANIZATION_FROZEN.String()
	memFrozenReason := resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_ORGANIZATION_FROZEN.String()
	saFrozenReason := resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_ORGANIZATION_FROZEN.String()

	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+org.GetName()+"?updateMask=display_name", aliceTok, &resourcemanagerv1.Organization{DisplayName: proto.String("Blocked")}, http.StatusConflict, orgFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+org.GetName(), aliceTok, nil, http.StatusConflict, orgFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+"/projects", aliceTok, &resourcemanagerv1.Project{DisplayName: proto.String("Blocked")}, http.StatusConflict, projFrozenReason)
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+proj.GetName()+"?updateMask=display_name", aliceTok, &resourcemanagerv1.Project{DisplayName: proto.String("Blocked")}, http.StatusConflict, projFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName(), aliceTok, nil, http.StatusConflict, projFrozenReason)
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+deletedProj.GetName()+":undelete", aliceTok, &resourcemanagerv1.UndeleteProjectRequest{}, http.StatusConflict, projFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+"/members", aliceTok, &resourcemanagerv1.OrganizationMember{UserId: proto.String("charlie"), Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER.Enum()}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+org.GetName()+"/members/bob?updateMask=role", aliceTok, &resourcemanagerv1.OrganizationMember{Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN.Enum()}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+org.GetName()+"/members/bob", aliceTok, nil, http.StatusConflict, memFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+proj.GetName()+"/members", aliceTok, &resourcemanagerv1.ProjectMember{
		ActorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN.Enum(),
		ActorId:   proto.String("alice"),
		Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN},
	}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+proj.GetName()+"/members/human-bob?updateMask=roles", aliceTok, &resourcemanagerv1.ProjectMember{
		Roles: []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
	}, http.StatusConflict, memFrozenReason)
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName()+"/members/human-bob", aliceTok, nil, http.StatusConflict, memFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+proj.GetName()+"/serviceAccounts?accountId=blocked-sa", aliceTok, &resourcemanagerv1.ServiceAccount{}, http.StatusConflict, saFrozenReason)
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+sa.GetName()+":disable", aliceTok, map[string]any{}, http.StatusConflict, saFrozenReason)
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+sa.GetName()+"/keys", aliceTok, &resourcemanagerv1.IssueServiceAccountKeyRequest{DisplayName: "blocked"}, http.StatusConflict, saFrozenReason)

	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+":unfreeze", aliceTok, &resourcemanagerv1.UnfreezeOrganizationRequest{}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	unfrozen := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+org.GetName()+":unfreeze", opsTok, &resourcemanagerv1.UnfreezeOrganizationRequest{}, unfrozen)
	if unfrozen.GetState() != resourcemanagerv1.OrganizationState_ORGANIZATION_STATE_ACTIVE || unfrozen.GetFreezeReason() != "" {
		t.Fatalf("UnfreezeOrganization via HTTP = %+v", unfrozen)
	}

	if _, err := h.orgGRPC.FreezeOrganization(readerSvcCtx, &resourcemanagerv1.FreezeOrganizationRequest{Name: org.GetName(), Reason: "unauthorized"}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("reader-svc FreezeOrganization code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}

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

	frankList := new(resourcemanagerv1.ListProjectsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName()+"/projects", frankTok, nil, frankList)
	if len(frankList.GetProjects()) != 0 {
		t.Fatalf("plain member ListProjects len=%d want=0", len(frankList.GetProjects()))
	}
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), frankTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), frankTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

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

	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), heidiTok, nil, new(resourcemanagerv1.Project))
	h.expectHTTPError(http.MethodPatch, "/v1/resourcemanager/"+projA1.GetName()+"?updateMask=display_name", heidiTok, &resourcemanagerv1.Project{DisplayName: proto.String("Nope")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodDelete, "/v1/resourcemanager/"+projA1.GetName(), heidiTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/"+projA1.GetName()+"/members", heidiTok, &resourcemanagerv1.ProjectMember{
		ActorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN.Enum(),
		ActorId:   proto.String("frank"),
		Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
	}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	if canEdit, err := h.authorizer.Check(t.Context(), security.Actor{Type: security.ActorTypeHuman, ID: "heidi"}, biz.RelationCanEdit, biz.ProjectResourceType, projA1.GetProjectId()); err != nil || !canEdit {
		t.Fatalf("editor can_edit = (%v, %v), want true", canEdit, err)
	}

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

func TestMembershipInvariantsAndCascadeRemoval(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	erinTok := h.humanToken("erin")
	bobTok := h.humanToken("bob")

	org := h.createTeamOrg(aliceTok, "member-org", "Member Org", "")
	proj1 := h.createProject(aliceTok, org.GetName(), "p1", "Project 1", "")
	proj2 := h.createProject(aliceTok, org.GetName(), "p2", "Project 2", "")

	h.addOrgMember(aliceTok, org.GetName(), "erin", resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN)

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

	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+proj1.GetName()+"/members",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			ActorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN.Enum(),
			ActorId:   proto.String("outsider"),
			Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
		},
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_NOT_ORGANIZATION_MEMBER.String(),
	)

	h.addProjectMember(aliceTok, proj1.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)
	h.addProjectMember(aliceTok, proj2.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)

	// Duplicate roles in request are rejected at transport validation; out-of-order unique roles are stably sorted.
	h.expectHTTPError(
		http.MethodPatch,
		"/v1/resourcemanager/"+proj1.GetName()+"/members/human-bob?updateMask=roles",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			Roles: []resourcemanagerv1.ProjectRole{
				resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
				resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
			},
		},
		http.StatusBadRequest,
		"VALIDATOR",
	)
	updatedProjMem := new(resourcemanagerv1.ProjectMember)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+proj1.GetName()+"/members/human-bob?updateMask=roles",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			Roles: []resourcemanagerv1.ProjectRole{
				resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
				resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
			},
		},
		updatedProjMem,
	)
	if !slices.Equal(updatedProjMem.GetRoles(), []resourcemanagerv1.ProjectRole{
		resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
		resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
	}) {
		t.Fatalf("UpdateProjectMember roles = %v, want [EDITOR VIEWER]", updatedProjMem.GetRoles())
	}
	if !h.fga.hasTuple("user:bob", "editor", "project:"+proj1.GetProjectId()) || !h.fga.hasTuple("user:bob", "viewer", "project:"+proj1.GetProjectId()) {
		t.Fatal("OpenFGA multi-role tuples were not written")
	}

	// Replace roles down to [EDITOR] and confirm viewer tuple is removed.
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+proj1.GetName()+"/members/human-bob?updateMask=roles",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			Roles: []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR},
		},
		updatedProjMem,
	)
	if !h.fga.hasTuple("user:bob", "editor", "project:"+proj1.GetProjectId()) || h.fga.hasTuple("user:bob", "viewer", "project:"+proj1.GetProjectId()) {
		t.Fatal("OpenFGA project role tuple was not atomically replaced from [editor, viewer] to [editor]")
	}

	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+proj2.GetName()+"/members/human-bob", aliceTok, nil, nil)
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+proj2.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	h.addProjectMember(aliceTok, proj2.GetName(), "bob", resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj1.GetName(), bobTok, nil, new(resourcemanagerv1.Project))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj2.GetName(), bobTok, nil, new(resourcemanagerv1.Project))

	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+org.GetName()+"/members/bob", aliceTok, nil, nil)

	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+proj1.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+proj2.GetName(), bobTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	remainingRows, err := h.ent.ProjectMember.Query().
		Where(
			projectmember.OrganizationIDEQ(org.GetOrganizationId()),
			projectmember.ActorTypeEQ(string(security.ActorTypeHuman)),
			projectmember.ActorIDEQ("bob"),
		).
		Count(t.Context())
	if err != nil || remainingRows != 0 {
		t.Fatalf("bob project_members SQLite count = (%d, %v), want 0", remainingRows, err)
	}
	for _, pname := range []string{proj1.GetName(), proj2.GetName()} {
		pMembers := new(resourcemanagerv1.ListProjectMembersResponse)
		h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+pname+"/members", aliceTok, nil, pMembers)
		for _, m := range pMembers.GetProjectMembers() {
			if m.GetActorId() == "bob" {
				t.Fatalf("bob project_members row survived RemoveOrganizationMember in %s", pname)
			}
		}
	}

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

func TestTransportAuthNIsolationAndServiceGRPCReadAccess(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	saTok := h.serviceAccountToken("sa-transport-01")
	readerSvcTok := h.serviceToken("reader-svc")
	unregisteredSvcTok := h.serviceToken("unregistered-svc")

	org := h.createTeamOrg(aliceTok, "grpc-org", "GRPC Org", "")
	proj := h.createProject(aliceTok, org.GetName(), "grpc-proj", "GRPC Project", "")
	sa := h.createServiceAccount(aliceTok, proj.GetName(), "reader-check", "Reader Check", "")

	// OpenAPI docs endpoint /docs/resourcemanager/ is anonymously reachable over HTTP.
	docsStatus, docsBody := h.doHTTP(http.MethodGet, "/docs/resourcemanager/", "", nil)
	if docsStatus != http.StatusOK || len(docsBody) == 0 {
		t.Fatalf("GET /docs/resourcemanager/ status=%d len=%d, want 200 non-empty", docsStatus, len(docsBody))
	}

	// HTTP rejects missing token and internal ServiceClaims token with 401.
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/organizations", "", nil, http.StatusUnauthorized, "")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/organizations", readerSvcTok, nil, http.StatusUnauthorized, "")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+org.GetName(), readerSvcTok, nil, http.StatusUnauthorized, "")

	// gRPC rejects missing token, HumanClaims token, and ServiceAccount TenantClaims token with Unauthenticated.
	if _, err := h.orgGRPC.GetOrganization(t.Context(), &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("gRPC missing token code=%v want=Unauthenticated (err=%v)", status.Code(err), err)
	}
	if _, err := h.orgGRPC.GetOrganization(h.grpcCtx(aliceTok), &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("gRPC HumanClaims token code=%v want=Unauthenticated (err=%v)", status.Code(err), err)
	}
	if _, err := h.projGRPC.GetProject(h.grpcCtx(saTok), &resourcemanagerv1.GetProjectRequest{Name: proj.GetName()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("gRPC ServiceAccount token code=%v want=Unauthenticated (err=%v)", status.Code(err), err)
	}

	// Authorized service (service_read_resourcemanager) reads organizations, projects, memberships & service accounts over gRPC.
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
	gotSA, err := h.saGRPC.GetServiceAccount(readerCtx, &resourcemanagerv1.GetServiceAccountRequest{Name: sa.GetName()})
	if err != nil || gotSA.GetServiceAccountId() != sa.GetServiceAccountId() {
		t.Fatalf("gRPC GetServiceAccount = (%+v, %v)", gotSA, err)
	}
	listSAs, err := h.saGRPC.ListServiceAccounts(readerCtx, &resourcemanagerv1.ListServiceAccountsRequest{Parent: proj.GetName()})
	if err != nil || len(listSAs.GetServiceAccounts()) != 1 {
		t.Fatalf("gRPC ListServiceAccounts = (%+v, %v)", listSAs, err)
	}
	listSAKeys, err := h.saGRPC.ListServiceAccountKeys(readerCtx, &resourcemanagerv1.ListServiceAccountKeysRequest{Parent: sa.GetName()})
	if err != nil || len(listSAKeys.GetKeys()) != 0 {
		t.Fatalf("gRPC ListServiceAccountKeys = (%+v, %v)", listSAKeys, err)
	}

	// Unregistered service receives PermissionDenied across read & write RPCs.
	unregCtx := h.grpcCtx(unregisteredSvcTok)
	if _, err := h.orgGRPC.GetOrganization(unregCtx, &resourcemanagerv1.GetOrganizationRequest{Name: org.GetName()}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered service GetOrganization code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
	if _, err := h.saGRPC.ListServiceAccounts(unregCtx, &resourcemanagerv1.ListServiceAccountsRequest{Parent: proj.GetName()}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered service ListServiceAccounts code=%v want=PermissionDenied (err=%v)", status.Code(err), err)
	}
}

func TestServiceAccountAndKeyLifecycleAndQuota(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")

	org := h.createTeamOrg(aliceTok, "sa-lifecycle-org", "SA Lifecycle Org", "")
	proj1 := h.createProject(aliceTok, org.GetName(), "app-one", "App One", "")
	proj2 := h.createProject(aliceTok, org.GetName(), "app-two", "App Two", "")

	// Invalid account_id syntax (non-letter prefix or single-character "a") rejected with 400 VALIDATOR.
	for _, badAccountID := range []string{"1bad-id", "a", "ab-"} {
		h.expectHTTPError(
			http.MethodPost,
			"/v1/resourcemanager/"+proj1.GetName()+"/serviceAccounts?accountId="+badAccountID,
			aliceTok,
			&resourcemanagerv1.ServiceAccount{},
			http.StatusBadRequest,
			"VALIDATOR",
		)
	}
	minLenSA := h.createServiceAccount(aliceTok, proj2.GetName(), "ab", "Min Len Bot", "")
	if minLenSA.GetAccountId() != "ab" {
		t.Fatalf("expected 2-char account_id 'ab' to succeed, got %+v", minLenSA)
	}

	sa := h.createServiceAccount(aliceTok, proj1.GetName(), "ci-deployer", "CI Deployer", "GitHub Actions bot")
	if sa.GetAccountId() != "ci-deployer" ||
		sa.GetOauth2ClientId() != "sa_"+sa.GetServiceAccountId() ||
		sa.GetParent() != proj1.GetName() ||
		sa.GetState() != resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE {
		t.Fatalf("unexpected created ServiceAccount: %+v", sa)
	}

	// Verify Identity OAuthClient registered with SERVICE_ACCOUNT actor_type, subject_id, audience, and 0 initial secrets.
	idClient, ok := h.identity.clientSnapshot(sa.GetOauth2ClientId())
	if !ok {
		t.Fatalf("expected OAuthClient %q in Identity", sa.GetOauth2ClientId())
	}
	if idClient.GetActorType() != identityv1.ClientActorType_CLIENT_ACTOR_TYPE_SERVICE_ACCOUNT ||
		idClient.GetSubjectId() != sa.GetServiceAccountId() ||
		!slices.Equal(idClient.GetAudiences(), []string{testAudience}) ||
		len(idClient.GetSecrets()) != 0 {
		t.Fatalf("unexpected registered OAuthClient: %+v", idClient)
	}

	// Duplicate account_id in same project fails with ALREADY_EXISTS; identical account_id in proj2 succeeds.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+proj1.GetName()+"/serviceAccounts?accountId=ci-deployer",
		aliceTok,
		&resourcemanagerv1.ServiceAccount{},
		http.StatusConflict,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_ALREADY_EXISTS.String(),
	)
	saOtherProj := h.createServiceAccount(aliceTok, proj2.GetName(), "ci-deployer", "", "")
	if saOtherProj.GetAccountId() != "ci-deployer" || saOtherProj.GetServiceAccountId() == sa.GetServiceAccountId() {
		t.Fatalf("expected distinct SA in proj2, got %+v", saOtherProj)
	}

	// GetServiceAccount & ListServiceAccounts read purely from local DB (zero GetOAuthClient RPCs).
	beforeGetCalls := h.identity.getCalls.Load()
	gotSA := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+sa.GetName(), aliceTok, nil, gotSA)
	listSA := new(resourcemanagerv1.ListServiceAccountsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+proj1.GetName()+"/serviceAccounts?includeTotal=true&filter="+url.QueryEscape("state = SERVICE_ACCOUNT_STATE_ACTIVE"), aliceTok, nil, listSA)
	if len(listSA.GetServiceAccounts()) != 1 || listSA.GetTotalSize() != 1 {
		t.Fatalf("ListServiceAccounts = %+v", listSA)
	}
	if afterGetCalls := h.identity.getCalls.Load(); afterGetCalls != beforeGetCalls {
		t.Fatalf("Get/ListServiceAccounts invoked Identity GetOAuthClient %d times, want 0", afterGetCalls-beforeGetCalls)
	}

	// UpdateServiceAccount with etag check and optional field clearing.
	h.expectHTTPError(
		http.MethodPatch,
		"/v1/resourcemanager/"+sa.GetName()+"?updateMask=display_name",
		aliceTok,
		&resourcemanagerv1.ServiceAccount{DisplayName: proto.String("Stale"), Etag: `W/"wrong"`},
		http.StatusConflict,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_ETAG_MISMATCH.String(),
	)
	updatedSA := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+sa.GetName()+"?updateMask=display_name,description",
		aliceTok,
		map[string]any{"displayName": "CI Deployer v2", "etag": sa.GetEtag()},
		updatedSA,
	)
	if updatedSA.GetDisplayName() != "CI Deployer v2" || updatedSA.Description != nil {
		t.Fatalf("UpdateServiceAccount = %+v", updatedSA)
	}

	// DisableServiceAccount & EnableServiceAccount (including idempotent repeat calls).
	disabledSA := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+sa.GetName()+":disable", aliceTok, map[string]any{"etag": updatedSA.GetEtag()}, disabledSA)
	if disabledSA.GetState() != resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_DISABLED {
		t.Fatalf("DisableServiceAccount = %+v", disabledSA)
	}
	if snap, _ := h.identity.clientSnapshot(sa.GetOauth2ClientId()); snap.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
		t.Fatalf("Identity status after DisableServiceAccount = %v, want DISABLED", snap.GetStatus())
	}
	// Repeat disable is idempotent.
	repeatDisabled := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+sa.GetName()+":disable", aliceTok, map[string]any{"etag": disabledSA.GetEtag()}, repeatDisabled)
	if repeatDisabled.GetEtag() != disabledSA.GetEtag() {
		t.Fatalf("idempotent DisableServiceAccount changed etag: %q vs %q", repeatDisabled.GetEtag(), disabledSA.GetEtag())
	}

	enabledSA := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+sa.GetName()+":enable", aliceTok, map[string]any{"etag": disabledSA.GetEtag()}, enabledSA)
	if enabledSA.GetState() != resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE {
		t.Fatalf("EnableServiceAccount = %+v", enabledSA)
	}
	if snap, _ := h.identity.clientSnapshot(sa.GetOauth2ClientId()); snap.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_ACTIVE {
		t.Fatalf("Identity status after EnableServiceAccount = %v, want ACTIVE", snap.GetStatus())
	}

	// Key management: past expires_time rejected with 400 INVALID_KEY_EXPIRATION.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+sa.GetName()+"/keys",
		aliceTok,
		&resourcemanagerv1.IssueServiceAccountKeyRequest{
			DisplayName: "expired",
			ExpiresTime: timestamppb.New(time.Now().Add(-1 * time.Hour)),
		},
		http.StatusBadRequest,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_INVALID_KEY_EXPIRATION.String(),
	)

	// Issue up to 5 keys, verify 6th fails with KEY_LIMIT_EXCEEDED.
	issuedKeys := make([]*resourcemanagerv1.ServiceAccountKey, 0, testMaxSecretsPerSA)
	for i := range testMaxSecretsPerSA {
		issued := new(resourcemanagerv1.IssueServiceAccountKeyResponse)
		h.mustHTTPProto(
			http.MethodPost,
			"/v1/resourcemanager/"+sa.GetName()+"/keys",
			aliceTok,
			&resourcemanagerv1.IssueServiceAccountKeyRequest{
				DisplayName: fmt.Sprintf("Key %d", i+1),
				ExpiresTime: timestamppb.New(time.Now().Add(24 * time.Hour)),
			},
			issued,
		)
		if !strings.HasPrefix(issued.GetClientSecret(), "pcs_") ||
			issued.GetKey().GetSecretPrefix() != issued.GetClientSecret()[:12] {
			t.Fatalf("unexpected issued key %d: %+v", i+1, issued)
		}
		issuedKeys = append(issuedKeys, issued.GetKey())
	}
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+sa.GetName()+"/keys",
		aliceTok,
		&resourcemanagerv1.IssueServiceAccountKeyRequest{DisplayName: "Overflow"},
		http.StatusConflict,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_KEY_LIMIT_EXCEEDED.String(),
	)

	// GetServiceAccountKey & paginated ListServiceAccountKeys.
	gotKey := new(resourcemanagerv1.ServiceAccountKey)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+issuedKeys[0].GetName(), aliceTok, nil, gotKey)
	if gotKey.GetKeyId() != issuedKeys[0].GetKeyId() || gotKey.GetDisplayName() != "Key 1" {
		t.Fatalf("GetServiceAccountKey = %+v", gotKey)
	}
	h.expectHTTPError(
		http.MethodGet,
		"/v1/resourcemanager/"+sa.GetName()+"/keys/nonexistent",
		aliceTok,
		nil,
		http.StatusNotFound,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_KEY_NOT_FOUND.String(),
	)

	keyPage1 := new(resourcemanagerv1.ListServiceAccountKeysResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+sa.GetName()+"/keys?pageSize=2", aliceTok, nil, keyPage1)
	if len(keyPage1.GetKeys()) != 2 || keyPage1.GetNextPageToken() == "" {
		t.Fatalf("ListServiceAccountKeys page1 = %+v", keyPage1)
	}
	keyPage2 := new(resourcemanagerv1.ListServiceAccountKeysResponse)
	h.mustHTTPProto(
		http.MethodGet,
		"/v1/resourcemanager/"+sa.GetName()+"/keys?pageSize=5&pageToken="+url.QueryEscape(keyPage1.GetNextPageToken()),
		aliceTok,
		nil,
		keyPage2,
	)
	if len(keyPage2.GetKeys()) != 3 || keyPage2.GetNextPageToken() != "" {
		t.Fatalf("ListServiceAccountKeys page2 = %+v", keyPage2)
	}

	// DeleteServiceAccountKey allows deleting ALL keys down to 0 active keys!
	for _, k := range issuedKeys {
		h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+k.GetName(), aliceTok, nil, nil)
	}
	afterDeleteKeys := new(resourcemanagerv1.ListServiceAccountKeysResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+sa.GetName()+"/keys", aliceTok, nil, afterDeleteKeys)
	if len(afterDeleteKeys.GetKeys()) != 0 {
		t.Fatalf("expected 0 remaining keys, got %d", len(afterDeleteKeys.GetKeys()))
	}
	h.expectHTTPError(
		http.MethodDelete,
		"/v1/resourcemanager/"+issuedKeys[0].GetName(),
		aliceTok,
		nil,
		http.StatusNotFound,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_KEY_NOT_FOUND.String(),
	)
}

func TestServiceAccountMultiRoleBindingsCrossOrgIsolationAndProjectCascade(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	bobTok := h.humanToken("bob")

	orgA := h.createTeamOrg(aliceTok, "sa-authz-org-a", "Org A", "")
	orgB := h.createTeamOrg(bobTok, "sa-authz-org-b", "Org B", "")

	projA1 := h.createProject(aliceTok, orgA.GetName(), "svc-home", "SA Home Project", "")
	projA2 := h.createProject(aliceTok, orgA.GetName(), "svc-sibling", "SA Sibling Project", "")
	projA3Unbound := h.createProject(aliceTok, orgA.GetName(), "svc-hidden", "Hidden Sibling Project", "")
	projB1 := h.createProject(bobTok, orgB.GetName(), "orgb-proj", "Org B Project", "")

	saActive := h.createServiceAccount(aliceTok, projA1.GetName(), "pipeline-bot", "Pipeline Bot", "")
	saManualDisabled := h.createServiceAccount(aliceTok, projA1.GetName(), "paused-bot", "Paused Bot", "")
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/"+saManualDisabled.GetName()+":disable", aliceTok, map[string]any{}, saManualDisabled)

	saTok := h.serviceAccountToken(saActive.GetServiceAccountId())

	// 1. Freshly provisioned ServiceAccount has zero permissions by default (403 on protected resources, human-only RPCs forbidden).
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName()+"/projects", saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName(), saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/organizations:ensurePersonal", saTok, &resourcemanagerv1.EnsurePersonalOrganizationRequest{}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodPost, "/v1/resourcemanager/organizations", saTok, &resourcemanagerv1.Organization{DisplayName: proto.String("Bot Org")}, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	saOrgs := new(resourcemanagerv1.ListOrganizationsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/organizations", saTok, nil, saOrgs)
	if len(saOrgs.GetOrganizations()) != 0 {
		t.Fatalf("service_account ListOrganizations len=%d, want 0", len(saOrgs.GetOrganizations()))
	}

	// 2. Bind ServiceAccount to parent project projA1 with out-of-order [VIEWER, EDITOR] (stably sorted to [EDITOR, VIEWER]) and sibling project projA2 with [ADMIN].
	saMem1 := h.addProjectActorMember(
		aliceTok,
		projA1.GetName(),
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT,
		saActive.GetServiceAccountId(),
		resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
		resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
	)
	wantMem1Name := projA1.GetName() + "/members/service_account-" + saActive.GetServiceAccountId()
	if saMem1.GetName() != wantMem1Name ||
		saMem1.GetActorType() != resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT ||
		!slices.Equal(saMem1.GetRoles(), []resourcemanagerv1.ProjectRole{
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR,
			resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER,
		}) {
		t.Fatalf("unexpected SA ProjectMember: %+v", saMem1)
	}

	h.addProjectActorMember(
		aliceTok,
		projA2.GetName(),
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT,
		saActive.GetServiceAccountId(),
		resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN,
	)

	// Add human alice as direct project viewer on projA1 as well to test ListProjectMembers filters.
	h.addProjectMember(aliceTok, projA1.GetName(), "alice", resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER)

	// 3. ListProjectMembers filtering by actor_type and roles containment (`:`).
	onlySAMembers := new(resourcemanagerv1.ListProjectMembersResponse)
	h.mustHTTPProto(
		http.MethodGet,
		"/v1/resourcemanager/"+projA1.GetName()+"/members?filter="+url.QueryEscape("actor_type = MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT"),
		aliceTok,
		nil,
		onlySAMembers,
	)
	if len(onlySAMembers.GetProjectMembers()) != 1 ||
		onlySAMembers.GetProjectMembers()[0].GetActorId() != saActive.GetServiceAccountId() ||
		onlySAMembers.GetProjectMembers()[0].GetAccountId() != saActive.GetAccountId() {
		t.Fatalf("filter actor_type = SERVICE_ACCOUNT got %+v", onlySAMembers.GetProjectMembers())
	}

	editorMembers := new(resourcemanagerv1.ListProjectMembersResponse)
	h.mustHTTPProto(
		http.MethodGet,
		"/v1/resourcemanager/"+projA1.GetName()+"/members?filter="+url.QueryEscape("roles : PROJECT_ROLE_EDITOR"),
		aliceTok,
		nil,
		editorMembers,
	)
	if len(editorMembers.GetProjectMembers()) != 1 || editorMembers.GetProjectMembers()[0].GetActorId() != saActive.GetServiceAccountId() {
		t.Fatalf("filter roles : PROJECT_ROLE_EDITOR got %+v", editorMembers.GetProjectMembers())
	}

	viewerMembers := new(resourcemanagerv1.ListProjectMembersResponse)
	h.mustHTTPProto(
		http.MethodGet,
		"/v1/resourcemanager/"+projA1.GetName()+"/members?filter="+url.QueryEscape("roles : PROJECT_ROLE_VIEWER"),
		aliceTok,
		nil,
		viewerMembers,
	)
	if len(viewerMembers.GetProjectMembers()) != 2 {
		t.Fatalf("filter roles : PROJECT_ROLE_VIEWER len=%d, want 2", len(viewerMembers.GetProjectMembers()))
	}

	// 4. ServiceAccount Bearer JWT over HTTP accesses bound projects, lists only bound projects in orgA, and is blocked from unbound/cross-org projects.
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), saTok, nil, new(resourcemanagerv1.Project))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), saTok, nil, new(resourcemanagerv1.Project))
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName()+"/serviceAccounts", saTok, nil, new(resourcemanagerv1.ListServiceAccountsResponse))
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA3Unbound.GetName(), saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+orgB.GetName()+"/projects", saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	saVisibleProjects := new(resourcemanagerv1.ListProjectsResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+orgA.GetName()+"/projects", saTok, nil, saVisibleProjects)
	if len(saVisibleProjects.GetProjects()) != 2 {
		t.Fatalf("SA ListProjects len=%d, want 2 (projA1 + projA2)", len(saVisibleProjects.GetProjects()))
	}

	// On projA1 (EDITOR+VIEWER), SA cannot update project metadata; on projA2 (ADMIN), SA CAN update project metadata!
	h.expectHTTPError(
		http.MethodPatch,
		"/v1/resourcemanager/"+projA1.GetName()+"?updateMask=display_name",
		saTok,
		&resourcemanagerv1.Project{DisplayName: proto.String("SA Forbidden Edit")},
		http.StatusForbidden,
		"SECURITY_ERROR_REASON_PERMISSION_DENIED",
	)
	saUpdatedProjA2 := new(resourcemanagerv1.Project)
	h.mustHTTPProto(
		http.MethodPatch,
		"/v1/resourcemanager/"+projA2.GetName()+"?updateMask=display_name",
		saTok,
		&resourcemanagerv1.Project{DisplayName: proto.String("Managed By SA")},
		saUpdatedProjA2,
	)
	if saUpdatedProjA2.GetDisplayName() != "Managed By SA" {
		t.Fatalf("SA ADMIN UpdateProject(projA2) = %+v", saUpdatedProjA2)
	}

	// 5. Cross-organization SA binding rejected with CROSS_ORGANIZATION_SERVICE_ACCOUNT; missing SA returns SERVICE_ACCOUNT_NOT_FOUND.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+projB1.GetName()+"/members",
		bobTok,
		&resourcemanagerv1.ProjectMember{
			ActorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
			ActorId:   proto.String(saActive.GetServiceAccountId()),
			Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
		},
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_CROSS_ORGANIZATION_SERVICE_ACCOUNT.String(),
	)
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+projA1.GetName()+"/members",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			ActorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT.Enum(),
			ActorId:   proto.String("nonexistent-sa-id"),
			Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
		},
		http.StatusNotFound,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_SERVICE_ACCOUNT_NOT_FOUND.String(),
	)

	// Personal organization also allows same-org ServiceAccount multi-project bindings while blocking other humans!
	personalOrg := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(http.MethodPost, "/v1/resourcemanager/organizations:ensurePersonal", aliceTok, &resourcemanagerv1.EnsurePersonalOrganizationRequest{}, personalOrg)
	pProj1 := h.createProject(aliceTok, personalOrg.GetName(), "p-one", "Personal 1", "")
	pProj2 := h.createProject(aliceTok, personalOrg.GetName(), "p-two", "Personal 2", "")
	personalSA := h.createServiceAccount(aliceTok, pProj1.GetName(), "personal-bot", "Personal Bot", "")
	h.addProjectActorMember(aliceTok, pProj2.GetName(), resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT, personalSA.GetServiceAccountId(), resourcemanagerv1.ProjectRole_PROJECT_ROLE_EDITOR)
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+pProj1.GetName()+"/members",
		aliceTok,
		&resourcemanagerv1.ProjectMember{
			ActorType: resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_HUMAN.Enum(),
			ActorId:   proto.String("bob"),
			Roles:     []resourcemanagerv1.ProjectRole{resourcemanagerv1.ProjectRole_PROJECT_ROLE_VIEWER},
		},
		http.StatusConflict,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_NOT_ORGANIZATION_MEMBER.String(),
	)

	// 6. DeleteProject soft-delete suspends saActive in Identity while preserving desired state = ACTIVE;
	// UndeleteProject resumes saActive while keeping saManualDisabled DISABLED!
	deletedProjA1 := new(resourcemanagerv1.Project)
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+projA1.GetName(), aliceTok, nil, deletedProjA1)

	if snap, _ := h.identity.clientSnapshot(saActive.GetOauth2ClientId()); snap.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
		t.Fatalf("after DeleteProject, saActive Identity status = %v, want DISABLED", snap.GetStatus())
	}
	saActiveDuringDelete := new(resourcemanagerv1.ServiceAccount)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+saActive.GetName(), aliceTok, nil, saActiveDuringDelete)
	if saActiveDuringDelete.GetState() != resourcemanagerv1.ServiceAccountState_SERVICE_ACCOUNT_STATE_ACTIVE {
		t.Fatalf("expected desired state ACTIVE preserved during project soft-delete, got %v", saActiveDuringDelete.GetState())
	}
	// Mutations under soft-deleted project fail with PROJECT_DELETED.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+saActive.GetName()+"/keys",
		aliceTok,
		&resourcemanagerv1.IssueServiceAccountKeyRequest{DisplayName: "blocked"},
		http.StatusConflict,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_PROJECT_DELETED.String(),
	)

	restoredProjA1 := new(resourcemanagerv1.Project)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+projA1.GetName()+":undelete",
		aliceTok,
		&resourcemanagerv1.UndeleteProjectRequest{Etag: deletedProjA1.GetEtag()},
		restoredProjA1,
	)
	if snap, _ := h.identity.clientSnapshot(saActive.GetOauth2ClientId()); snap.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_ACTIVE {
		t.Fatalf("after UndeleteProject, saActive Identity status = %v, want ACTIVE", snap.GetStatus())
	}
	if snap, _ := h.identity.clientSnapshot(saManualDisabled.GetOauth2ClientId()); snap.GetStatus() != identityv1.ClientStatus_CLIENT_STATUS_DISABLED {
		t.Fatalf("after UndeleteProject, manually disabled SA Identity status = %v, want DISABLED", snap.GetStatus())
	}

	// 7. DeleteServiceAccount permanently destroys Identity OAuthClient, DB service_accounts + project_members across projA1 & projA2, and OpenFGA tuples.
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+saActive.GetName(), aliceTok, nil, nil)

	if _, exists := h.identity.clientSnapshot(saActive.GetOauth2ClientId()); exists {
		t.Fatal("OAuthClient still exists in Identity after DeleteServiceAccount")
	}
	h.expectHTTPError(
		http.MethodGet,
		"/v1/resourcemanager/"+saActive.GetName(),
		aliceTok,
		nil,
		http.StatusNotFound,
		resourcemanagerv1.ServiceAccountErrorReason_SERVICE_ACCOUNT_ERROR_REASON_NOT_FOUND.String(),
	)
	// SA token immediately gets 403 on both projA1 and projA2.
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA1.GetName(), saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")
	h.expectHTTPError(http.MethodGet, "/v1/resourcemanager/"+projA2.GetName(), saTok, nil, http.StatusForbidden, "SECURITY_ERROR_REASON_PERMISSION_DENIED")

	remainingBindings, err := h.ent.ProjectMember.Query().
		Where(
			projectmember.ActorTypeEQ(string(security.ActorTypeServiceAccount)),
			projectmember.ActorIDEQ(saActive.GetServiceAccountId()),
		).
		Count(t.Context())
	if err != nil || remainingBindings != 0 {
		t.Fatalf("remaining SA project_members rows = (%d, %v), want 0", remainingBindings, err)
	}
	for _, pid := range []string{projA1.GetProjectId(), projA2.GetProjectId()} {
		for _, rel := range []string{"admin", "editor", "viewer"} {
			if h.fga.hasTuple("service_account:"+saActive.GetServiceAccountId(), rel, "project:"+pid) {
				t.Fatalf("stale OpenFGA SA tuple remained on project:%s rel=%s", pid, rel)
			}
		}
	}
}

func TestIntegrationMembershipEmailInviteAndDisplayFields(t *testing.T) {
	h := newRMTestHarness(t)
	h.users.seedUser("alice", "alice@plateau.local", "Alice Owner")
	h.users.seedUser("bob-001", "bob@plateau.local", "Bob Engineer")

	aliceTok := h.humanToken("alice")

	org := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/organizations?organization_id=email-team",
		aliceTok,
		&resourcemanagerv1.Organization{DisplayName: proto.String("Email Team")},
		org,
	)

	// Add member over HTTP using ?email=... without user_id.
	addedMember := new(resourcemanagerv1.OrganizationMember)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+org.GetName()+"/members?email="+url.QueryEscape("Bob@Plateau.Local"),
		aliceTok,
		&resourcemanagerv1.OrganizationMember{
			Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER.Enum(),
		},
		addedMember,
	)
	if addedMember.GetUserId() != "bob-001" || addedMember.GetEmail() != "bob@plateau.local" || addedMember.GetDisplayName() != "Bob Engineer" {
		t.Fatalf("added org member via email = %+v", addedMember)
	}

	// Non-existent email returns 404 MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND.
	h.expectHTTPError(
		http.MethodPost,
		"/v1/resourcemanager/"+org.GetName()+"/members?email="+url.QueryEscape("ghost@plateau.local"),
		aliceTok,
		&resourcemanagerv1.OrganizationMember{
			Role: resourcemanagerv1.OrganizationRole_ORGANIZATION_ROLE_MEMBER.Enum(),
		},
		http.StatusNotFound,
		resourcemanagerv1.MembershipErrorReason_MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND.String(),
	)

	// ListOrganizationMembers returns enriched email and display_name for all members.
	listResp := new(resourcemanagerv1.ListOrganizationMembersResponse)
	h.mustHTTPProto(http.MethodGet, "/v1/resourcemanager/"+org.GetName()+"/members", aliceTok, nil, listResp)
	if len(listResp.GetOrganizationMembers()) != 2 {
		t.Fatalf("org members count = %d, want 2", len(listResp.GetOrganizationMembers()))
	}
	for _, m := range listResp.GetOrganizationMembers() {
		if m.GetEmail() == "" || m.GetDisplayName() == "" {
			t.Fatalf("org member missing enriched display fields: %+v", m)
		}
	}
}

func TestIntegrationOpenFGATenantStateExclusionEndToEnd(t *testing.T) {
	h := newRMTestHarness(t)
	aliceTok := h.humanToken("alice")
	opsTok := h.humanToken("platform-ops")
	aliceActor := security.Actor{Type: security.ActorTypeHuman, ID: "alice"}

	org := h.createTeamOrg(aliceTok, "state-excl-org", "State Exclusion Org", "")
	proj := h.createProject(aliceTok, org.GetName(), "state-excl-proj", "State Exclusion Project", "")
	sa := h.createServiceAccount(aliceTok, proj.GetName(), "worker-bot", "Worker Bot", "")
	h.addProjectActorMember(
		aliceTok,
		proj.GetName(),
		resourcemanagerv1.MemberActorType_MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT,
		sa.GetServiceAccountId(),
		resourcemanagerv1.ProjectRole_PROJECT_ROLE_ADMIN,
	)
	saActor := security.Actor{Type: security.ActorTypeServiceAccount, ID: sa.GetServiceAccountId()}

	assertCheck := func(actor security.Actor, relation, resType, resID string, want bool) {
		t.Helper()
		got, err := h.authorizer.Check(t.Context(), actor, relation, resType, resID)
		if err != nil || got != want {
			t.Fatalf("Check(%v, %s, %s:%s) = (%v, %v), want %v", actor, relation, resType, resID, got, err, want)
		}
	}

	// Active baseline: human owner and project-admin SA both have full read/write permissions.
	for _, actor := range []security.Actor{aliceActor, saActor} {
		assertCheck(actor, biz.RelationCanView, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanInspect, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanEdit, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanAdmin, biz.ProjectResourceType, proj.GetProjectId(), true)
	}
	assertCheck(aliceActor, biz.RelationCanManage, biz.OrganizationResourceType, org.GetOrganizationId(), true)

	// 1. FreezeOrganization writes wildcard frozen tuples; writes are blocked while reads stay allowed.
	frozenOrg := new(resourcemanagerv1.Organization)
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+org.GetName()+":freeze",
		opsTok,
		&resourcemanagerv1.FreezeOrganizationRequest{Reason: "billing hold"},
		frozenOrg,
	)
	orgObj := "organization:" + org.GetOrganizationId()
	if !h.fga.hasTuple("user:*", biz.RelationFrozen, orgObj) || !h.fga.hasTuple("service_account:*", biz.RelationFrozen, orgObj) {
		t.Fatal("expected user:* and service_account:* frozen tuples on organization")
	}
	assertCheck(aliceActor, biz.RelationCanView, biz.OrganizationResourceType, org.GetOrganizationId(), true)
	assertCheck(aliceActor, biz.RelationCanManage, biz.OrganizationResourceType, org.GetOrganizationId(), false)
	for _, actor := range []security.Actor{aliceActor, saActor} {
		assertCheck(actor, biz.RelationCanView, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanInspect, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanEdit, biz.ProjectResourceType, proj.GetProjectId(), false)
		assertCheck(actor, biz.RelationCanAdmin, biz.ProjectResourceType, proj.GetProjectId(), false)
	}

	// 2. UnfreezeOrganization clears wildcard frozen tuples and restores write permissions.
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+org.GetName()+":unfreeze",
		opsTok,
		&resourcemanagerv1.UnfreezeOrganizationRequest{Etag: frozenOrg.GetEtag()},
		new(resourcemanagerv1.Organization),
	)
	if h.fga.hasTuple("user:*", biz.RelationFrozen, orgObj) || h.fga.hasTuple("service_account:*", biz.RelationFrozen, orgObj) {
		t.Fatal("expected frozen tuples cleared after UnfreezeOrganization")
	}
	assertCheck(aliceActor, biz.RelationCanManage, biz.OrganizationResourceType, org.GetOrganizationId(), true)
	for _, actor := range []security.Actor{aliceActor, saActor} {
		assertCheck(actor, biz.RelationCanEdit, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanAdmin, biz.ProjectResourceType, proj.GetProjectId(), true)
	}

	// 3. DeleteProject writes wildcard deleted tuples; downstream can_view and writes are blocked while can_inspect stays true.
	deletedProj := new(resourcemanagerv1.Project)
	h.mustHTTPProto(http.MethodDelete, "/v1/resourcemanager/"+proj.GetName(), aliceTok, nil, deletedProj)
	projObj := "project:" + proj.GetProjectId()
	if !h.fga.hasTuple("user:*", biz.RelationDeleted, projObj) || !h.fga.hasTuple("service_account:*", biz.RelationDeleted, projObj) {
		t.Fatal("expected user:* and service_account:* deleted tuples on project")
	}
	for _, actor := range []security.Actor{aliceActor, saActor} {
		assertCheck(actor, biz.RelationCanView, biz.ProjectResourceType, proj.GetProjectId(), false)
		assertCheck(actor, biz.RelationCanEdit, biz.ProjectResourceType, proj.GetProjectId(), false)
		assertCheck(actor, biz.RelationCanAdmin, biz.ProjectResourceType, proj.GetProjectId(), false)
		assertCheck(actor, biz.RelationCanInspect, biz.ProjectResourceType, proj.GetProjectId(), true)
	}

	// 4. UndeleteProject clears wildcard deleted tuples and restores all permissions.
	h.mustHTTPProto(
		http.MethodPost,
		"/v1/resourcemanager/"+proj.GetName()+":undelete",
		aliceTok,
		&resourcemanagerv1.UndeleteProjectRequest{Etag: deletedProj.GetEtag()},
		new(resourcemanagerv1.Project),
	)
	if h.fga.hasTuple("user:*", biz.RelationDeleted, projObj) || h.fga.hasTuple("service_account:*", biz.RelationDeleted, projObj) {
		t.Fatal("expected deleted tuples cleared after UndeleteProject")
	}
	for _, actor := range []security.Actor{aliceActor, saActor} {
		assertCheck(actor, biz.RelationCanView, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanEdit, biz.ProjectResourceType, proj.GetProjectId(), true)
		assertCheck(actor, biz.RelationCanAdmin, biz.ProjectResourceType, proj.GetProjectId(), true)
	}
}
