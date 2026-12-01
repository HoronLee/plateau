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

export function formatMonthDay(iso?: string): string {
  const ymd = formatDate(iso)
  return ymd.length >= 10 ? ymd.slice(5, 10) : ymd
}

export function formatBytes(bytes?: number | string): string {
  const num = typeof bytes === 'string' ? Number(bytes) : (bytes ?? 0)
  if (!Number.isFinite(num) || num <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB']
  let size = num
  let unitIdx = 0
  while (size >= 1024 && unitIdx < units.length - 1) {
    size /= 1024
    unitIdx++
  }
  return `${size.toFixed(unitIdx === 0 ? 0 : 1).replace(/\.0$/, '')} ${units[unitIdx]}`
}

export function formatElapsedDuration(iso?: string): string {
  if (!iso) return '1 天'
  const start = new Date(iso).getTime()
  if (Number.isNaN(start)) return '1 天'
  const days = Math.max(1, Math.floor((Date.now() - start) / 86_400_000))
  if (days < 365) return `${days} 天`
  const years = Math.floor(days / 365)
  const months = Math.floor((days % 365) / 30)
  return months > 0 ? `${years} 年 ${months} 个月` : `${years} 年`
}

export function formatRelativeTime(iso?: string, nowMs = Date.now()): string {
  if (!iso) return '—'
  const ts = new Date(iso).getTime()
  if (Number.isNaN(ts)) return '—'
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000))
  if (diffSec < 60) return '刚刚'
  const mins = Math.floor(diffSec / 60)
  if (mins < 60) return `${mins} 分钟前`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours} 小时前`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days} 天前`
  return formatDate(iso)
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
