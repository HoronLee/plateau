package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/HoronLee/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/HoronLee/plateau/api/gen/go/plateau/identity/v1"
	"github.com/HoronLee/plateau/app/admin/service/internal/biz"
	adminconf "github.com/HoronLee/plateau/app/admin/service/internal/conf/gen"
	"github.com/HoronLee/plateau/security/audit"
	"github.com/HoronLee/plateau/security/authn/session"
	"github.com/HoronLee/plateau/security/authz/openfga"
	httpsession "github.com/Servora-Kit/servora/security/session"
	"github.com/Servora-Kit/servora/transport/rules"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type testBrowser struct {
	manager *scs.SessionManager
	authn   *session.UserAuthenticator
}

func newTestBrowser(t *testing.T) *testBrowser {
	t.Helper()
	manager := scs.New()
	manager.Store = memstore.NewWithCleanupInterval(0)
	authn, err := session.NewUserAuthenticator(manager)
	if err != nil {
		t.Fatal(err)
	}
	return &testBrowser{manager: manager, authn: authn}
}

func (b *testBrowser) cookie(t *testing.T, userID string) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	httpsession.LoadAndSave(b.manager)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := session.SaveUser(r.Context(), b.manager, &identityv1.User{UserId: userID}); err != nil {
			t.Fatal(err)
		}
	})).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w.Result().Cookies()[0]
}

type fakeAccessUserRepo struct {
	biz.IdentityUserRepo
	getFn func(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error)
}

func (f *fakeAccessUserRepo) ListUsers(context.Context, *identityv1.ListUsersRequest) (*identityv1.ListUsersResponse, error) {
	return &identityv1.ListUsersResponse{}, nil
}

func (f *fakeAccessUserRepo) GetUser(ctx context.Context, req *identityv1.GetUserRequest) (*identityv1.User, error) {
	if f.getFn != nil {
		return f.getFn(ctx, req)
	}
	uid := strings.TrimPrefix(req.GetName(), "users/")
	return &identityv1.User{
		Name:          req.GetName(),
		UserId:        uid,
		Email:         proto.String(uid + "@plateau.local"),
		EmailVerified: true,
		Status:        identityv1.UserStatus_USER_STATUS_ACTIVE,
	}, nil
}

type fakeAccessSeedRepo struct{}

func (fakeAccessSeedRepo) HasSuperAdmin(context.Context) (bool, error)    { return true, nil }
func (fakeAccessSeedRepo) EnsureAdminTuple(context.Context, string) error { return nil }

