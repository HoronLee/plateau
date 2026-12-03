import assert from "node:assert/strict"
import test from "node:test"

import { AccountErrorReason } from "@plateau/api/plateau/identity/v1/account_service.errors"
import { AuthnErrorReason } from "@plateau/api/plateau/identity/v1/authn_service.errors"
import { ApiError } from "@servora/proto-utils/errors"

import {
  accountErrorReason,
  authnErrorReason,
  isIdentityAlreadyLinked,
  isIdpLinkPasswordRequired,
  isIdpUnavailable,
  isInvalidConfirmEmail,
  isLastLoginMethod,
  isReauthRequired,
  parseLoginIdpError,
  parseSecurityIdpCallback,
  requestErrorMessage,
} from "./errors.ts"

function makeKratosApiError(reason: string, httpStatus = 400): ApiError {
  return new ApiError({
    kind: "http",
    message: reason,
    httpStatus,
    responseBody: {
      code: httpStatus,
      reason,
      message: reason,
    },
    service: "TestService",
    method: "TestMethod",
  })
}

test("authnErrorReason and accountErrorReason recognize external IdP error reasons", () => {
  const unavailable = makeKratosApiError(
    AuthnErrorReason.AUTHN_ERROR_REASON_IDP_UNAVAILABLE,
    503
  )
  assert.equal(
    authnErrorReason(unavailable),
    AuthnErrorReason.AUTHN_ERROR_REASON_IDP_UNAVAILABLE
  )
  assert.equal(isIdpUnavailable(unavailable), true)
  assert.equal(
    requestErrorMessage(unavailable),
    "外部身份服务暂时不可用，请稍后重试"
  )

  const passwordRequired = makeKratosApiError(
    AuthnErrorReason.AUTHN_ERROR_REASON_IDP_LINK_PASSWORD_REQUIRED,
    409
  )
  assert.equal(isIdpLinkPasswordRequired(passwordRequired), true)
  assert.equal(
    requestErrorMessage(passwordRequired),
    "该邮箱已关联已有账户，请输入当前本地密码完成验证与关联"
  )

  const lastMethod = makeKratosApiError(
    AccountErrorReason.ACCOUNT_ERROR_REASON_LAST_LOGIN_METHOD,
    409
  )
  assert.equal(
    accountErrorReason(lastMethod),
    AccountErrorReason.ACCOUNT_ERROR_REASON_LAST_LOGIN_METHOD
  )
  assert.equal(isLastLoginMethod(lastMethod), true)
  assert.equal(
    requestErrorMessage(lastMethod),
    "这是您唯一的登录方式，请先设置登录密码或关联其他第三方账号后再解绑"
  )

  const alreadyLinked = makeKratosApiError(
    AccountErrorReason.ACCOUNT_ERROR_REASON_IDENTITY_ALREADY_LINKED,
    409
  )
  assert.equal(isIdentityAlreadyLinked(alreadyLinked), true)
  assert.equal(requestErrorMessage(alreadyLinked), "该第三方账号已绑定其他用户")

  const reauthRequired = makeKratosApiError(
    AccountErrorReason.ACCOUNT_ERROR_REASON_REAUTH_REQUIRED,
    403
  )
  assert.equal(isReauthRequired(reauthRequired), true)
  assert.equal(
    requestErrorMessage(reauthRequired),
    "为保障安全，注销无密码账户需在最近 10 分钟内完成过登录验证"
  )

  const invalidConfirmEmail = makeKratosApiError(
    AccountErrorReason.ACCOUNT_ERROR_REASON_INVALID_CONFIRM_EMAIL,
    400
  )
  assert.equal(isInvalidConfirmEmail(invalidConfirmEmail), true)
  assert.equal(
    requestErrorMessage(invalidConfirmEmail),
    "输入的确认邮箱与当前账户邮箱不一致"
  )
})

