import type { ExternalIdentity } from "@plateau/api/plateau/iam/account/v1"
import type {
  ExternalIdentityProvider,
  PendingIdpLinkContext,
} from "@plateau/api/plateau/iam/authn/v1"

export type IdpDisplaySource =
  ExternalIdentityProvider | PendingIdpLinkContext | ExternalIdentity

export function resolveIdpDisplayName(
  provider?: IdpDisplaySource | null,
  fallback = "第三方账号"
): string {
  const name = provider?.displayName?.trim()
  if (name) return name
  if (provider?.template === "IDENTITY_PROVIDER_TEMPLATE_GOOGLE") {
    return "Google"
  }
  if (provider?.template === "IDENTITY_PROVIDER_TEMPLATE_GITHUB") {
    return "GitHub"
  }
  const id = provider?.idpId?.trim()
  if (id) return id
  return fallback
}

export function buildIdpLoginStartUrl(idpId: string, flowId: string): string {
  return `/v1/iam/authn/idp/${encodeURIComponent(idpId)}/start?flow=${encodeURIComponent(flowId)}`
}

export function buildIdpLinkStartUrl(idpId: string): string {
  return `/v1/iam/authn/idp/${encodeURIComponent(idpId)}/start?intent=link`
}

export function filterAutoSignupProviders(
  providers?: readonly ExternalIdentityProvider[] | null
): ExternalIdentityProvider[] {
  if (!providers || providers.length === 0) return []
  return providers.filter(
    (item) => Boolean(item.idpId?.trim()) && item.allowAutoSignup === true
  )
}

export function canUnlinkExternalIdentity(
  hasPassword: boolean,
  linkedCount: number
): boolean {
  return hasPassword || linkedCount > 1
}

export function emailsMatchForConfirmation(
  inputEmail: string,
  accountEmail: string
): boolean {
  const left = inputEmail.trim().normalize("NFC").toLowerCase()
  const right = accountEmail.trim().normalize("NFC").toLowerCase()
  return Boolean(left && right && left === right)
}
