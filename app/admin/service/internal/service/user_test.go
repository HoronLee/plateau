package service

import (
	"context"
	"errors"
	"testing"
	"time"

	adminuserpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/admin/user/v1"
	crudpb "github.com/Servora-Kit/plateau/api/gen/go/plateau/crud/v1"
	identityv1 "github.com/Servora-Kit/plateau/api/gen/go/plateau/identity/v1"
	securityerrorspb "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/errors/v1"
	"github.com/Servora-Kit/plateau/app/admin/service/internal/biz"
	kerrors "github.com/go-kratos/kratos/v3/errors"
)

func TestUserErrorMatrixMapping(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	expiredCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()

	cases := []struct {
		name        string
		ctx         context.Context
		err         error
		wantCode    int32
		wantReason  string
		wantMessage string
	}{
		{
			name:       "caller canceled maps to 499 CLIENT_CLOSED",
			ctx:        canceledCtx,
			err:        context.Canceled,
			wantCode:   499,
			wantReason: "CLIENT_CLOSED",
		},
		{
			name:       "caller deadline exceeded maps to 504 GATEWAY_TIMEOUT",
			ctx:        expiredCtx,
			err:        context.DeadlineExceeded,
			wantCode:   504,
			wantReason: "GATEWAY_TIMEOUT",
		},
		{
			name:       "downstream deadline exceeded with live caller ctx maps to 503 DOWNSTREAM_UNAVAILABLE",
			err:        context.DeadlineExceeded,
			wantCode:   503,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "unauthenticated maps to 401 SECURITY_ERROR_REASON_UNAUTHENTICATED",
			err:        biz.ErrUnauthenticated,
			wantCode:   401,
			wantReason: securityerrorspb.SecurityErrorReason_SECURITY_ERROR_REASON_UNAUTHENTICATED.String(),
		},
		{
			name:       "self action forbidden maps to 403 SELF_ACTION_FORBIDDEN",
			err:        biz.ErrSelfActionForbidden,
			wantCode:   403,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_SELF_ACTION_FORBIDDEN.String(),
		},
		{
			name:       "target is admin maps to 403 TARGET_IS_ADMIN",
			err:        biz.ErrTargetIsAdmin,
			wantCode:   403,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_TARGET_IS_ADMIN.String(),
		},
		{
			name:       "invalid update mask maps to 400 INVALID_ARGUMENT",
			err:        biz.ErrInvalidUpdateMask,
			wantCode:   400,
			wantReason: "INVALID_ARGUMENT",
		},
		{
			name:        "CRUD_ERROR_REASON_INVALID_FILTER preserves downstream diagnostic message",
			err:         crudpb.ErrorCrudErrorReasonInvalidFilter("undeclared identifier 'displayName'"),
			wantCode:    400,
			wantReason:  crudpb.CrudErrorReason_CRUD_ERROR_REASON_INVALID_FILTER.String(),
			wantMessage: "undeclared identifier 'displayName'",
		},
		{
			name:        "downstream 400 INVALID_ARGUMENT preserves policy message",
			err:         kerrors.New(400, "INVALID_ARGUMENT", "password does not meet policy"),
			wantCode:    400,
			wantReason:  "INVALID_ARGUMENT",
			wantMessage: "password does not meet policy",
		},
		{
			name:       "downstream Identity not found maps to 404 USER_NOT_FOUND",
			err:        identityv1.ErrorUserErrorReasonNotFound("not found"),
			wantCode:   404,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_USER_NOT_FOUND.String(),
		},
		{
			name:       "downstream Identity already exists maps to 409 USER_ALREADY_EXISTS",
			err:        identityv1.ErrorUserErrorReasonAlreadyExists("exists"),
			wantCode:   409,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_USER_ALREADY_EXISTS.String(),
		},
		{
			name:       "downstream Identity invalid state maps to 409 INVALID_STATE",
			err:        identityv1.ErrorUserErrorReasonInvalidState("bad state"),
			wantCode:   409,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_INVALID_STATE.String(),
		},
		{
			name:       "downstream Identity etag mismatch maps to 409 ETAG_MISMATCH",
			err:        identityv1.ErrorUserErrorReasonEtagMismatch("stale etag"),
			wantCode:   409,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_ETAG_MISMATCH.String(),
		},
		{
			name:       "downstream Identity verification email failed maps to 503 VERIFICATION_EMAIL_FAILED",
			err:        identityv1.ErrorUserErrorReasonVerificationEmailFailed("smtp error"),
			wantCode:   503,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_VERIFICATION_EMAIL_FAILED.String(),
		},
		{
			name:       "downstream 401/403 service credential failure isolates to 503 DOWNSTREAM_UNAVAILABLE",
			err:        securityerrorspb.ErrorSecurityErrorReasonPermissionDenied("service:admin denied"),
			wantCode:   503,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
		{
			name:       "unknown internal error maps to 503 DOWNSTREAM_UNAVAILABLE without leaking raw message",
			err:        errors.New("raw sql/secret internal failure"),
			wantCode:   503,
			wantReason: adminuserpb.AdminUserErrorReason_ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE.String(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			mapped := userError(ctx, tc.err)
			se := kerrors.FromError(mapped)
			if se == nil {
				t.Fatalf("userError(%v) returned non-Kratos error: %v", tc.err, mapped)
			}
			if se.Code != tc.wantCode || se.Reason != tc.wantReason {
				t.Fatalf("userError(%v) = (%d, %q), want (%d, %q)", tc.err, se.Code, se.Reason, tc.wantCode, tc.wantReason)
			}
			if tc.wantMessage != "" && se.Message != tc.wantMessage {
				t.Fatalf("userError(%v) message = %q, want %q", tc.err, se.Message, tc.wantMessage)
			}
			if se.Message == "raw sql/secret internal failure" {
				t.Fatal("userError leaked raw internal error message")
			}
		})
	}
}
