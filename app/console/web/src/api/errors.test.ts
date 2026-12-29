import assert from "node:assert/strict"
import test from "node:test"

import { ServiceErrorReason } from "@plateau/api/plateau/cloudrun/v1/service.errors"
import { ApplicationErrorReason } from "@plateau/api/plateau/devops/v1/application.errors"
import { EnvErrorReason } from "@plateau/api/plateau/devops/v1/env.errors"
import { MembershipErrorReason } from "@plateau/api/plateau/resourcemanager/v1/membership.errors"
import { OrganizationErrorReason } from "@plateau/api/plateau/resourcemanager/v1/organization.errors"
import { ServiceAccountErrorReason } from "@plateau/api/plateau/resourcemanager/v1/service_account.errors"
import { ApiError } from "@servora/proto-utils/errors"

import {
  clearReauthState,
  decideReauthAction,
  isReauthCircuitOpen,
  type ReauthStorageLike,
} from "./reauth.ts"
import { resolveConsoleError } from "./errors.ts"

function makeMemoryStorage(): ReauthStorageLike {
  const store = new Map<string, string>()
  return {
    getItem: (key) => store.get(key) ?? null,
    setItem: (key, value) => {
      store.set(key, value)
    },
    removeItem: (key) => {
      store.delete(key)
    },
  }
}

function makeKratosError(
  reason: string,
  httpStatus: number,
  message = reason,
  service = "ResourceManager",
  method = "Test"
): ApiError {
  return new ApiError({
    kind: "http",
    message,
    httpStatus,
    responseBody: {
      code: httpStatus,
      reason,
      message,
    },
    service,
    method,
  })
}

test("resolveConsoleError maps 401 unauthenticated and 429 rate-limit gateway errors", () => {
  const unauth = makeKratosError("SECURITY_ERROR_REASON_UNAUTHENTICATED", 401)
  const resolvedUnauth = resolveConsoleError(unauth)
  assert.equal(resolvedUnauth.isUnauthenticated, true)
  assert.equal(resolvedUnauth.isForbidden, false)

  const rateLimited = makeKratosError("RATE_LIMITED", 429, "too many requests")
  const resolvedRateLimit = resolveConsoleError(rateLimited)
  assert.equal(resolvedRateLimit.isUnauthenticated, false)
  assert.equal(resolvedRateLimit.message, "请求过于频繁，请稍候片刻再试。")
})

test("Cloud Run reports quota separately from throttling and never echoes a rejected spec", () => {
  for (const reason of Object.values(ServiceErrorReason)) {
    const status = reason === ServiceErrorReason.SERVICE_ERROR_REASON_QUOTA_EXCEEDED ? 429 : 400
    const feedback = resolveConsoleError(makeKratosError(reason, status, "sensitive input", "ServiceService"), "未知错误")
    if (reason === ServiceErrorReason.SERVICE_ERROR_REASON_UNSPECIFIED) {
      assert.equal(feedback.message, "未知错误")
    } else {
      assert.notEqual(feedback.message, "未知错误")
      assert.doesNotMatch(feedback.message, /sensitive input/)
      if (status === 429) assert.match(feedback.message, /配额/)
    }
  }
})

test("Cloud Run hides unrecognized validation messages without changing other products", () => {
  for (const reason of ["VALIDATION", "CRUD_ERROR_REASON_INVALID_FIELD_VALUE"]) {
    for (const service of ["ServiceService", "RevisionService"]) {
      const error = makeKratosError(reason, 400, "sensitive input", service)
      assert.equal(resolveConsoleError(error, "提交失败").message, "提交失败")
    }
  }
  const logs = makeKratosError("SERVICE_ERROR_REASON_LOG_UNAVAILABLE", 503, "sensitive input", "RevisionService")
  assert.equal(resolveConsoleError(logs).message, "日志服务暂时不可用，请稍后重试。")
  assert.equal(resolveConsoleError(makeKratosError("VALIDATION", 400, "检查项目名称")).message, "检查项目名称")
})

test("Cloud Run 读取失败时指向查询条件或版本状态，不要求修改服务配置", () => {
  const invalid = "SERVICE_ERROR_REASON_INVALID_SPEC"
  for (const method of ["ListRevisionLogs", "WatchRevisionLogs"]) {
    const error = makeKratosError(invalid, 400, "sensitive input", "RevisionService", method)
    assert.match(resolveConsoleError(error).message, /日志.*重新查询/)
  }
  const events = makeKratosError(invalid, 400, "sensitive input", "ServiceService", "ListServiceEvents")
  assert.match(resolveConsoleError(events).message, /事件.*筛选/)
  const conflict = makeKratosError("SERVICE_ERROR_REASON_CONFLICT", 409, "conflict", "RevisionService", "WatchRevisionLogs")
  assert.match(resolveConsoleError(conflict).message, /版本.*追踪/)
})

