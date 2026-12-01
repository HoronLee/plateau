import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { CategoryErrorReason } from '@plateau/api/plateau/blog/category/v1/category.errors'
import { PostErrorReason } from '@plateau/api/plateau/blog/post/v1/post.errors'
import { ProfileErrorReason } from '@plateau/api/plateau/blog/profile/v1/profile.errors'
import { SiteErrorReason } from '@plateau/api/plateau/blog/site/v1/site.errors'
import { TagErrorReason } from '@plateau/api/plateau/blog/tag/v1/tag.errors'
import { CrudErrorReason } from '@servora/plateau-utils/error-reasons/plateau/crud/v1/errors'
import { SecurityErrorReason } from '@servora/plateau-utils/error-reasons/plateau/security/errors/v1/errors'
import { ApiError } from '@servora/proto-utils/errors'
import { resolveBlogApiError } from '../app/utils/errors.ts'

function httpError(httpStatus: number, reason: string, message = 'server error'): ApiError {
  return new ApiError({
    kind: 'http',
    httpStatus,
    message: 'HTTP request failed',
    service: 'blog',
    method: 'TestRPC',
    responseBody: { code: httpStatus, reason, message },
  })
}

describe('resolveBlogApiError', () => {
  it('maps all five generated blog domain error reasons and flags ETag mismatch', () => {
    const postConflict = resolveBlogApiError(httpError(409, PostErrorReason.POST_ERROR_REASON_ETAG_MISMATCH))
    assert.equal(postConflict.isEtagMismatch, true)
    assert.equal(postConflict.reason, PostErrorReason.POST_ERROR_REASON_ETAG_MISMATCH)
    assert.match(postConflict.message, /本地内容/)

    const catInUse = resolveBlogApiError(httpError(409, CategoryErrorReason.CATEGORY_ERROR_REASON_CATEGORY_IN_USE))
    assert.equal(catInUse.isEtagMismatch, false)
    assert.match(catInUse.message, /关联文章/)

    const tagDup = resolveBlogApiError(httpError(409, TagErrorReason.TAG_ERROR_REASON_SLUG_ALREADY_EXISTS))
    assert.match(tagDup.message, /标签短链/)

    const profileDup = resolveBlogApiError(httpError(409, ProfileErrorReason.PROFILE_ERROR_REASON_SLUG_ALREADY_EXISTS))
    assert.match(profileDup.message, /作者主页短链/)

    const siteSelfDemote = resolveBlogApiError(httpError(409, SiteErrorReason.SITE_ERROR_REASON_SELF_DEMOTION_FORBIDDEN))
    assert.match(siteSelfDemote.message, /站长角色/)
  })

  it('handles platform security, CRUD, timeout, and cancelled errors', () => {
    const unauth = resolveBlogApiError(httpError(401, SecurityErrorReason.SECURITY_ERROR_REASON_UNAUTHENTICATED))
    assert.equal(unauth.isUnauthenticated, true)
    assert.equal(unauth.status, 401)

    const badToken = resolveBlogApiError(httpError(400, CrudErrorReason.CRUD_ERROR_REASON_INVALID_PAGE_TOKEN))
    assert.match(badToken.message, /分页游标/)

    const cancelled = resolveBlogApiError(new ApiError({
      kind: 'cancelled',
      message: 'aborted',
      service: 'blog',
      method: 'ListPosts',
    }))
    assert.equal(cancelled.silent, true)
    assert.equal(cancelled.message, '')

    const gatewayTimeout = resolveBlogApiError(httpError(504, 'GATEWAY_TIMEOUT'))
    assert.match(gatewayTimeout.message, /超时/)
  })
})