test("requestErrorMessage preserves transport and generic HTTP fallbacks", () => {
  const networkErr = new ApiError({
    kind: "network",
    message: "offline",
    service: "AuthnService",
    method: "GetAuthFlow",
  })
  assert.equal(
    requestErrorMessage(networkErr),
    "无法连接服务，请检查网络后重试"
  )

  const forbiddenErr = makeKratosApiError("UNKNOWN_FORBIDDEN", 403)
  assert.equal(
    requestErrorMessage(forbiddenErr),
    "请求被拒绝，请检查访问地址或权限配置"
  )

  assert.equal(requestErrorMessage(new Error("boom"), "默认提示"), "默认提示")
})

test("parseLoginIdpError maps all documented callback error codes", () => {
  assert.equal(parseLoginIdpError(""), null)
  assert.equal(parseLoginIdpError("?flow=f1"), null)

  assert.deepEqual(parseLoginIdpError("?flow=f1&idp_error=cancelled"), {
    tone: "info",
    message: "已取消第三方登录，可重新选择或使用邮箱登录",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=email_unverified"), {
    tone: "error",
    message: "该第三方账号未提供已验证邮箱，无法用于登录或自动创建账户",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=signup_disabled"), {
    tone: "error",
    message: "该第三方登录方式暂未开放自动注册，请联系管理员或使用已有账户登录",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=user_disabled"), {
    tone: "error",
    message: "对应账户未激活或已被停用",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=account_not_active"), {
    tone: "error",
    message: "对应账户未激活或已被停用",
  })
  assert.deepEqual(
    parseLoginIdpError("?idp_error=link_requires_existing_method"),
    {
      tone: "error",
      message:
        "该邮箱已注册且尚未设置本地密码，请先使用原关联方式登录后前往「安全性与登录」绑定新账号",
    }
  )
  assert.deepEqual(parseLoginIdpError("?idp_error=unavailable"), {
    tone: "error",
    message: "外部身份服务暂时不可用，请稍后重试",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=idp_unavailable"), {
    tone: "error",
    message: "外部身份服务暂时不可用，请稍后重试",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=already_linked"), {
    tone: "error",
    message: "该第三方账号已绑定其他用户，或当前账户已关联其他账号",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=handshake_expired"), {
    tone: "info",
    message: "第三方登录验证已超时，请重新发起登录",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=flow_expired"), {
    tone: "info",
    message: "第三方登录验证已超时，请重新发起登录",
  })
  assert.deepEqual(parseLoginIdpError("?idp_error=unexpected_code"), {
    tone: "error",
    message: "第三方登录未完成，请稍后重试或使用邮箱登录",
  })
})

test("parseSecurityIdpCallback maps link_error and linked query parameters", () => {
  assert.equal(parseSecurityIdpCallback(""), null)

  assert.deepEqual(parseSecurityIdpCallback("?link_error=cancelled"), {
    tone: "info",
    text: "已取消第三方账号关联。",
  })
  assert.deepEqual(parseSecurityIdpCallback("?link_error=already_linked"), {
    tone: "error",
    text: "该第三方账号已绑定其他用户",
  })
  assert.deepEqual(parseSecurityIdpCallback("?link_error=unavailable"), {
    tone: "error",
    text: "外部身份服务暂时不可用，请稍后重试",
  })
  assert.deepEqual(parseSecurityIdpCallback("?link_error=idp_unavailable"), {
    tone: "error",
    text: "外部身份服务暂时不可用，请稍后重试",
  })
  assert.deepEqual(parseSecurityIdpCallback("?link_error=handshake_expired"), {
    tone: "info",
    text: "第三方账号关联验证已超时，请重新点击关联",
  })
  assert.deepEqual(parseSecurityIdpCallback("?linked=github"), {
    tone: "success",
    text: "已成功关联第三方账号（github）。",
    linkedIdpId: "github",
  })
  assert.deepEqual(parseSecurityIdpCallback("?linked=github", "GitHub"), {
    tone: "success",
    text: "已成功关联 GitHub 账号。",
    linkedIdpId: "github",
  })
})
