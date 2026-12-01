import type { Attachment } from '@plateau/api/plateau/blog/attachment/v1'
import type { ParserOptions } from '@comark/vue'
import math from '@comark/vue/plugins/math'
import security from '@comark/vue/plugins/security'
import shiki from '@comark/vue/plugins/shiki'
import toc from '@comark/vue/plugins/toc'
import { formatBytes } from './format.ts'

export interface TocItem {
  id: string
  text: string
  depth: number
  children?: TocItem[]
}

export const ALLOWED_HTML_TAGS = [
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
  'p', 'div', 'span', 'a', 'img', 'figure', 'figcaption',
  'video', 'audio', 'source',
  'svg', 'path', 'circle', 'rect', 'line', 'polyline', 'polygon', 'g',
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
  'video-embed',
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

export const EDITOR_MDC_SNIPPETS = [
  {
    label: '提示框',
    icon: 'tabler:bulb',
    code: '\n::alert{type="info" title="架构提示"}\n在这里补充关键说明内容。\n::\n',
  },
  {
    label: '折叠块',
    icon: 'tabler:chevrons-down',
    code: '\n::folding{title="点击展开推导细节"}\n折叠区域内的补充内容。\n::\n',
  },
  {
    label: '链接卡片',
    icon: 'tabler:link',
    code: '\n::link-card{title="Plateau 架构文档" link="https://blog.plateau.localhost:8443" description="平台技术专栏"}\n::\n',
  },
  {
    label: '嵌入视频',
    icon: 'tabler:movie',
    code: '\n:video-embed{type="bilibili" id="BV1xx411c7mD"}\n',
  },
  {
    label: '时间线',
    icon: 'tabler:timeline-event',
    code: '\n::timeline\n{阶段一}\n完成领域建模与接口设计。\n{阶段二}\n通过集成验证并发布上线。\n::\n',
  },
  {
    label: '数学公式',
    icon: 'tabler:math-function',
    code: '\n$$\n\\mathcal{L}(\\theta) = \\sum_{i=1}^{N} \\log p(y_i \\mid x_i; \\theta)\n$$\n',
  },
  {
    label: 'Mermaid 图表',
    icon: 'tabler:hierarchy-2',
    code: '\n```mermaid\nflowchart LR\n  A["浏览器 / SSR"] --> B["Go Blog Service"]\n  B --> C["PostgreSQL + Meilisearch"]\n```\n',
  },
] as const

function escapeMdcAttr(value?: string): string {
  return (value || '').replaceAll('"', '\'').replaceAll('\n', ' ').trim()
}

export function formatAttachmentSnippet(att: Attachment): string {
  const url = (att.url || '').trim()
  const filename = escapeMdcAttr(att.filename || '附件')
  if (!url) return ''

  switch (att.kind) {
    case 'ATTACHMENT_KIND_IMAGE': {
      const caption = filename.replace(/\.[^.]+$/, '')
      return `\n:pic{src="${url}" caption="${caption}"}\n`
    }
    case 'ATTACHMENT_KIND_MEDIA': {
      if ((att.mimeType || '').toLowerCase().startsWith('audio/')) {
        return `\n<audio controls src="${url}"></audio>\n`
      }
      return `\n:video-embed{type="raw" id="${url}"}\n`
    }
    default: {
      const sizeText = formatBytes(att.sizeBytes)
      return `\n:link-card{title="${filename}" description="${sizeText}" link="${url}"}\n`
    }
  }
}
