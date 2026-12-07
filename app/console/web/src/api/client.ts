import {
  createApiClient,
  type ApiClient,
} from "@plateau/api/plateau/resourcemanager/v1"
import {
  classifyApiError,
  createHttpClient,
  createTransport,
} from "@horonlee/plateau-utils/client"

import {
  clearReauthState,
  decideReauthAction,
  isReauthCircuitOpen,
  type ReauthDecision,
} from "./reauth.ts"

export { clearReauthState, decideReauthAction, isReauthCircuitOpen }

export const GATEWAY_LOGOUT_PATH = "/oauth2/logout"

export interface OidcUserInfo {
  sub: string
  email?: string
  email_verified?: boolean
  name?: string
  given_name?: string
  family_name?: string
  nickname?: string
  preferred_username?: string
  picture?: string
}

export const consoleHttpClient = createHttpClient({
  baseURL: "/",
  credentials: "same-origin",
  retry: 0,
  service: "console",
  timeout: 10_000,
})

export function createResourceManagerApi(signal?: AbortSignal): ApiClient {
  const transport = createTransport(consoleHttpClient, { signal })
  return createApiClient(transport)
}

export async function fetchCurrentUserInfo(
  signal?: AbortSignal
): Promise<OidcUserInfo> {
  return consoleHttpClient.request<OidcUserInfo>("userinfo", {
    method: "GET",
    signal,
    operation: {
      service: "IdentityOIDC",
      method: "UserInfo",
    },
  })
}

export function resolveAccountCenterUrl(): string {
  const configured = import.meta.env.VITE_ACCOUNT_CENTER_URL
  if (typeof configured === "string" && configured.trim().length > 0) {
    return configured.trim()
  }
  if (typeof window === "undefined") {
    return "https://id.plateau.localhost/account"
  }
  const { protocol, hostname } = window.location
  if (hostname.startsWith("console.")) {
    return `${protocol}//id.${hostname.slice("console.".length)}/account`
  }
  return "https://id.plateau.localhost/account"
}

export function resolveTokenEndpointPreview(): string {
  const configured = import.meta.env.VITE_TOKEN_ENDPOINT_URL
  if (typeof configured === "string" && configured.trim().length > 0) {
    return configured.trim()
  }
  if (typeof window !== "undefined") {
    const { protocol, hostname } = window.location
    if (hostname.startsWith("console.")) {
      return `${protocol}//id.${hostname.slice("console.".length)}/oauth/token`
    }
  }
  return "https://id.plateau.localhost/oauth/token"
}

let redirectingToLogin = false

export function redirectToGatewayReauth(): void {
  if (typeof window === "undefined" || redirectingToLogin) return
  let decision: ReauthDecision = "reload"
  try {
    decision = decideReauthAction(Date.now(), window.sessionStorage)
  } catch {
    decision = "reload"
  }
  if (decision === "circuit_open") {
    return
  }
  redirectingToLogin = true
  if (decision === "logout") {
    window.location.assign(GATEWAY_LOGOUT_PATH)
    return
  }
  window.location.assign(window.location.pathname + window.location.search)
}

export function handleIfUnauthenticated(error: unknown): boolean {
  const classified = classifyApiError(error)
  if (classified.isUnauthenticated) {
    redirectToGatewayReauth()
    return true
  }
  return false
}
