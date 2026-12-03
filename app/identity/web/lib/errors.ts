import {
  AccountErrorReason,
  isAccountErrorReason,
} from "@plateau/api/plateau/identity/v1/account_service.errors"
import {
  AuthnErrorReason,
  isAuthnErrorReason,
} from "@plateau/api/plateau/identity/v1/authn_service.errors"
import { ApiError, parseKratosError } from "@servora/proto-utils/errors"

export function authnErrorReason(error: unknown): AuthnErrorReason | null {
  if (!(error instanceof ApiError)) return null
  const reason = parseKratosError(error)?.reason
  return isAuthnErrorReason(reason) ? reason : null
}

export function accountErrorReason(error: unknown): AccountErrorReason | null {
  if (!(error instanceof ApiError)) return null
  const reason = parseKratosError(error)?.reason
  return isAccountErrorReason(reason) ? reason : null
}

const invalidTokenReasons: Record<string, true> = {
  [AccountErrorReason.ACCOUNT_ERROR_REASON_INVALID_TOKEN]: true,
  [AccountErrorReason.ACCOUNT_ERROR_REASON_TOKEN_EXPIRED]: true,
}

export function isUnauthenticated(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  return (
    error.httpStatus === 401 ||
    accountErrorReason(error) ===
      AccountErrorReason.ACCOUNT_ERROR_REASON_UNAUTHENTICATED
  )
}

export function isConflict(error: unknown): boolean {
  return error instanceof ApiError && error.httpStatus === 409
}

export function isInvalidOneTimeToken(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  const reason = parseKratosError(error)?.reason
  return reason !== undefined && invalidTokenReasons[reason] === true
}

export function isInvalidPassword(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  const reason = parseKratosError(error)?.reason
  return (
    reason === AccountErrorReason.ACCOUNT_ERROR_REASON_INVALID_PASSWORD ||
    reason === AuthnErrorReason.AUTHN_ERROR_REASON_INVALID_PASSWORD
  )
}

export function isAccountInvalidState(error: unknown): boolean {
  return (
    accountErrorReason(error) ===
    AccountErrorReason.ACCOUNT_ERROR_REASON_INVALID_STATE
  )
}

export function isAlreadyRegistered(error: unknown): boolean {
  return (
    accountErrorReason(error) ===
    AccountErrorReason.ACCOUNT_ERROR_REASON_EMAIL_ALREADY_REGISTERED
  )
}

export function isIdpUnavailable(error: unknown): boolean {
  return (
    authnErrorReason(error) ===
    AuthnErrorReason.AUTHN_ERROR_REASON_IDP_UNAVAILABLE
  )
}

export function isIdpLinkPasswordRequired(error: unknown): boolean {
  return (
    authnErrorReason(error) ===
    AuthnErrorReason.AUTHN_ERROR_REASON_IDP_LINK_PASSWORD_REQUIRED
  )
}

export function isLastLoginMethod(error: unknown): boolean {
  return (
    accountErrorReason(error) ===
    AccountErrorReason.ACCOUNT_ERROR_REASON_LAST_LOGIN_METHOD
  )
}

export function isIdentityAlreadyLinked(error: unknown): boolean {
  return (
    accountErrorReason(error) ===
    AccountErrorReason.ACCOUNT_ERROR_REASON_IDENTITY_ALREADY_LINKED
  )
}

export function isReauthRequired(error: unknown): boolean {
  return (
    accountErrorReason(error) ===
    AccountErrorReason.ACCOUNT_ERROR_REASON_REAUTH_REQUIRED
  )
}

export function isInvalidConfirmEmail(error: unknown): boolean {
  return (
    accountErrorReason(error) ===
    AccountErrorReason.ACCOUNT_ERROR_REASON_INVALID_CONFIRM_EMAIL
  )
}

export function isConsentRequestInvalid(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false
  if (
    error.httpStatus === 400 ||
    error.httpStatus === 404 ||
    error.httpStatus === 410
  ) {
    return true
  }
  const reason = authnErrorReason(error)
  return (
    reason === AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID ||
    reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED ||
    reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND ||
    reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED
  )
}

const reasonMessages: Partial<Record<string, string>> = {
  [AuthnErrorReason.AUTHN_ERROR_REASON_IDP_UNAVAILABLE]:
    "外部身份服务暂时不可用，请稍后重试",
  [AuthnErrorReason.AUTHN_ERROR_REASON_IDP_LINK_PASSWORD_REQUIRED]:
    "该邮箱已关联已有账户，请输入当前本地密码完成验证与关联",
  [AccountErrorReason.ACCOUNT_ERROR_REASON_LAST_LOGIN_METHOD]:
    "这是您唯一的登录方式，请先设置登录密码或关联其他第三方账号后再解绑",
  [AccountErrorReason.ACCOUNT_ERROR_REASON_IDENTITY_ALREADY_LINKED]:
    "该第三方账号已绑定其他用户",
  [AccountErrorReason.ACCOUNT_ERROR_REASON_REAUTH_REQUIRED]:
    "为保障安全，注销无密码账户需在最近 10 分钟内完成过登录验证",
  [AccountErrorReason.ACCOUNT_ERROR_REASON_INVALID_CONFIRM_EMAIL]:
    "输入的确认邮箱与当前账户邮箱不一致",
}

