import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { buildAtomXml, buildRssXml, buildSitemapXml, escapeXml } from '../app/utils/feeds.ts'
import { sanitizeHighlightHtml } from '../app/utils/format.ts'

describe('XML feeds and search highlight sanitizer', () => {
  it('escapes XML special characters safely', () => {
    assert.equal(escapeXml('A & B <tag> "quote" \'single\''), 'A &amp; B &lt;tag&gt; &quot;quote&quot; &apos;single&apos;')
  })

  it('builds valid RSS 2.0, Atom 1.0, and Sitemap XML with latest published posts', () => {
    const site = {
      title: 'Plateau & Co',
      subtitle: 'Architecture <Notes>',
      description: 'Core engineering blog',
      updateTime: '2026-11-30T10:00:00Z',
    }
    const posts = [
      {
        slug: 'aip-resource-design',
        title: 'AIP Resource & FieldMask <Design>',
        summary: 'Deep dive into ResourcePlan & ClearHelper',
        publishTime: '2026-11-30T09:00:00Z',
        updateTime: '2026-11-30T10:00:00Z',
        owner: { displayName: 'Alice <Eng>' },
        category: { displayName: 'Backend' },
      },
    ]

    const rss = buildRssXml(site, posts, 'https://blog.plateau.localhost:8443/')
    assert.match(rss, /^<\?xml version="1\.0" encoding="UTF-8"\?>/)
    assert.match(rss, /<title>Plateau &amp; Co<\/title>/)
    assert.match(rss, /https:\/\/blog\.plateau\.localhost:8443\/posts\/aip-resource-design/)
    assert.match(rss, /AIP Resource &amp; FieldMask &lt;Design&gt;/)

    const atom = buildAtomXml(site, posts, 'https://blog.plateau.localhost:8443')
    assert.match(atom, /<feed xmlns="http:\/\/www\.w3\.org\/2005\/Atom">/)
    assert.match(atom, /<name>Alice &lt;Eng&gt;<\/name>/)

    const sitemap = buildSitemapXml({
      origin: 'https://blog.plateau.localhost:8443',
      posts,
      categories: [{ slug: 'backend' }],
      tags: [{ slug: 'golang' }],
      authors: [{ slug: 'alice' }],
    })
    assert.match(sitemap, /<loc>https:\/\/blog\.plateau\.localhost:8443\/posts\/aip-resource-design<\/loc>/)
    assert.match(sitemap, /<loc>https:\/\/blog\.plateau\.localhost:8443\/categories\/backend<\/loc>/)
    assert.match(sitemap, /<loc>https:\/\/blog\.plateau\.localhost:8443\/tags\/golang<\/loc>/)
    assert.match(sitemap, /<loc>https:\/\/blog\.plateau\.localhost:8443\/authors\/alice<\/loc>/)
  })

  it('preserves only <mark> tags while escaping untrusted HTML in search snippets', () => {
    const raw = '<script>alert(1)</script> Hello <mark>Plateau</mark> <img src=x onerror=alert(2)>'
    const safe = sanitizeHighlightHtml(raw)
    assert.equal(
      safe,
      '&lt;script&gt;alert(1)&lt;/script&gt; Hello <mark>Plateau</mark> &lt;img src=x onerror=alert(2)&gt;',
    )
  })
})