test("resolveConsoleError maps ResourceManager domain error reasons", () => {
  const userNotFound = makeKratosError(
    MembershipErrorReason.MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND,
    404
  )
  assert.equal(
    resolveConsoleError(userNotFound).message,
    "未找到该邮箱对应的已激活账号，请确认对方已在账号中心完成注册与邮箱验证。"
  )

  const activeProjects = makeKratosError(
    OrganizationErrorReason.ORGANIZATION_ERROR_REASON_HAS_ACTIVE_PROJECTS,
    409
  )
  assert.equal(
    resolveConsoleError(activeProjects).message,
    "该组织下仍存在未删除的项目，请先删除全部项目后再删除组织。"
  )

  const keyLimit = makeKratosError(
    ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_KEY_LIMIT_EXCEEDED,
    409
  )
  assert.equal(
    resolveConsoleError(keyLimit).message,
    "单个服务账号最多同时保留 5 把密钥，请先删除旧密钥后再轮换。"
  )
})

test("resolveConsoleError handles transport kinds and generic 403 forbidden", () => {
  const timeoutErr = new ApiError({
    kind: "timeout",
    message: "timed out",
    service: "ProjectService",
    method: "ListProjects",
  })
  assert.equal(
    resolveConsoleError(timeoutErr).message,
    "请求响应超时，请检查网络连接后重试。"
  )

  const forbidden = makeKratosError(
    "SECURITY_ERROR_REASON_PERMISSION_DENIED",
    403
  )
  const resolvedForbidden = resolveConsoleError(forbidden)
  assert.equal(resolvedForbidden.isForbidden, true)
  assert.equal(
    resolvedForbidden.message,
    "你当前的权限不足以执行此操作。"
  )
})

test("Git 托管平台返回的原因附在提示后，缺失时只显示通用提示", () => {
  const withDetail = makeKratosError(
    "REPO_CONN_ERROR_REASON_GIT_AUTH_FAILED",
    400,
    "token does not have at least one of required scope(s): [read:user]",
    "RepoConnService",
    "DiscoverRepos"
  )
  assert.equal(
    resolveConsoleError(withDetail).message,
    "访问令牌无效或权限不足：token does not have at least one of required scope(s): [read:user]"
  )

  const withoutDetail = makeKratosError(
    "PIPELINE_ERROR_REASON_GIT_AUTH_FAILED",
    502,
    "",
    "PipelineService",
    "ListPipelines"
  )
  assert.equal(
    resolveConsoleError(withoutDetail).message,
    "读取代码仓库失败，访问令牌无效或权限不足。"
  )
})

test("resolveConsoleError maps DevOps Env and Application domain error reasons", () => {
  const envInUse = makeKratosError(
    EnvErrorReason.ENV_ERROR_REASON_IN_USE,
    409,
    "env is still referenced",
    "EnvService",
    "DeleteEnv"
  )
  assert.equal(
    resolveConsoleError(envInUse).message,
    "该环境仍被应用引用，请先在应用设置中解除关联后再删除。"
  )

  const appEnvNotFound = makeKratosError(
    ApplicationErrorReason.APPLICATION_ERROR_REASON_ENV_NOT_FOUND,
    404,
    "env not found",
    "ApplicationService",
    "CreateApplication"
  )
  assert.equal(
    resolveConsoleError(appEnvNotFound).message,
    "所引用的部署环境不存在，请刷新后重新选择。"
  )
})

test("decideReauthAction escalates reload -> logout -> circuit_open to prevent infinite refresh loops", () => {
  const storage = makeMemoryStorage()
  const t0 = 1_000_000

  assert.equal(decideReauthAction(t0, storage), "reload")
  assert.equal(isReauthCircuitOpen(t0 + 1_000, storage), false)

  // Still 401 within 15s (e.g. stale gateway cookie with wrong audience) -> force /oauth2/logout
  assert.equal(decideReauthAction(t0 + 2_000, storage), "logout")
  assert.equal(isReauthCircuitOpen(t0 + 3_000, storage), true)

  // Still 401 right after logout -> trip circuit breaker instead of infinite reload
  assert.equal(decideReauthAction(t0 + 4_000, storage), "circuit_open")

  // Automatic time-window expiration also recovers after 30s without requiring query-time clearReauthState()
  assert.equal(isReauthCircuitOpen(t0 + 35_000, storage), false)
  assert.equal(decideReauthAction(t0 + 35_000, storage), "reload")

  // Explicit manual re-login button calls clearReauthState to reset immediately
  clearReauthState(storage)
  assert.equal(isReauthCircuitOpen(t0 + 36_000, storage), false)
  assert.equal(decideReauthAction(t0 + 36_000, storage), "reload")
})