export function requestErrorMessage(
  error: unknown,
  fallback = "操作未完成，请重试"
): string {
  if (!(error instanceof ApiError)) return fallback
  const reason = parseKratosError(error)?.reason
  if (reason && reasonMessages[reason]) {
    return reasonMessages[reason]
  }
  if (error.kind === "network") return "无法连接服务，请检查网络后重试"
  if (error.kind === "timeout") return "请求超时，请确认网络状态后重试"
  if (error.kind === "cancelled") return "请求已取消"
  if (error.httpStatus === 403) {
    return "请求被拒绝，请检查访问地址或权限配置"
  }
  if (error.httpStatus !== undefined && error.httpStatus >= 500) {
    return "服务暂时不可用，请稍后重试"
  }
  return fallback
}

export interface LoginIdpCallbackNotice {
  tone: "error" | "info"
  message: string
}

function toSearchParams(search: string | URLSearchParams): URLSearchParams {
  if (search instanceof URLSearchParams) return search
  return new URLSearchParams(search.startsWith("?") ? search.slice(1) : search)
}

export function parseLoginIdpError(
  search: string | URLSearchParams
): LoginIdpCallbackNotice | null {
  const raw = toSearchParams(search).get("idp_error")?.trim()
  if (!raw) return null

  switch (raw) {
    case "cancelled":
    case "idp_cancelled":
      return {
        tone: "info",
        message: "已取消第三方登录，可重新选择或使用邮箱登录",
      }
    case "email_unverified":
      return {
        tone: "error",
        message: "该第三方账号未提供已验证邮箱，无法用于登录或自动创建账户",
      }
    case "signup_disabled":
      return {
        tone: "error",
        message:
          "该第三方登录方式暂未开放自动注册，请联系管理员或使用已有账户登录",
      }
    case "user_disabled":
    case "account_not_active":
      return {
        tone: "error",
        message: "对应账户未激活或已被停用",
      }
    case "link_requires_existing_method":
      return {
        tone: "error",
        message:
          "该邮箱已注册且尚未设置本地密码，请先使用原关联方式登录后前往「安全性与登录」绑定新账号",
      }
    case "already_linked":
      return {
        tone: "error",
        message: "该第三方账号已绑定其他用户，或当前账户已关联其他账号",
      }
    case "handshake_expired":
    case "flow_expired":
      return {
        tone: "info",
        message: "第三方登录验证已超时，请重新发起登录",
      }
    case "unavailable":
    case "idp_unavailable":
      return {
        tone: "error",
        message: "外部身份服务暂时不可用，请稍后重试",
      }
    default:
      return {
        tone: "error",
        message: "第三方登录未完成，请稍后重试或使用邮箱登录",
      }
  }
}

export interface SecurityIdpCallbackNotice {
  tone: "error" | "success" | "info"
  text: string
  linkedIdpId?: string
}

export function parseSecurityIdpCallback(
  search: string | URLSearchParams,
  linkedDisplayName?: string | null
): SecurityIdpCallbackNotice | null {
  const params = toSearchParams(search)
  const linkError = params.get("link_error")?.trim()
  if (linkError) {
    switch (linkError) {
      case "cancelled":
      case "link_cancelled":
        return {
          tone: "info",
          text: "已取消第三方账号关联。",
        }
      case "already_linked":
        return {
          tone: "error",
          text: "该第三方账号已绑定其他用户",
        }
      case "unavailable":
      case "idp_unavailable":
        return {
          tone: "error",
          text: "外部身份服务暂时不可用，请稍后重试",
        }
      case "handshake_expired":
        return {
          tone: "info",
          text: "第三方账号关联验证已超时，请重新点击关联",
        }
      case "email_unverified":
        return {
          tone: "error",
          text: "该第三方账号未提供已验证邮箱，无法关联至当前账户",
        }
      default:
        return {
          tone: "error",
          text: "第三方账号关联未完成，请稍后重试",
        }
    }
  }

  const linkedIdpId = params.get("linked")?.trim()
  if (!linkedIdpId) return null

  const label = linkedDisplayName?.trim()
  return {
    tone: "success",
    text: label
      ? `已成功关联 ${label} 账号。`
      : `已成功关联第三方账号（${linkedIdpId}）。`,
    linkedIdpId,
  }
}
