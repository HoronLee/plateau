export type ColorThemePreference = 'system' | 'light' | 'dark'

export function useBlogTheme() {
  const preference = useCookie<ColorThemePreference>('plateau_blog_theme', {
    default: () => 'system',
    sameSite: 'lax',
    maxAge: 60 * 60 * 24 * 365,
  })

  const systemDark = useState<boolean>('blog:system-dark', () => false)

  if (import.meta.client) {
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    systemDark.value = media.matches
  }

  const resolvedTheme = computed<'light' | 'dark'>(() => {
    if (preference.value === 'dark') return 'dark'
    if (preference.value === 'light') return 'light'
    return systemDark.value ? 'dark' : 'light'
  })

  function setPreference(next: ColorThemePreference) {
    preference.value = next
  }

  function cycleTheme() {
    const order: ColorThemePreference[] = ['system', 'light', 'dark']
    const idx = order.indexOf(preference.value)
    preference.value = order[(idx + 1) % order.length]!
  }

  return {
    preference,
    resolvedTheme,
    setPreference,
    cycleTheme,
  }
}
