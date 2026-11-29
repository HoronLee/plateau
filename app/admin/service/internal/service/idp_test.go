package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	adminidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/idp/v1"
	crudpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/crud/v1"
	iamidpv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/idp/v1"
	userpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/iam/user/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	"github.com/Servora-Kit/plateau/security"
	"github.com/Servora-Kit/plateau/security/audit"
	authnsession "github.com/Servora-Kit/plateau/security/authn/session"
	"github.com/Servora-Kit/plateau/security/authz/openfga"
	httpsession "github.com/Servora-Kit/plateau/security/session"
	_ "github.com/Servora-Kit/servora/transport/server/http"
	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	khttp "github.com/go-kratos/kratos/v3/transport/http"
	fgaclient "github.com/openfga/go-sdk/client"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

type fakeIAMIdentityProviderRepo struct {
	createFn  func(context.Context, *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	getFn     func(context.Context, *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	listFn    func(context.Context, *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error)
	updateFn  func(context.Context, *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	disableFn func(context.Context, *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	enableFn  func(context.Context, *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error)
	deleteFn  func(context.Context, *iamidpv1.DeleteIdentityProviderRequest) error
}

func (f *fakeIAMIdentityProviderRepo) CreateIdentityProvider(ctx context.Context, req *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	if f.createFn != nil {
		return f.createFn(ctx, req)
	}
	return &iamidpv1.IdentityProvider{}, nil
}

func (f *fakeIAMIdentityProviderRepo) GetIdentityProvider(ctx context.Context, req *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	if f.getFn != nil {
		return f.getFn(ctx, req)
	}
	return &iamidpv1.IdentityProvider{}, nil
}

func (f *fakeIAMIdentityProviderRepo) ListIdentityProviders(ctx context.Context, req *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
	if f.listFn != nil {
		return f.listFn(ctx, req)
	}
	return &iamidpv1.ListIdentityProvidersResponse{}, nil
}

func (f *fakeIAMIdentityProviderRepo) UpdateIdentityProvider(ctx context.Context, req *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	if f.updateFn != nil {
		return f.updateFn(ctx, req)
	}
	return &iamidpv1.IdentityProvider{}, nil
}

func (f *fakeIAMIdentityProviderRepo) DisableIdentityProvider(ctx context.Context, req *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	if f.disableFn != nil {
		return f.disableFn(ctx, req)
	}
	return &iamidpv1.IdentityProvider{}, nil
}

func (f *fakeIAMIdentityProviderRepo) EnableIdentityProvider(ctx context.Context, req *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
	if f.enableFn != nil {
		return f.enableFn(ctx, req)
	}
	return &iamidpv1.IdentityProvider{}, nil
}

func (f *fakeIAMIdentityProviderRepo) DeleteIdentityProvider(ctx context.Context, req *iamidpv1.DeleteIdentityProviderRequest) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, req)
	}
	return nil
}

func TestIdentityProviderServiceValidationAndErrorMapping(t *testing.T) {
	if _, err := NewIdentityProviderService(nil); err == nil {
		t.Fatal("NewIdentityProviderService(nil) succeeded, want error")
	}

	repo := &fakeIAMIdentityProviderRepo{}
	uc, err := biz.NewIdentityProviderUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewIdentityProviderService(uc)
	if err != nil {
		t.Fatal(err)
	}

	// Non-human actors (anonymous and service) -> 401 SECURITY_ERROR_REASON_UNAUTHENTICATED across methods.
	for _, badCtx := range []context.Context{
		context.Background(),
		security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeService, ID: "admin"}),
	} {
		if _, err := svc.ListIdentityProviders(badCtx, &adminidpv1.ListIdentityProvidersRequest{}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("ListIdentityProviders(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
		if _, err := svc.GetIdentityProvider(badCtx, &adminidpv1.GetIdentityProviderRequest{Name: "identityProviders/google"}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("GetIdentityProvider(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
		if _, err := svc.CreateIdentityProvider(badCtx, &adminidpv1.CreateIdentityProviderRequest{IdentityProvider: &iamidpv1.IdentityProvider{}}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("CreateIdentityProvider(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
		if _, err := svc.UpdateIdentityProvider(badCtx, &adminidpv1.UpdateIdentityProviderRequest{IdentityProvider: &iamidpv1.IdentityProvider{Name: "identityProviders/google"}}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("UpdateIdentityProvider(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
		if _, err := svc.DisableIdentityProvider(badCtx, &adminidpv1.DisableIdentityProviderRequest{Name: "identityProviders/google"}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("DisableIdentityProvider(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
		if _, err := svc.EnableIdentityProvider(badCtx, &adminidpv1.EnableIdentityProviderRequest{Name: "identityProviders/google"}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("EnableIdentityProvider(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
		if _, err := svc.DeleteIdentityProvider(badCtx, &adminidpv1.DeleteIdentityProviderRequest{Name: "identityProviders/google"}); !securityerrorspb.IsSecurityErrorReasonUnauthenticated(err) {
			t.Fatalf("DeleteIdentityProvider(non-human) err = %v, want 401 UNAUTHENTICATED", err)
		}
	}

	adminCtx := security.WithActor(context.Background(), security.Actor{Type: security.ActorTypeHuman, ID: "admin-1"})

	// Request validation checks before downstream RPC.
	for _, badName := range []string{"", "users/123", "identityProviders/", "identityProviders/a/b"} {
		if _, err := svc.GetIdentityProvider(adminCtx, &adminidpv1.GetIdentityProviderRequest{Name: badName}); !crudpb.IsCrudErrorReasonInvalidResourceName(err) {
			t.Fatalf("GetIdentityProvider(%q) err = %v, want CRUD_ERROR_REASON_INVALID_RESOURCE_NAME", badName, err)
		}
		if _, err := svc.UpdateIdentityProvider(adminCtx, &adminidpv1.UpdateIdentityProviderRequest{
			IdentityProvider: &iamidpv1.IdentityProvider{Name: badName},
		}); !crudpb.IsCrudErrorReasonInvalidResourceName(err) {
			t.Fatalf("UpdateIdentityProvider(%q) err = %v, want CRUD_ERROR_REASON_INVALID_RESOURCE_NAME", badName, err)
		}
		if _, err := svc.DisableIdentityProvider(adminCtx, &adminidpv1.DisableIdentityProviderRequest{Name: badName}); !crudpb.IsCrudErrorReasonInvalidResourceName(err) {
			t.Fatalf("DisableIdentityProvider(%q) err = %v, want CRUD_ERROR_REASON_INVALID_RESOURCE_NAME", badName, err)
		}
		if _, err := svc.EnableIdentityProvider(adminCtx, &adminidpv1.EnableIdentityProviderRequest{Name: badName}); !crudpb.IsCrudErrorReasonInvalidResourceName(err) {
			t.Fatalf("EnableIdentityProvider(%q) err = %v, want CRUD_ERROR_REASON_INVALID_RESOURCE_NAME", badName, err)
		}
		if _, err := svc.DeleteIdentityProvider(adminCtx, &adminidpv1.DeleteIdentityProviderRequest{Name: badName}); !crudpb.IsCrudErrorReasonInvalidResourceName(err) {
			t.Fatalf("DeleteIdentityProvider(%q) err = %v, want CRUD_ERROR_REASON_INVALID_RESOURCE_NAME", badName, err)
		}
	}

	if _, err := svc.CreateIdentityProvider(adminCtx, &adminidpv1.CreateIdentityProviderRequest{}); kerrors.Code(err) != 400 {
		t.Fatalf("CreateIdentityProvider(nil identity_provider) err = %v, want 400", err)
	}
	if _, err := svc.UpdateIdentityProvider(adminCtx, &adminidpv1.UpdateIdentityProviderRequest{}); kerrors.Code(err) != 400 {
		t.Fatalf("UpdateIdentityProvider(nil identity_provider) err = %v, want 400", err)
	}

	// Complete downstream IdentityProviderErrorReason, CRUD_ERROR_REASON_*, and 503 isolation matrix.
	cases := []struct {
		name        string
		err         error
		wantCode    int32
		wantReason  string
		wantMessage string
	}{
		{
			name:       "NOT_FOUND -> 404 ADMIN_IDENTITY_PROVIDER_ERROR_REASON_NOT_FOUND",
			err:        iamidpv1.ErrorIdentityProviderErrorReasonNotFound("missing"),
			wantCode:   404,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_NOT_FOUND.String(),
		},
		{
			name:       "ALREADY_EXISTS -> 409 ADMIN_IDENTITY_PROVIDER_ERROR_REASON_ALREADY_EXISTS",
			err:        iamidpv1.ErrorIdentityProviderErrorReasonAlreadyExists("duplicate idp_id"),
			wantCode:   409,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_ALREADY_EXISTS.String(),
		},
		{
			name:        "INVALID_CONFIG preserves downstream readable message",
			err:         iamidpv1.ErrorIdentityProviderErrorReasonInvalidConfig("issuer must use https scheme"),
			wantCode:    400,
			wantReason:  adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_INVALID_CONFIG.String(),
			wantMessage: "issuer must use https scheme",
		},
		{
			name:        "INVALID_CONFIG blank message falls back to default message",
			err:         iamidpv1.ErrorIdentityProviderErrorReasonInvalidConfig("   "),
			wantCode:    400,
			wantReason:  adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_INVALID_CONFIG.String(),
			wantMessage: "invalid identity provider configuration",
		},
		{
			name:       "INVALID_STATE -> 409 ADMIN_IDENTITY_PROVIDER_ERROR_REASON_INVALID_STATE",
			err:        iamidpv1.ErrorIdentityProviderErrorReasonInvalidState("already disabled"),
			wantCode:   409,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_INVALID_STATE.String(),
		},
		{
			name:       "ETAG_MISMATCH -> 409 ADMIN_IDENTITY_PROVIDER_ERROR_REASON_ETAG_MISMATCH",
			err:        iamidpv1.ErrorIdentityProviderErrorReasonEtagMismatch("stale etag"),
			wantCode:   409,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_ETAG_MISMATCH.String(),
		},
		{
			name:       "UNSPECIFIED (500) -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        iamidpv1.ErrorIdentityProviderErrorReasonUnspecified("unexpected iam error"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:        "CRUD_ERROR_REASON_INVALID_FILTER -> 400 pass-through reason and message",
			err:         crudpb.ErrorCrudErrorReasonInvalidFilter("unsupported filter field"),
			wantCode:    400,
			wantReason:  crudpb.CrudErrorReason_CRUD_ERROR_REASON_INVALID_FILTER.String(),
			wantMessage: "unsupported filter field",
		},
		{
			name:        "CRUD_ERROR_REASON_INVALID_FIELD_MASK -> 400 pass-through reason and message",
			err:         crudpb.ErrorCrudErrorReasonInvalidFieldMask("immutable field template"),
			wantCode:    400,
			wantReason:  crudpb.CrudErrorReason_CRUD_ERROR_REASON_INVALID_FIELD_MASK.String(),
			wantMessage: "immutable field template",
		},
		{
			name:        "CRUD_ERROR_REASON_INVALID_PAGE_TOKEN -> 400 pass-through reason and message",
			err:         crudpb.ErrorCrudErrorReasonInvalidPageToken("bad cursor"),
			wantCode:    400,
			wantReason:  crudpb.CrudErrorReason_CRUD_ERROR_REASON_INVALID_PAGE_TOKEN.String(),
			wantMessage: "bad cursor",
		},
		{
			name:       "CRUD_ERROR_REASON_INTERNAL (500) -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        crudpb.ErrorCrudErrorReasonInternal("internal crud invariant"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "gRPC InvalidArgument -> 400 INVALID_ARGUMENT",
			err:        status.Error(codes.InvalidArgument, "malformed field"),
			wantCode:   400,
			wantReason: "INVALID_ARGUMENT",
		},
		{
			name:       "gRPC Unavailable -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        status.Error(codes.Unavailable, "iam unreachable"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "gRPC DeadlineExceeded with live caller ctx -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        status.Error(codes.DeadlineExceeded, "downstream rpc timeout"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "context.DeadlineExceeded from downstream with live caller ctx -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        context.DeadlineExceeded,
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "downstream service JWT 401 -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        securityerrorspb.ErrorSecurityErrorReasonUnauthenticated("bad m2m token"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "downstream OpenFGA 403 -> 503 DOWNSTREAM_UNAVAILABLE",
			err:        securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("missing service:admin manage_idps"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "raw internal error -> 503 DOWNSTREAM_UNAVAILABLE without leaking message",
			err:        errors.New("sensitive aes-gcm key material error"),
			wantCode:   503,
			wantReason: adminidpv1.AdminIdentityProviderErrorReason_ADMIN_IDENTITY_PROVIDER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo.listFn = func(context.Context, *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
				return nil, tc.err
			}
			_, gotErr := svc.ListIdentityProviders(adminCtx, &adminidpv1.ListIdentityProvidersRequest{})
			se := kerrors.FromError(gotErr)
			if se == nil || se.Code != tc.wantCode || se.Reason != tc.wantReason {
				t.Fatalf("ListIdentityProviders(%s) = %+v, want (%d, %q)", tc.name, se, tc.wantCode, tc.wantReason)
			}
			if tc.wantMessage != "" && se.Message != tc.wantMessage {
				t.Fatalf("ListIdentityProviders(%s) message = %q, want %q", tc.name, se.Message, tc.wantMessage)
			}
			if strings.Contains(se.Message, "sensitive aes-gcm key material error") {
				t.Fatalf("raw internal error leaked into client message: %q", se.Message)
			}
		})
	}

	// Caller's own canceled or deadline-exceeded context -> 499 / 504.
	canceledCtx, cancel := context.WithCancel(adminCtx)
	cancel()
	repo.listFn = func(ctx context.Context, _ *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
		return nil, ctx.Err()
	}
	if _, err := svc.ListIdentityProviders(canceledCtx, &adminidpv1.ListIdentityProvidersRequest{}); kerrors.Code(err) != 499 {
		t.Fatalf("caller canceled code = %d, want 499", kerrors.Code(err))
	}

	expiredCtx, cancelDeadline := context.WithDeadline(adminCtx, time.Now().Add(-time.Second))
	defer cancelDeadline()
	if _, err := svc.ListIdentityProviders(expiredCtx, &adminidpv1.ListIdentityProvidersRequest{}); kerrors.Code(err) != 504 {
		t.Fatalf("caller deadline exceeded code = %d, want 504", kerrors.Code(err))
	}
}

func TestIdentityProviderServiceHTTPMiddlewareAuditAndSecretRedaction(t *testing.T) {
	const (
		createPlaintextSecret = "{{SECRET_0021idpcreatesecret}}"
		updatePlaintextSecret = "{{SECRET_0022idprotatesecret}}"
		adminOrigin           = "http://localhost:10012"
	)

	// Verify audit.RedactClone clears nested IdentityProvider.client_secret to "" without mutating originals.
	origCreateReq := &adminidpv1.CreateIdentityProviderRequest{
		IdentityProviderId: "google",
		IdentityProvider: &iamidpv1.IdentityProvider{
			DisplayName:  proto.String("Google"),
			ClientId:     proto.String("google-client-id"),
			ClientSecret: proto.String(createPlaintextSecret),
		},
	}
	redactedCreateReq := audit.RedactClone(origCreateReq).(*adminidpv1.CreateIdentityProviderRequest)
	if redactedCreateReq.GetIdentityProvider().ClientSecret == nil ||
		redactedCreateReq.GetIdentityProvider().GetClientSecret() != "" ||
		origCreateReq.GetIdentityProvider().GetClientSecret() != createPlaintextSecret {
		t.Fatalf("CreateIdentityProviderRequest RedactClone broken: redacted=%q orig=%q",
			redactedCreateReq.GetIdentityProvider().GetClientSecret(),
			origCreateReq.GetIdentityProvider().GetClientSecret())
	}

	origUpdateReq := &adminidpv1.UpdateIdentityProviderRequest{
		IdentityProvider: &iamidpv1.IdentityProvider{
			Name:         "identityProviders/google",
			ClientSecret: proto.String(updatePlaintextSecret),
		},
	}
	redactedUpdateReq := audit.RedactClone(origUpdateReq).(*adminidpv1.UpdateIdentityProviderRequest)
	if redactedUpdateReq.GetIdentityProvider().ClientSecret == nil ||
		redactedUpdateReq.GetIdentityProvider().GetClientSecret() != "" ||
		origUpdateReq.GetIdentityProvider().GetClientSecret() != updatePlaintextSecret {
		t.Fatalf("UpdateIdentityProviderRequest RedactClone broken: redacted=%q orig=%q",
			redactedUpdateReq.GetIdentityProvider().GetClientSecret(),
			origUpdateReq.GetIdentityProvider().GetClientSecret())
	}

	// Build Kratos HTTP server with real AuthN -> Audit -> OpenFGA AuthZ rules for IdentityProviderService.
	fgaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			TupleKey struct {
				User     string `json:"user"`
				Relation string `json:"relation"`
				Object   string `json:"object"`
			} `json:"tuple_key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.Header().Set("Content-Type", "application/json")
		allowed := (payload.TupleKey.User == "user:admin-1" || payload.TupleKey.User == "service:m2m-caller") &&
			payload.TupleKey.Relation == "manage_idps" &&
			payload.TupleKey.Object == "admin:global"
		if allowed {
			_, _ = w.Write([]byte(`{"allowed":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"allowed":false}`))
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

	var logBuf bytes.Buffer
	prevDefaultLogger := slog.Default()
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(prevDefaultLogger) })

	var capturedCreateSecret, capturedUpdateSecret, capturedUpdateName string
	repo := &fakeIAMIdentityProviderRepo{
		listFn: func(_ context.Context, _ *iamidpv1.ListIdentityProvidersRequest) (*iamidpv1.ListIdentityProvidersResponse, error) {
			total := int64(1)
			return &iamidpv1.ListIdentityProvidersResponse{
				IdentityProviders: []*iamidpv1.IdentityProvider{{Name: "identityProviders/google", IdpId: "google"}},
				TotalSize:         &total,
			}, nil
		},
		getFn: func(_ context.Context, req *iamidpv1.GetIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
			return &iamidpv1.IdentityProvider{Name: req.GetName(), IdpId: "google"}, nil
		},
		createFn: func(_ context.Context, req *iamidpv1.CreateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
			if req.GetIdentityProviderId() == "dup-idp" {
				return nil, iamidpv1.ErrorIdentityProviderErrorReasonAlreadyExists("already exists")
			}
			capturedCreateSecret = req.GetIdentityProvider().GetClientSecret()
			id := req.GetIdentityProviderId()
			if id == "" {
				id = "idp_auto123"
			}
			return &iamidpv1.IdentityProvider{
				Name:               "identityProviders/" + id,
				IdpId:              id,
				DisplayName:        proto.String(req.GetIdentityProvider().GetDisplayName()),
				HasClientSecret:    true,
				ClientSecretPrefix: "gsec****",
				CallbackUrl:        "http://iam.plateau.localhost:8080/v1/iam/authn/idp/" + id + "/callback",
				Etag:               "etag-1",
			}, nil
		},
		updateFn: func(_ context.Context, req *iamidpv1.UpdateIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
			capturedUpdateSecret = req.GetIdentityProvider().GetClientSecret()
			capturedUpdateName = req.GetIdentityProvider().GetName()
			return &iamidpv1.IdentityProvider{
				Name:               req.GetIdentityProvider().GetName(),
				IdpId:              "google",
				DisplayName:        proto.String(req.GetIdentityProvider().GetDisplayName()),
				HasClientSecret:    true,
				ClientSecretPrefix: "rot_****",
				Etag:               "etag-2",
			}, nil
		},
		disableFn: func(_ context.Context, req *iamidpv1.DisableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
			return &iamidpv1.IdentityProvider{
				Name:   req.GetName(),
				IdpId:  "google",
				Status: iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_DISABLED,
				Etag:   "etag-3",
			}, nil
		},
		enableFn: func(_ context.Context, req *iamidpv1.EnableIdentityProviderRequest) (*iamidpv1.IdentityProvider, error) {
			return &iamidpv1.IdentityProvider{
				Name:   req.GetName(),
				IdpId:  "google",
				Status: iamidpv1.IdentityProviderStatus_IDENTITY_PROVIDER_STATUS_ACTIVE,
				Etag:   "etag-4",
			}, nil
		},
	}

	uc, err := biz.NewIdentityProviderUsecase(repo)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewIdentityProviderService(uc)
	if err != nil {
		t.Fatal(err)
	}

	mgr := scs.New()
	mgr.Store = memstore.NewWithCleanupInterval(0)
	userAuthn, err := authnsession.NewUserAuthenticator(mgr)
	if err != nil {
		t.Fatal(err)
	}
	recAuditor := &authCaptureAuditor{}
	browserFilter, err := httpsession.NewFilter(mgr, httpsession.FilterConfig{
		PublicOrigin: adminOrigin,
		JSONPrefixes: []string{"/v1/admin/"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Optional test header hook ONLY used in one sub-assertion to prove non-human actors reaching the usecase are rejected even if AuthN/AuthZ were satisfied.
	serviceActorInjector := func(next middleware.Handler) middleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			if tr, ok := khttp.RequestFromServerContext(ctx); ok && tr.Header.Get("X-Test-Service-Actor") == "1" {
				ctx = security.WithActor(ctx, security.Actor{Type: security.ActorTypeService, ID: "m2m-caller"})
			}
			return next(ctx, req)
		}
	}

	srv := khttp.NewServer(
		khttp.Filter(browserFilter),
		khttp.Middleware(
			authnsession.Server(userAuthn, security.WithRulesFuncs(adminidpv1.AuthnRules)),
			serviceActorInjector,
			audit.Server(recAuditor, security.WithRulesFuncs(adminidpv1.AuditRules)),
			openfga.Server(authorizer, security.WithRulesFuncs(adminidpv1.AuthzRules)),
		),
	)
	adminidpv1.RegisterIdentityProviderServiceHTTPServer(srv, svc)

	issueSessionCookie := func(userID, email string) *http.Cookie {
		w := httptest.NewRecorder()
		httpsession.LoadAndSave(mgr)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if saveErr := authnsession.SaveUser(r.Context(), mgr, &userpb.User{
				Name:   "users/" + userID,
				UserId: userID,
				Email:  &email,
			}); saveErr != nil {
				t.Errorf("SaveUser(%s): %v", userID, saveErr)
			}
			w.WriteHeader(http.StatusNoContent)
		})).ServeHTTP(w, httptest.NewRequest(http.MethodGet, adminOrigin+"/", nil))
		for _, ck := range w.Result().Cookies() {
			if ck.Name == mgr.Cookie.Name {
				return ck
			}
		}
		t.Fatalf("missing session cookie for %s", userID)
		return nil
	}

	execHTTP := func(method, path, body string, ck *http.Cookie, extraHeaders ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, adminOrigin+path, strings.NewReader(body))
		if method != http.MethodGet && method != http.MethodHead {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", adminOrigin)
		}
		for i := 0; i+1 < len(extraHeaders); i += 2 {
			req.Header.Set(extraHeaders[i], extraHeaders[i+1])
		}
		if ck != nil {
			req.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Unauthenticated request -> 401.
	if w := execHTTP(http.MethodGet, "/v1/admin/identity-providers", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", w.Code)
	}

	// 2. Authenticated user lacking manage_idps -> 403 + authz denied audit event even on AUDIT_MODE_DISABLED endpoint.
	viewerCookie := issueSessionCookie("viewer-1", "viewer@plateau.local")
	if w := execHTTP(http.MethodGet, "/v1/admin/identity-providers", "", viewerCookie); w.Code != http.StatusForbidden {
		t.Fatalf("unauthorized viewer status = %d, want 403", w.Code)
	}
	if len(recAuditor.events) != 1 ||
		recAuditor.events[0].Type() != audit.AuthzDeniedEventType ||
		recAuditor.events[0].Extensions()[audit.ExtActorID] != "viewer-1" {
		t.Fatalf("expected 1 authz denied event for viewer-1, got %+v", recAuditor.events)
	}

	// 3. Non-human actor reaching handler -> 401 SECURITY_ERROR_REASON_UNAUTHENTICATED enforced by requireHumanActor.
	recAuditor.events = nil
	adminCookie := issueSessionCookie("admin-1", "admin@plateau.local")
	if w := execHTTP(http.MethodGet, "/v1/admin/identity-providers", "", adminCookie, "X-Test-Service-Actor", "1"); w.Code != http.StatusUnauthorized {
		t.Fatalf("non-human actor status = %d body = %s, want 401", w.Code, w.Body.String())
	}

	// 4. Authorized human admin read-only endpoints -> 200 OK & zero audit events.
	if w := execHTTP(http.MethodGet, "/v1/admin/identity-providers?pageSize=20&includeTotal=true", "", adminCookie); w.Code != http.StatusOK {
		t.Fatalf("ListIdentityProviders status = %d body = %s", w.Code, w.Body.String())
	}
	if w := execHTTP(http.MethodGet, "/v1/admin/identityProviders/google", "", adminCookie); w.Code != http.StatusOK {
		t.Fatalf("GetIdentityProvider status = %d body = %s", w.Code, w.Body.String())
	}
	if len(recAuditor.events) != 0 {
		t.Fatalf("read-only endpoints emitted %d audit events, want 0", len(recAuditor.events))
	}

	// 5. Execute all mutating operations + auto-generated ID create + failed duplicate create; verify audit & secret redaction.
	createW := execHTTP(http.MethodPost, "/v1/admin/identity-providers", `{
		"identityProviderId": "google",
		"identityProvider": {
			"displayName": "Google",
			"template": "IDENTITY_PROVIDER_TEMPLATE_GOOGLE",
			"clientId": "google-client-id",
			"clientSecret": "`+createPlaintextSecret+`",
			"allowAutoSignup": true,
			"emailLinkingPolicy": "EMAIL_LINKING_POLICY_PROMPT_PASSWORD"
		}
	}`, adminCookie)
	if createW.Code != http.StatusOK {
		t.Fatalf("CreateIdentityProvider status = %d body = %s", createW.Code, createW.Body.String())
	}
	gotCreate := new(iamidpv1.IdentityProvider)
	if err := protojson.Unmarshal(createW.Body.Bytes(), gotCreate); err != nil {
		t.Fatal(err)
	}
	if gotCreate.GetName() != "identityProviders/google" || gotCreate.GetClientSecret() != "" || !gotCreate.GetHasClientSecret() {
		t.Fatalf("unexpected CreateIdentityProvider response: %+v", gotCreate)
	}
	if capturedCreateSecret != createPlaintextSecret {
		t.Fatalf("downstream CreateIdentityProvider received secret = %q, want %q", capturedCreateSecret, createPlaintextSecret)
	}

	// Create without explicit identityProviderId records downstream-assigned canonical resource name.
	autoCreateW := execHTTP(http.MethodPost, "/v1/admin/identity-providers", `{
		"identityProvider": {
			"displayName": "GitHub",
			"template": "IDENTITY_PROVIDER_TEMPLATE_GITHUB",
			"clientId": "gh-client-id",
			"clientSecret": "`+createPlaintextSecret+`"
		}
	}`, adminCookie)
	if autoCreateW.Code != http.StatusOK {
		t.Fatalf("CreateIdentityProvider(auto id) status = %d body = %s", autoCreateW.Code, autoCreateW.Body.String())
	}

	updateW := execHTTP(http.MethodPatch, "/v1/admin/identityProviders/google?updateMask=display_name,client_secret", `{
		"displayName": "Google Renamed",
		"clientSecret": "`+updatePlaintextSecret+`",
		"etag": "etag-1"
	}`, adminCookie)
	if updateW.Code != http.StatusOK {
		t.Fatalf("UpdateIdentityProvider status = %d body = %s", updateW.Code, updateW.Body.String())
	}
	if capturedUpdateSecret != updatePlaintextSecret || capturedUpdateName != "identityProviders/google" {
		t.Fatalf("downstream UpdateIdentityProvider got name=%q secret=%q", capturedUpdateName, capturedUpdateSecret)
	}

	if w := execHTTP(http.MethodPost, "/v1/admin/identityProviders/google:disable", `{"etag":"etag-2"}`, adminCookie); w.Code != http.StatusOK {
		t.Fatalf("DisableIdentityProvider status = %d body = %s", w.Code, w.Body.String())
	}
	if w := execHTTP(http.MethodPost, "/v1/admin/identityProviders/google:enable", `{"etag":"etag-3"}`, adminCookie); w.Code != http.StatusOK {
		t.Fatalf("EnableIdentityProvider status = %d body = %s", w.Code, w.Body.String())
	}
	if w := execHTTP(http.MethodDelete, "/v1/admin/identityProviders/google?etag=etag-4", "", adminCookie); w.Code != http.StatusOK {
		t.Fatalf("DeleteIdentityProvider status = %d body = %s", w.Code, w.Body.String())
	}

	// Failed CreateIdentityProvider with duplicate slug -> 409 and audit records candidate resource name + redacted secret.
	if w := execHTTP(http.MethodPost, "/v1/admin/identity-providers", `{
		"identityProviderId": "dup-idp",
		"identityProvider": {
			"displayName": "Duplicate",
			"clientSecret": "`+createPlaintextSecret+`"
		}
	}`, adminCookie); w.Code != http.StatusConflict {
		t.Fatalf("CreateIdentityProvider(dup) status = %d, want 409", w.Code)
	}

	wantOps := []struct {
		subject     string
		resName     string
		outcome     string
		errCode     string
		checkSecret bool
	}{
		{adminidpv1.OperationIdentityProviderServiceCreateIdentityProvider, "identityProviders/google", audit.OutcomeSuccess, "", true},
		{adminidpv1.OperationIdentityProviderServiceCreateIdentityProvider, "identityProviders/idp_auto123", audit.OutcomeSuccess, "", true},
		{adminidpv1.OperationIdentityProviderServiceUpdateIdentityProvider, "identityProviders/google", audit.OutcomeSuccess, "", true},
		{adminidpv1.OperationIdentityProviderServiceDisableIdentityProvider, "identityProviders/google", audit.OutcomeSuccess, "", false},
		{adminidpv1.OperationIdentityProviderServiceEnableIdentityProvider, "identityProviders/google", audit.OutcomeSuccess, "", false},
		{adminidpv1.OperationIdentityProviderServiceDeleteIdentityProvider, "identityProviders/google", audit.OutcomeSuccess, "", false},
		{adminidpv1.OperationIdentityProviderServiceCreateIdentityProvider, "identityProviders/dup-idp", audit.OutcomeFailure, "ADMIN_IDENTITY_PROVIDER_ERROR_REASON_ALREADY_EXISTS", true},
	}
	if len(recAuditor.events) != len(wantOps) {
		t.Fatalf("captured %d audit events, want %d", len(recAuditor.events), len(wantOps))
	}

	for i, want := range wantOps {
		ev := recAuditor.events[i]
		exts := ev.Extensions()
		if ev.Type() != audit.DefaultRPCEventType ||
			ev.Subject() != want.subject ||
			exts[audit.ExtCategory] != audit.CategoryResource ||
			exts[audit.ExtActorType] != "human" ||
			exts[audit.ExtActorID] != "admin-1" ||
			exts[audit.ExtResourceType] != identityProviderResourceType ||
			exts[audit.ExtResourceName] != want.resName ||
			exts[audit.ExtOutcome] != want.outcome {
			t.Fatalf("event[%d] mismatch: subject=%q exts=%+v, want %+v", i, ev.Subject(), exts, want)
		}
		if want.errCode != "" && exts[audit.ExtErrorCode] != want.errCode {
			t.Fatalf("event[%d] errorcode = %v, want %q", i, exts[audit.ExtErrorCode], want.errCode)
		}

		if want.checkSecret {
			var payload struct {
				IdentityProvider struct {
					ClientSecret *string `json:"client_secret"`
				} `json:"identity_provider"`
			}
			if err := json.Unmarshal(ev.Data(), &payload); err != nil {
				t.Fatalf("event[%d] unmarshal data: %v", i, err)
			}
			if payload.IdentityProvider.ClientSecret == nil || *payload.IdentityProvider.ClientSecret != "" {
				t.Fatalf("event[%d] identity_provider.client_secret = %v, want empty string \"\"", i, payload.IdentityProvider.ClientSecret)
			}
		}

		rawEventJSON, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		combined := string(rawEventJSON) + "\n" + string(ev.Data())
		for _, secret := range []string{createPlaintextSecret, updatePlaintextSecret} {
			if strings.Contains(combined, secret) {
				t.Fatalf("event[%d] (%s) leaked %q into CloudEvents payload: %s", i, ev.Subject(), secret, combined)
			}
		}
	}

	logs := logBuf.String()
	for _, secret := range []string{createPlaintextSecret, updatePlaintextSecret} {
		if strings.Contains(logs, secret) {
			t.Fatalf("plaintext secret %q leaked into slog output: %s", secret, logs)
		}
	}
}
