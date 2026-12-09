import assert from "node:assert/strict";
import { test } from "node:test";
import { classifyApiError } from "@horonlee/plateau-utils/client";
import { CrudErrorReason } from "@horonlee/plateau-utils/error-reasons/plateau/crud/v1/errors";
import { LroErrorReason } from "@horonlee/plateau-utils/error-reasons/plateau/lro/v1/errors";
import { SecurityErrorReason } from "@horonlee/plateau-utils/error-reasons/plateau/security/errors/v1/errors";
import { ApiError } from "@servora/proto-utils/errors";

test("classifyApiError handles non-ApiError values", () => {
  const err = classifyApiError(new Error("boom"));
  assert.equal(err.kind, "unknown");
  assert.equal(err.serverMessage, "boom");
  assert.equal(err.isCrudError, false);
  assert.equal(err.isSecurityError, false);
  assert.equal(err.isLroError, false);

  const primitive = classifyApiError("oops");
  assert.equal(primitive.kind, "unknown");
  assert.equal(primitive.serverMessage, undefined);
});

test("classifyApiError classifies transport errors", () => {
  const cancelled = classifyApiError(
    new ApiError({
      kind: "cancelled",
      message: "aborted",
      service: "blog",
      method: "ListPosts",
    }),
  );
  assert.equal(cancelled.kind, "cancelled");
  assert.equal(cancelled.isTimeout, false);
  assert.equal(cancelled.service, "blog");

  const timeout = classifyApiError(
    new ApiError({
      kind: "timeout",
      message: "timed out",
      service: "blog",
      method: "ListPosts",
    }),
  );
  assert.equal(timeout.kind, "timeout");
  assert.equal(timeout.isTimeout, true);
});

test("classifyApiError extracts Kratos reason and recognizes CRUD & Security enums", () => {
  const crudErr = classifyApiError(
    new ApiError({
      kind: "http",
      message: "HTTP failed",
      httpStatus: 400,
      service: "blog",
      method: "ListPosts",
      responseBody: {
        code: 400,
        reason: CrudErrorReason.CRUD_ERROR_REASON_INVALID_FILTER,
        message: "invalid filter syntax",
        metadata: { field: "status" },
      },
    }),
  );
  assert.equal(crudErr.kind, "http");
  assert.equal(crudErr.httpStatus, 400);
  assert.equal(crudErr.reason, CrudErrorReason.CRUD_ERROR_REASON_INVALID_FILTER);
  assert.equal(crudErr.crudReason, CrudErrorReason.CRUD_ERROR_REASON_INVALID_FILTER);
  assert.equal(crudErr.isCrudError, true);
  assert.equal(crudErr.isSecurityError, false);
  assert.equal(crudErr.serverMessage, "invalid filter syntax");
  assert.deepEqual(crudErr.metadata, { field: "status" });

  const secErr = classifyApiError(
    new ApiError({
      kind: "http",
      message: "HTTP failed",
      httpStatus: 401,
      service: "blog",
      method: "GetSession",
      responseBody: {
        code: 401,
        reason: SecurityErrorReason.SECURITY_ERROR_REASON_UNAUTHENTICATED,
        message: "authentication required",
      },
    }),
  );
  assert.equal(secErr.isSecurityError, true);
  assert.equal(secErr.isUnauthenticated, true);
  assert.equal(secErr.isForbidden, false);
  assert.equal(
    secErr.securityReason,
    SecurityErrorReason.SECURITY_ERROR_REASON_UNAUTHENTICATED,
  );

  const gatewayTimeout = classifyApiError(
    new ApiError({
      kind: "http",
      message: "HTTP failed",
      httpStatus: 504,
      service: "blog",
      method: "SearchPublicPosts",
      responseBody: {
        code: 504,
        reason: "GATEWAY_TIMEOUT",
        message: "request deadline exceeded",
      },
    }),
  );
  assert.equal(gatewayTimeout.isTimeout, true);

  const lroErr = classifyApiError(
    new ApiError({
      kind: "http",
      message: "HTTP failed",
      httpStatus: 409,
      service: "cloudsql",
      method: "BackupInstance",
      responseBody: {
        code: 409,
        reason: LroErrorReason.LRO_ERROR_REASON_REQUEST_ID_CONFLICT,
        message: "request_id already bound to another target_resource",
      },
    }),
  );
  assert.equal(lroErr.isLroError, true);
  assert.equal(
    lroErr.lroReason,
    LroErrorReason.LRO_ERROR_REASON_REQUEST_ID_CONFLICT,
  );
  assert.equal(lroErr.isCrudError, false);
  assert.equal(lroErr.isSecurityError, false);
});

test("classifyApiError recognizes cross-workspace structural ApiError instances", () => {
  const foreignErr = Object.assign(new Error("HTTP failed"), {
    name: "ApiError",
    kind: "http",
    httpStatus: 403,
    service: "admin",
    method: "DeleteUser",
    responseBody: {
      code: 403,
      reason: SecurityErrorReason.SECURITY_ERROR_REASON_PERMISSION_DENIED,
      message: "permission denied",
    },
  });
  const classified = classifyApiError(foreignErr);
  assert.equal(classified.kind, "http");
  assert.equal(classified.httpStatus, 403);
  assert.equal(classified.isForbidden, true);
  assert.equal(
    classified.securityReason,
    SecurityErrorReason.SECURITY_ERROR_REASON_PERMISSION_DENIED,
  );
});
