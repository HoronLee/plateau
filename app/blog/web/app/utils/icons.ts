const SOCIAL_ICON_MAP: Record<string, string> = {
  github: 'tabler:brand-github',
  x: 'tabler:brand-x',
  twitter: 'tabler:brand-x',
  telegram: 'tabler:brand-telegram',
  bilibili: 'tabler:brand-bilibili',
  youtube: 'tabler:brand-youtube',
  discord: 'tabler:brand-discord',
  bluesky: 'tabler:brand-bluesky',
  mastodon: 'tabler:brand-mastodon',
  email: 'tabler:mail',
  mail: 'tabler:mail',
  rss: 'tabler:rss',
  atom: 'tabler:atom-2',
}

const ARCH_ICON_MAP: Record<string, string> = {
  nuxt: 'simple-icons:nuxtdotjs',
  vue: 'simple-icons:vuedotjs',
  react: 'simple-icons:react',
  next: 'simple-icons:nextdotjs',
  'next.js': 'simple-icons:nextdotjs',
  astro: 'simple-icons:astro',
  hexo: 'simple-icons:hexo',
  hugo: 'simple-icons:hugo',
  halo: 'tabler:sparkles',
  wordpress: 'simple-icons:wordpress',
  typecho: 'tabler:feather',
  go: 'simple-icons:go',
  golang: 'simple-icons:go',
  rust: 'simple-icons:rust',
  vercel: 'simple-icons:vercel',
  cloudflare: 'simple-icons:cloudflare',
  netlify: 'simple-icons:netlify',
  github: 'simple-icons:github',
  docker: 'simple-icons:docker',
  plateau: 'tabler:mountain',
}

export function resolveSocialIcon(platform?: string, uri?: string): string {
  const key = (platform || '').trim().toLowerCase()
  if (key && SOCIAL_ICON_MAP[key]) {
    return SOCIAL_ICON_MAP[key]!
  }
  const lowerUri = (uri || '').toLowerCase()
  if (lowerUri.startsWith('mailto:')) return 'tabler:mail'
  if (lowerUri.includes('github.com')) return 'tabler:brand-github'
  if (lowerUri.includes('x.com') || lowerUri.includes('twitter.com')) return 'tabler:brand-x'
  if (lowerUri.includes('t.me')) return 'tabler:brand-telegram'
  if (lowerUri.includes('bilibili.com')) return 'tabler:brand-bilibili'
  if (lowerUri.includes('youtube.com')) return 'tabler:brand-youtube'
  return 'tabler:link'
}

export function resolveArchIcon(arch?: string): string {
  const key = (arch || '').trim().toLowerCase()
  return ARCH_ICON_MAP[key] || 'tabler:cpu'
}

export function resolveCategoryIcon(nameOrSlug?: string): string {
  const key = (nameOrSlug || '').trim().toLowerCase()
  if (!key) return 'tabler:category'
  if (key.includes('架构') || key.includes('arch')) return 'tabler:sitemap'
  if (key.includes('前端') || key.includes('web') || key.includes('front')) return 'tabler:layout'
  if (key.includes('后端') || key.includes('go') || key.includes('server')) return 'tabler:server-2'
  if (key.includes('安全') || key.includes('sec') || key.includes('auth')) return 'tabler:shield-lock'
  if (key.includes('随笔') || key.includes('生活') || key.includes('life')) return 'tabler:feather'
  if (key.includes('经验') || key.includes('guide') || key.includes('note')) return 'tabler:bulb'
  return 'tabler:folder'
}

export function extractDomain(rawUrl?: string): string {
  if (!rawUrl) return ''
  try {
    return new URL(rawUrl).host
  } catch {
    return rawUrl.replace(/^https?:\/\//i, '').replace(/\/.*$/, '')
  }
}

export function getPaginationIndicator(current: number, total: number, expand = 2): number[] {
  if (total <= 1) return [1]
  const out: number[] = []
  const start = Math.max(2, current - expand)
  const end = Math.min(total - 1, current + expand)
  out.push(1)
  if (start > 2) out.push(Number.NaN)
  for (let i = start; i <= end; i++) {
    out.push(i)
  }
  if (end < total - 1) out.push(Number.NaN)
  out.push(total)
  return out
}
