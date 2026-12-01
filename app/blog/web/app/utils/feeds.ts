import type { Category } from '@plateau/api/plateau/blog/category/v1'
import type { NavPageItem } from '@plateau/api/plateau/blog/page/v1'
import type { PostSummary } from '@plateau/api/plateau/blog/post/v1'
import type { Author } from '@plateau/api/plateau/blog/profile/v1'
import type { Site } from '@plateau/api/plateau/blog/site/v1'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'

export function escapeXml(value?: string): string {
  if (!value) return ''
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&apos;')
}

function normalizeOrigin(origin: string): string {
  return origin.replace(/\/+$/, '')
}

function toRfc822Date(iso?: string): string {
  const date = iso ? new Date(iso) : new Date()
  return Number.isNaN(date.getTime()) ? new Date().toUTCString() : date.toUTCString()
}

function toIsoDate(iso?: string): string {
  const date = iso ? new Date(iso) : new Date()
  return Number.isNaN(date.getTime()) ? new Date().toISOString() : date.toISOString()
}

export function buildRssXml(site: Site | undefined, posts: PostSummary[], origin: string): string {
  const base = normalizeOrigin(origin)
  const title = escapeXml(site?.title || 'Plateau Blog')
  const description = escapeXml(site?.description || site?.subtitle || 'Plateau Technical Publication')
  const items = posts
    .filter(post => Boolean(post.slug))
    .map((post) => {
      const link = `${base}/posts/${encodeURIComponent(post.slug!)}`
      const author = post.owner?.displayName ? `<dc:creator>${escapeXml(post.owner.displayName)}</dc:creator>` : ''
      const category = post.category?.displayName
        ? `<category>${escapeXml(post.category.displayName)}</category>`
        : ''
      return [
        '    <item>',
        `      <title>${escapeXml(post.title || post.slug)}</title>`,
        `      <link>${escapeXml(link)}</link>`,
        `      <guid isPermaLink="true">${escapeXml(link)}</guid>`,
        `      <pubDate>${escapeXml(toRfc822Date(post.publishTime || post.updateTime))}</pubDate>`,
        `      <description>${escapeXml(post.summary || '')}</description>`,
        author ? `      ${author}` : '',
        category ? `      ${category}` : '',
        '    </item>',
      ].filter(Boolean).join('\n')
    })
    .join('\n')

  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:dc="http://purl.org/dc/elements/1.1/">',
    '  <channel>',
    `    <title>${title}</title>`,
    `    <link>${escapeXml(base)}</link>`,
    `    <description>${description}</description>`,
    `    <atom:link href="${escapeXml(`${base}/rss.xml`)}" rel="self" type="application/rss+xml" />`,
    `    <lastBuildDate>${escapeXml(toRfc822Date(posts[0]?.updateTime || site?.updateTime))}</lastBuildDate>`,
    items,
    '  </channel>',
    '</rss>',
  ].filter(Boolean).join('\n')
}

export function buildAtomXml(site: Site | undefined, posts: PostSummary[], origin: string): string {
  const base = normalizeOrigin(origin)
  const title = escapeXml(site?.title || 'Plateau Blog')
  const subtitle = escapeXml(site?.subtitle || site?.description || '')
  const updated = toIsoDate(posts[0]?.updateTime || posts[0]?.publishTime || site?.updateTime)

  const entries = posts
    .filter(post => Boolean(post.slug))
    .map((post) => {
      const link = `${base}/posts/${encodeURIComponent(post.slug!)}`
      const authorName = escapeXml(post.owner?.displayName || 'Plateau Author')
      return [
        '  <entry>',
        `    <title>${escapeXml(post.title || post.slug)}</title>`,
        `    <link href="${escapeXml(link)}" />`,
        `    <id>${escapeXml(link)}</id>`,
        `    <published>${escapeXml(toIsoDate(post.publishTime || post.updateTime))}</published>`,
        `    <updated>${escapeXml(toIsoDate(post.updateTime || post.publishTime))}</updated>`,
        `    <summary>${escapeXml(post.summary || '')}</summary>`,
        '    <author>',
        `      <name>${authorName}</name>`,
        '    </author>',
        '  </entry>',
      ].join('\n')
    })
    .join('\n')

  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<feed xmlns="http://www.w3.org/2005/Atom">',
    `  <title>${title}</title>`,
    subtitle ? `  <subtitle>${subtitle}</subtitle>` : '',
    `  <id>${escapeXml(`${base}/`)}</id>`,
    `  <link href="${escapeXml(`${base}/`)}" />`,
    `  <link href="${escapeXml(`${base}/atom.xml`)}" rel="self" type="application/atom+xml" />`,
    `  <updated>${escapeXml(updated)}</updated>`,
    entries,
    '</feed>',
  ].filter(Boolean).join('\n')
}

export interface SitemapInput {
  origin: string
  posts: PostSummary[]
  categories?: Category[]
  tags?: Tag[]
  authors?: Author[]
  pages?: NavPageItem[]
}

export function buildSitemapXml(input: SitemapInput): string {
  const base = normalizeOrigin(input.origin)
  const urls: Array<{ loc: string; lastmod?: string }> = [
    { loc: `${base}/` },
    { loc: `${base}/archives` },
    { loc: `${base}/links` },
    { loc: `${base}/categories` },
    { loc: `${base}/tags` },
    { loc: `${base}/authors` },
  ]

  for (const page of input.pages || []) {
    if (page.slug && page.slug !== 'links') {
      urls.push({ loc: `${base}/${encodeURIComponent(page.slug)}` })
    }
  }

  for (const post of input.posts) {
    if (post.slug) {
      urls.push({
        loc: `${base}/posts/${encodeURIComponent(post.slug)}`,
        lastmod: post.updateTime || post.publishTime,
      })
    }
  }
  for (const cat of input.categories || []) {
    if (cat.slug) {
      urls.push({ loc: `${base}/categories/${encodeURIComponent(cat.slug)}`, lastmod: cat.updateTime })
    }
  }
  for (const tag of input.tags || []) {
    if (tag.slug) {
      urls.push({ loc: `${base}/tags/${encodeURIComponent(tag.slug)}`, lastmod: tag.updateTime })
    }
  }
  for (const author of input.authors || []) {
    if (author.slug) {
      urls.push({ loc: `${base}/authors/${encodeURIComponent(author.slug)}` })
    }
  }

  const body = urls
    .map((entry) => {
      const lastmod = entry.lastmod ? `\n    <lastmod>${escapeXml(toIsoDate(entry.lastmod))}</lastmod>` : ''
      return `  <url>\n    <loc>${escapeXml(entry.loc)}</loc>${lastmod}\n  </url>`
    })
    .join('\n')

  return [
    '<?xml version="1.0" encoding="UTF-8"?>',
    '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">',
    body,
    '</urlset>',
  ].join('\n')
}
