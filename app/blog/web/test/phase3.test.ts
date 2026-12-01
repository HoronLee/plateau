import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { CommentErrorReason } from '@plateau/api/plateau/blog/comment/v1/comment.errors'
import { resolveBlogApiError } from '../app/utils/errors.ts'
import { formatRelativeTime } from '../app/utils/format.ts'

function makeApiError(status: number, reason: string, message: string): Error {
  return Object.assign(new Error(message), {
    name: 'ApiError',
    kind: 'http',
    httpStatus: status,
    responseBody: { code: status, reason, message },
    service: 'plateau.blog',
    method: 'TestCommentMethod',
  })
}

describe('Phase 3 comment error reasons and relative time formatting', () => {
  it('resolves CommentErrorReason rate limit, anonymous disabled, and comments disabled', () => {
    const rateLimited = resolveBlogApiError(
      makeApiError(429, CommentErrorReason.COMMENT_ERROR_REASON_RATE_LIMITED, 'too fast'),
    )
    assert.equal(rateLimited.status, 429)
    assert.match(rateLimited.message, /发送太频繁/)

    const anonDisabled = resolveBlogApiError(
      makeApiError(403, CommentErrorReason.COMMENT_ERROR_REASON_ANONYMOUS_DISABLED, 'anon disabled'),
    )
    assert.match(anonDisabled.message, /关闭匿名评论/)

    const pageCommentsDisabled = resolveBlogApiError(
      makeApiError(403, CommentErrorReason.COMMENT_ERROR_REASON_COMMENTS_DISABLED, 'disabled'),
    )
    assert.match(pageCommentsDisabled.message, /关闭评论/)
  })

  it('formats relative timestamps cleanly across minute, hour, day, and calendar date ranges', () => {
    const baseNow = Date.parse('2026-12-01T12:00:00Z')
    assert.equal(formatRelativeTime('2026-12-01T11:59:30Z', baseNow), '刚刚')
    assert.equal(formatRelativeTime('2026-12-01T11:45:00Z', baseNow), '15 分钟前')
    assert.equal(formatRelativeTime('2026-12-01T09:00:00Z', baseNow), '3 小时前')
    assert.equal(formatRelativeTime('2026-11-28T12:00:00Z', baseNow), '3 天前')
    assert.match(formatRelativeTime('2026-09-01T00:00:00Z', baseNow), /^2026-09-01$/)
  })
})
