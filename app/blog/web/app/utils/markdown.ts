import type { ParserOptions } from '@comark/vue'
import math from '@comark/vue/plugins/math'
import security from '@comark/vue/plugins/security'
import shiki from '@comark/vue/plugins/shiki'
import toc from '@comark/vue/plugins/toc'

export interface TocItem {
  id: string
  text: string
  depth: number
  children?: TocItem[]
}

export const ALLOWED_HTML_TAGS = [
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
  'p', 'div', 'span', 'a', 'img', 'figure', 'figcaption',
  'ul', 'ol', 'li', 'dl', 'dt', 'dd',
  'blockquote', 'pre', 'code',
  'em', 'strong', 'del', 'ins', 'sub', 'sup', 'mark', 'kbd', 'abbr', 'small', 'cite', 'q', 's', 'u',
  'hr', 'br', 'details', 'summary',
  'table', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td',
  'math',
] as const

export const ALLOWED_MDC_TAGS = [
  'alert',
  'callout',
  'tip',
  'folding',
  'tab',
  'tabs',
  'pic',
  'link-card',
  'link-banner',
  'timeline',
  'quote',
  'badge',
  'key',
  'blur',
  'copy',
  'mermaid',
] as const

export const BLOG_ALLOWED_TAGS: string[] = [
  ...ALLOWED_HTML_TAGS,
  ...ALLOWED_MDC_TAGS,
]

export const BLOG_BLOCKED_TAGS: string[] = [
  'script',
  'iframe',
  'embed',
  'form',
  'base',
  'meta',
  'link',
  'style',
  'object',
  'svg',
  'mathml',
]

/**
 * Converts top-level ```mermaid fenced code blocks into `::mermaid{code="..."}::`
 * so Mermaid diagrams are rendered lazily on the client instead of server-side Shiki.
 */
export function preprocessMermaidFences(markdown?: string): string {
  if (!markdown) return ''
  return markdown.replace(
    /(^|\n)```mermaid[ \t]*\r?\n([\s\S]*?)\r?\n```(?=\r?\n|$)/g,
    (_match, prefix: string, body: string) => {
      const encoded = encodeURIComponent(body.trim())
      return `${prefix}::mermaid{code="${encoded}"}\n::`
    },
  )
}

export function normalizeTocLinks(raw: unknown): TocItem[] {
  if (!Array.isArray(raw)) return []
  const out: TocItem[] = []
  for (const entry of raw) {
    if (!entry || typeof entry !== 'object') continue
    const item = entry as Record<string, unknown>
    const id = typeof item.id === 'string' ? item.id : ''
    const text = typeof item.text === 'string' ? item.text : ''
    const depth = typeof item.depth === 'number' ? item.depth : 2
    if (!id || !text) continue
    const children = normalizeTocLinks(item.children)
    out.push({
      id,
      text,
      depth,
      ...(children.length > 0 ? { children } : {}),
    })
  }
  return out
}

export function createBlogSecurityPlugin() {
  return security({
    allowedTags: BLOG_ALLOWED_TAGS,
    blockedTags: BLOG_BLOCKED_TAGS,
    allowedProtocols: ['http', 'https', 'mailto'],
    allowDataImages: false,
  })
}

export function createBlogMarkdownPlugins(
  onToc?: (links: TocItem[]) => void,
  enableShiki = true,
): NonNullable<ParserOptions['plugins']> {
  type PluginEntry = NonNullable<ParserOptions['plugins']>[number]
  const plugins: PluginEntry[] = []
  if (enableShiki) {
    plugins.push(shiki())
  }
  plugins.push(
    math(),
    toc({ depth: 4 }),
    createBlogSecurityPlugin(),
  )
  if (onToc) {
    plugins.push({
      name: 'blog-toc-sync',
      post(state: { tree?: { meta?: { toc?: { links?: unknown } } } }) {
        onToc(normalizeTocLinks(state.tree?.meta?.toc?.links))
      },
    } as PluginEntry)
  }
  return plugins
}
