package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	adminv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	jwtconfpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/authn/jwt/v1"
	jwtkeypb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/jwt/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	adminconf "github.com/Servora-Kit/plateau/app/admin/service/internal/conf/gen"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	authnjwt "github.com/Servora-Kit/plateau/security/authn/jwt"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type testHumanJWTEnv struct {
	authn     *authnjwt.Authenticator
	mintToken func(userID string) string
}

func newTestHumanJWTEnv(t *testing.T) *testHumanJWTEnv {
	t.Helper()
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const keyID = "test-admin-http-kid"

	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/keys" {
			http.NotFound(w, r)
			return
		}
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
	}))
	t.Cleanup(jwksSrv.Close)

	authn, cleanup, err := authnjwt.NewDefault(&jwtconfpb.JwtAuthnConfig{
		Issuer:   jwksSrv.URL,
		Audience: "admin",
		Jwks:     &jwtkeypb.JWKS{Uri: jwksSrv.URL + "/keys"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)

	mintToken := func(userID string) string {
		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, authnjwt.AccessClaims{
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    jwksSrv.URL,
				Subject:   userID,
				Audience:  jwt.ClaimStrings{"admin"},
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(10 * time.Minute)),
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

	return &testHumanJWTEnv{
		authn:     authn,
		mintToken: mintToken,
	}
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
		Name:   req.GetName(),
		UserId: uid,
		Email:  proto.String(uid + "@plateau.local"),
		Status: identityv1.UserStatus_USER_STATUS_ACTIVE,
	}, nil
}

type fakeAccessSeedRepo struct{}

func (fakeAccessSeedRepo) HasSuperAdmin(context.Context) (bool, error)    { return true, nil }
func (fakeAccessSeedRepo) EnsureAdminTuple(context.Context, string) error { return nil }

func TestAccessServiceGetAccessAuthzAuditAndDownstreamIsolation(t *testing.T) {
	if _, err := NewAccessService(nil); err == nil {
		t.Fatal("NewAccessService(nil) succeeded, want error")
	}

	jwtEnv := newTestHumanJWTEnv(t)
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
		khttp.Middleware(
			authnjwt.ServerFor[authnjwt.HumanClaims](jwtEnv.authn, security.WithRulesFuncs(adminv1.AuthnRules)),
			audit.Server(recAuditor, security.WithRulesFuncs(adminv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(adminv1.AuthzRules)),
		),
	)
	adminv1.RegisterAccessServiceHTTPServer(srv, svc)

	doGetAccess := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://localhost:20020/v1/admin/access", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Missing Bearer token -> 401 and zero audit events.
	if w := doGetAccess(""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", w.Code)
	}

	// 2. Authorized admin -> 200 OK with User + Permissions, and zero read-only audit noise.
	okW := doGetAccess(jwtEnv.mintToken("admin-1"))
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
	deniedW := doGetAccess(jwtEnv.mintToken("member-1"))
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
	if w := doGetAccess(jwtEnv.mintToken("admin-1")); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SECURITY_ERROR_REASON_UNAVAILABLE") {
		t.Fatalf("GetAccess(identity down) = (%d, %s), want 503 SECURITY_ERROR_REASON_UNAVAILABLE", w.Code, w.Body.String())
	}

	userRepo.getFn = nil
	fgaSrv.Close()
	if w := doGetAccess(jwtEnv.mintToken("admin-1")); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "SECURITY_ERROR_REASON_UNAVAILABLE") {
		t.Fatalf("GetAccess(openfga down) = (%d, %s), want 503 SECURITY_ERROR_REASON_UNAVAILABLE", w.Code, w.Body.String())
	}
}