func TestAccessServiceGetAccessAuthzAuditAndDownstreamIsolation(t *testing.T) {
	if _, err := NewAccessService(nil); err == nil {
		t.Fatal("NewAccessService(nil) succeeded, want error")
	}

	browser := newTestBrowser(t)
	fgaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Checks []struct {
				CorrelationID string `json:"correlation_id"`
				TupleKey      struct {
					User     string `json:"user"`
					Relation string `json:"relation"`
					Object   string `json:"object"`
				} `json:"tuple_key"`
			} `json:"checks"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		result := make(map[string]any, len(payload.Checks))
		for _, c := range payload.Checks {
			allowed := c.TupleKey.Object == "platform:default" &&
				c.TupleKey.User == "user:admin-1" &&
				(c.TupleKey.Relation == "access_admin" || c.TupleKey.Relation == "manage_users")
			result[c.CorrelationID] = map[string]any{"allowed": allowed}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"result": result})
	}))
	t.Cleanup(fgaSrv.Close)

	fgaSDK, err := fgaclient.NewSdkClient(&fgaclient.ClientConfiguration{
		ApiUrl:               fgaSrv.URL,
		StoreId:              "01H00000000000000000000000",
		AuthorizationModelId: "01H00000000000000000000001",
	})
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := openfga.NewDefault(fgaSDK)
	if err != nil {
		t.Fatal(err)
	}

	userRepo := &fakeAccessUserRepo{}
	seedInit, err := biz.NewSeedInitializer(
		&adminconf.Admin{BootstrapAdminEmail: proto.String("admin@plateau.local")},
		userRepo,
		fakeAccessSeedRepo{},
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := seedInit.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	uc, err := biz.NewAccessUsecase(authorizer, userRepo, seedInit, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewAccessService(uc)
	if err != nil {
		t.Fatal(err)
	}

	recAuditor := &authCaptureAuditor{}
	srv := khttp.NewServer(
		khttp.Timeout(5*time.Second),
		khttp.Filter(httpsession.LoadAndSave(browser.manager)),
		khttp.Middleware(
			session.Server(browser.authn, rules.WithFuncs(adminv1.AuthnRules)),
			audit.Server(recAuditor, rules.WithFuncs(adminv1.AuditRules)),
			openfga.Server(authorizer, rules.WithFuncs(adminv1.AuthzRules)),
		),
	)
	adminv1.RegisterAccessServiceHTTPServer(srv, svc)

	doGetAccess := func(cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://localhost:20020/v1/admin/access", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Missing session -> 401 and zero audit events.
	if w := doGetAccess(nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", w.Code)
	}

	// 2. Authorized admin -> 200 OK with User + Permissions, and zero read-only audit noise.
	admin := browser.cookie(t, "admin-1")
	okW := doGetAccess(admin)
	if okW.Code != http.StatusOK {
		t.Fatalf("GetAccess(admin-1) status = %d body = %s", okW.Code, okW.Body.String())
	}
	gotAccess := new(adminv1.GetAccessResponse)
	if err := protojson.Unmarshal(okW.Body.Bytes(), gotAccess); err != nil {
		t.Fatal(err)
	}
	if gotAccess.GetUser().GetUserId() != "admin-1" || !slices.Equal(gotAccess.GetPermissions(), []string{"access_admin", "manage_users"}) {
		t.Fatalf("unexpected GetAccess response: %+v", gotAccess)
	}
	if len(recAuditor.events) != 0 {
		t.Fatalf("authorized GetAccess emitted %d audit events, want 0", len(recAuditor.events))
	}

	// 3. Authenticated user without access_admin -> 403 SECURITY_ERROR_REASON_PERMISSION_DENIED + authz.denied audit event.
	deniedW := doGetAccess(browser.cookie(t, "member-1"))
	if deniedW.Code != http.StatusForbidden || !strings.Contains(deniedW.Body.String(), "SECURITY_ERROR_REASON_PERMISSION_DENIED") {
		t.Fatalf("GetAccess(member-1) = (%d, %s), want 403 SECURITY_ERROR_REASON_PERMISSION_DENIED", deniedW.Code, deniedW.Body.String())
	}
	if len(recAuditor.events) != 1 ||
		recAuditor.events[0].Type() != audit.AuthzDeniedEventType ||
		recAuditor.events[0].Subject() != adminv1.OperationAccessServiceGetAccess ||
		recAuditor.events[0].Extensions()[audit.ExtActorID] != "member-1" {
		t.Fatalf("unexpected denied GetAccess audit event: %+v", recAuditor.events)
	}

	// 4. Downstream Identity or OpenFGA failure -> 503 SECURITY_ERROR_REASON_UNAVAILABLE (never 401/403!).
	userRepo.getFn = func(context.Context, *identityv1.GetUserRequest) (*identityv1.User, error) {
		return nil, errors.New("identity grpc dial refused")
	}
	if w := doGetAccess(admin); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SECURITY_ERROR_REASON_UNAVAILABLE") {
		t.Fatalf("GetAccess(identity down) = (%d, %s), want 503 SECURITY_ERROR_REASON_UNAVAILABLE", w.Code, w.Body.String())
	}

	userRepo.getFn = nil
	fgaSrv.Close()
	if w := doGetAccess(admin); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SECURITY_ERROR_REASON_UNAVAILABLE") {
		t.Fatalf("GetAccess(openfga down) = (%d, %s), want 503 SECURITY_ERROR_REASON_UNAVAILABLE", w.Code, w.Body.String())
	}
}
