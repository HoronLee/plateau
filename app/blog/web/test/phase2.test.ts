import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { AttachmentErrorReason } from '@plateau/api/plateau/blog/attachment/v1/attachment.errors'
import { LinkErrorReason } from '@plateau/api/plateau/blog/link/v1/link.errors'
import { PageErrorReason } from '@plateau/api/plateau/blog/page/v1/page.errors'
import { resolveBlogApiError } from '../app/utils/errors.ts'
import { buildSitemapXml } from '../app/utils/feeds.ts'
import { BLOG_ALLOWED_TAGS, BLOG_BLOCKED_TAGS, formatAttachmentSnippet } from '../app/utils/markdown.ts'

function makeApiError(status: number, reason: string, message: string): Error {
  return Object.assign(new Error(message), {
    name: 'ApiError',
    kind: 'http',
    httpStatus: status,
    responseBody: { code: status, reason, message },
    service: 'plateau.blog',
    method: 'TestMethod',
  })
}

describe('Phase 2 error guards, attachment snippets, media tags, and sitemap', () => {
  it('resolves attachment, page, and link error reasons', () => {
    const tooLarge = resolveBlogApiError(
      makeApiError(413, AttachmentErrorReason.ATTACHMENT_ERROR_REASON_FILE_TOO_LARGE, 'too large'),
    )
    assert.match(tooLarge.message, /200MB/)

    const reserved = resolveBlogApiError(
      makeApiError(400, PageErrorReason.PAGE_ERROR_REASON_RESERVED_SLUG, 'reserved'),
    )
    assert.match(reserved.message, /路由冲突/)

    const pageConflict = resolveBlogApiError(
      makeApiError(409, PageErrorReason.PAGE_ERROR_REASON_ETAG_MISMATCH, 'conflict'),
    )
    assert.equal(pageConflict.isEtagMismatch, true)

    const groupNotEmpty = resolveBlogApiError(
      makeApiError(409, LinkErrorReason.LINK_ERROR_REASON_GROUP_NOT_EMPTY, 'not empty'),
    )
    assert.match(groupNotEmpty.message, /分组下仍有友链条目/)
  })

  it('formats MDC snippets by attachment kind and MIME type', () => {
    const imgSnippet = formatAttachmentSnippet({
      filename: 'architecture-diagram.png',
      mimeType: 'image/png',
      kind: 'ATTACHMENT_KIND_IMAGE',
      url: 'https://s3.plateau.localhost:8443/blog/attachments/2026/12/a.png',
    })
    assert.equal(
      imgSnippet.trim(),
      ':pic{src="https://s3.plateau.localhost:8443/blog/attachments/2026/12/a.png" caption="architecture-diagram"}',
    )

    const videoSnippet = formatAttachmentSnippet({
      filename: 'demo.mp4',
      mimeType: 'video/mp4',
      kind: 'ATTACHMENT_KIND_MEDIA',
      url: 'https://s3.plateau.localhost:8443/blog/attachments/2026/12/demo.mp4',
    })
    assert.equal(
      videoSnippet.trim(),
      ':video-embed{type="raw" id="https://s3.plateau.localhost:8443/blog/attachments/2026/12/demo.mp4"}',
    )

    const audioSnippet = formatAttachmentSnippet({
      filename: 'podcast.mp3',
      mimeType: 'audio/mpeg',
      kind: 'ATTACHMENT_KIND_MEDIA',
      url: 'https://s3.plateau.localhost:8443/blog/attachments/2026/12/podcast.mp3',
    })
    assert.equal(
      audioSnippet.trim(),
      '<audio controls src="https://s3.plateau.localhost:8443/blog/attachments/2026/12/podcast.mp3"></audio>',
    )

    const fileSnippet = formatAttachmentSnippet({
      filename: 'whitepaper.pdf',
      mimeType: 'application/pdf',
      kind: 'ATTACHMENT_KIND_FILE',
      sizeBytes: '1048576',
      url: 'https://s3.plateau.localhost:8443/blog/attachments/2026/12/whitepaper.pdf',
    })
    assert.equal(
      fileSnippet.trim(),
      ':link-card{title="whitepaper.pdf" description="1 MB" link="https://s3.plateau.localhost:8443/blog/attachments/2026/12/whitepaper.pdf"}',
    )
  })

  it('allows media and svg tags while keeping script and raw iframe blocked', () => {
    for (const tag of ['video', 'audio', 'svg', 'video-embed']) {
      assert.equal(BLOG_ALLOWED_TAGS.includes(tag), true, `${tag} should be allowed`)
      assert.equal(BLOG_BLOCKED_TAGS.includes(tag), false, `${tag} should not be blocked`)
    }
    assert.equal(BLOG_BLOCKED_TAGS.includes('script'), true)
    assert.equal(BLOG_BLOCKED_TAGS.includes('iframe'), true)
  })

  it('includes /links and standalone pages in sitemap without duplicating slug="links"', () => {
    const xml = buildSitemapXml({
      origin: 'https://blog.plateau.localhost:8443',
      posts: [],
      pages: [
        { slug: 'about', title: '关于' },
        { slug: 'links', title: '申请友链' },
      ],
    })
    assert.match(xml, /<loc>https:\/\/blog\.plateau\.localhost:8443\/links<\/loc>/)
    assert.match(xml, /<loc>https:\/\/blog\.plateau\.localhost:8443\/about<\/loc>/)
    const linksMatches = xml.match(/https:\/\/blog\.plateau\.localhost:8443\/links<\/loc>/g)
    assert.equal(linksMatches?.length, 1)
  })
})
