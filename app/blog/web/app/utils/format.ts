export function formatDate(iso?: string, includeTime = false): string {
  if (!iso) return ''
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  const ymd = `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
  if (!includeTime) return ymd
  return `${ymd} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function formatNumber(value?: number | string): string {
  const num = typeof value === 'string' ? Number(value) : value
  if (num === undefined || Number.isNaN(num)) return '0'
  if (num >= 10_000) {
    return `${(num / 10_000).toFixed(1).replace(/\.0$/, '')}w`
  }
  return num.toLocaleString('zh-CN')
}

const MARK_OPEN_TOKEN = '\u0000MARK_OPEN\u0000'
const MARK_CLOSE_TOKEN = '\u0000MARK_CLOSE\u0000'

/**
 * Escapes all HTML tags and entities except literal `<mark>` and `</mark>`
 * returned by Meilisearch highlight snippets.
 */
export function sanitizeHighlightHtml(raw?: string): string {
  if (!raw) return ''
  const tokenized = raw
    .replaceAll('<mark>', MARK_OPEN_TOKEN)
    .replaceAll('</mark>', MARK_CLOSE_TOKEN)
  const escaped = tokenized
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;')
  return escaped
    .replaceAll(MARK_OPEN_TOKEN, '<mark>')
    .replaceAll(MARK_CLOSE_TOKEN, '</mark>')
}
