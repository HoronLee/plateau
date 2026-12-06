const REAUTH_ATTEMPT_KEY = "plateau_console_reauth_ts"
const LOGOUT_RECOVERY_KEY = "plateau_console_logout_ts"
const REAUTH_WINDOW_MS = 15_000
const LOGOUT_WINDOW_MS = 30_000

export type ReauthDecision = "reload" | "logout" | "circuit_open"

export interface ReauthStorageLike {
  getItem(key: string): string | null
  setItem(key: string, value: string): void
  removeItem(key: string): void
}

export function decideReauthAction(
  nowMs: number,
  storage: ReauthStorageLike | null
): ReauthDecision {
  if (!storage) return "reload"
  const lastReauth = Number(storage.getItem(REAUTH_ATTEMPT_KEY) ?? "0")
  const lastLogout = Number(storage.getItem(LOGOUT_RECOVERY_KEY) ?? "0")

  if (!Number.isFinite(lastReauth) || nowMs - lastReauth > REAUTH_WINDOW_MS) {
    storage.setItem(REAUTH_ATTEMPT_KEY, String(nowMs))
    return "reload"
  }
  if (!Number.isFinite(lastLogout) || nowMs - lastLogout > LOGOUT_WINDOW_MS) {
    storage.setItem(LOGOUT_RECOVERY_KEY, String(nowMs))
    return "logout"
  }
  return "circuit_open"
}

export function clearReauthState(
  storage: ReauthStorageLike | null = typeof window !== "undefined"
    ? window.sessionStorage
    : null
): void {
  if (!storage) return
  try {
    storage.removeItem(REAUTH_ATTEMPT_KEY)
    storage.removeItem(LOGOUT_RECOVERY_KEY)
  } catch {
    // Ignore storage access failures.
  }
}

export function isReauthCircuitOpen(
  nowMs = Date.now(),
  storage: ReauthStorageLike | null = typeof window !== "undefined"
    ? window.sessionStorage
    : null
): boolean {
  if (!storage) return false
  try {
    const lastReauth = Number(storage.getItem(REAUTH_ATTEMPT_KEY) ?? "0")
    const lastLogout = Number(storage.getItem(LOGOUT_RECOVERY_KEY) ?? "0")
    return (
      Number.isFinite(lastReauth) &&
      nowMs - lastReauth <= REAUTH_WINDOW_MS &&
      Number.isFinite(lastLogout) &&
      nowMs - lastLogout <= LOGOUT_WINDOW_MS
    )
  } catch {
    return false
  }
}
