import type { GetSessionResponse } from '@plateau/api/plateau/blog/auth/v1'

export function useBlogSession() {
  const api = useBlogApi()
  const session = useState<GetSessionResponse | null>('blog:session', () => null)
  const loaded = useState<boolean>('blog:session-loaded', () => false)

  const isAuthenticated = computed(() => Boolean(session.value?.user?.userId))
  const role = computed(() => session.value?.role ?? 'BLOG_ROLE_UNSPECIFIED')
  const isAdmin = computed(() => role.value === 'BLOG_ROLE_ADMIN')
  const canWrite = computed(() => role.value === 'BLOG_ROLE_ADMIN' || role.value === 'BLOG_ROLE_AUTHOR')

  async function fetchSession(force = false): Promise<GetSessionResponse | null> {
    if (loaded.value && !force) {
      return session.value
    }
    try {
      session.value = await api.auth.GetSession({})
    } catch {
      session.value = null
    } finally {
      loaded.value = true
    }
    return session.value
  }

  async function logout(redirectTo = '/') {
    try {
      await api.auth.Logout({})
    } finally {
      session.value = null
      loaded.value = true
      await navigateTo(redirectTo)
    }
  }

  function loginHref(returnTo = '/studio'): string {
    return `/v1/blog/auth/login?return_to=${encodeURIComponent(returnTo)}`
  }

  return {
    session,
    loaded,
    isAuthenticated,
    role,
    isAdmin,
    canWrite,
    fetchSession,
    logout,
    loginHref,
  }
}
