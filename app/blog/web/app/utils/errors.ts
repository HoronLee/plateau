import {
  AttachmentErrorReason,
  isAttachmentErrorReason,
} from '@plateau/api/plateau/blog/attachment/v1/attachment.errors'
import {
  CategoryErrorReason,
  isCategoryErrorReason,
} from '@plateau/api/plateau/blog/category/v1/category.errors'
import {
  CommentErrorReason,
  isCommentErrorReason,
} from '@plateau/api/plateau/blog/comment/v1/comment.errors'
import {
  isLinkErrorReason,
  LinkErrorReason,
} from '@plateau/api/plateau/blog/link/v1/link.errors'
import {
  isPageErrorReason,
  PageErrorReason,
} from '@plateau/api/plateau/blog/page/v1/page.errors'
import {
  isPostErrorReason,
  PostErrorReason,
} from '@plateau/api/plateau/blog/post/v1/post.errors'
import {
  isProfileErrorReason,
  ProfileErrorReason,
} from '@plateau/api/plateau/blog/profile/v1/profile.errors'
import {
  isSiteErrorReason,
  SiteErrorReason,
} from '@plateau/api/plateau/blog/site/v1/site.errors'
import {
  isTagErrorReason,
  TagErrorReason,
} from '@plateau/api/plateau/blog/tag/v1/tag.errors'
import { classifyApiError } from '@servora/plateau-utils/client'
import { CrudErrorReason } from '@servora/plateau-utils/error-reasons/plateau/crud/v1/errors'
import { SecurityErrorReason } from '@servora/plateau-utils/error-reasons/plateau/security/errors/v1/errors'

export interface ResolvedBlogError {
  status?: number
  reason?: string
  message: string
  isEtagMismatch: boolean
  isUnauthenticated: boolean
  silent: boolean
}

function buildResult(
  message: string,
  overrides: Partial<Omit<ResolvedBlogError, 'message'>> = {},
): ResolvedBlogError {
  return {
    message,
    status: overrides.status,
    reason: overrides.reason,
    isEtagMismatch: overrides.isEtagMismatch ?? false,
    isUnauthenticated: overrides.isUnauthenticated ?? false,
    silent: overrides.silent ?? false,
  }
}

function resolveDomainReason(reason: string | undefined, status: number | undefined): ResolvedBlogError | null {
  if (isPostErrorReason(reason)) {
    switch (reason) {
      case PostErrorReason.POST_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('文章已被其他会话更新，当前本地内容已为您保留，请对比或刷新后再提交。', {
          status,
          reason,
          isEtagMismatch: true,
        })
      case PostErrorReason.POST_ERROR_REASON_SLUG_ALREADY_EXISTS:
        return buildResult('该文章短链（slug）已被占用，请更换后再试。', { status, reason })
      case PostErrorReason.POST_ERROR_REASON_CATEGORY_NOT_FOUND:
        return buildResult('所选分类不存在或已被移除。', { status, reason })
      case PostErrorReason.POST_ERROR_REASON_TAG_NOT_FOUND:
        return buildResult('所选标签不存在或已被移除。', { status, reason })
      case PostErrorReason.POST_ERROR_REASON_NOT_FOUND:
        return buildResult('请求的文章不存在或已被删除。', { status, reason })
      case PostErrorReason.POST_ERROR_REASON_INVALID_STATE:
        return buildResult('当前文章状态不支持此操作。', { status, reason })
      case PostErrorReason.POST_ERROR_REASON_DOWNSTREAM_UNAVAILABLE:
        return buildResult('下游检索或权限服务暂时不可用，请稍后重试。', { status, reason })
      default:
        break
    }
  }

  if (isCategoryErrorReason(reason)) {
    switch (reason) {
      case CategoryErrorReason.CATEGORY_ERROR_REASON_CATEGORY_IN_USE:
        return buildResult('该分类下仍有关联文章，请先迁移文章后再删除。', { status, reason })
      case CategoryErrorReason.CATEGORY_ERROR_REASON_SLUG_ALREADY_EXISTS:
        return buildResult('该分类短链已存在。', { status, reason })
      case CategoryErrorReason.CATEGORY_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('分类数据已变更，请刷新后重试。', { status, reason, isEtagMismatch: true })
      case CategoryErrorReason.CATEGORY_ERROR_REASON_NOT_FOUND:
        return buildResult('目标分类不存在或已被删除。', { status, reason })
      default:
        break
    }
  }

  if (isTagErrorReason(reason)) {
    switch (reason) {
      case TagErrorReason.TAG_ERROR_REASON_SLUG_ALREADY_EXISTS:
        return buildResult('该标签短链已存在。', { status, reason })
      case TagErrorReason.TAG_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('标签数据已变更，请刷新后重试。', { status, reason, isEtagMismatch: true })
      case TagErrorReason.TAG_ERROR_REASON_NOT_FOUND:
        return buildResult('目标标签不存在或已被删除。', { status, reason })
      default:
        break
    }
  }

  if (isProfileErrorReason(reason)) {
    switch (reason) {
      case ProfileErrorReason.PROFILE_ERROR_REASON_SLUG_ALREADY_EXISTS:
        return buildResult('该作者主页短链已被其他创作者使用。', { status, reason })
      case ProfileErrorReason.PROFILE_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('个人资料已变更，请刷新后重试。', { status, reason, isEtagMismatch: true })
      case ProfileErrorReason.PROFILE_ERROR_REASON_NOT_FOUND:
        return buildResult('个人资料不存在。', { status, reason })
      default:
        break
    }
  }

  if (isSiteErrorReason(reason)) {
    switch (reason) {
      case SiteErrorReason.SITE_ERROR_REASON_SELF_DEMOTION_FORBIDDEN:
        return buildResult('为防止站点失去管理员，不能降级当前登录账号自身的站长角色。', { status, reason })
      case SiteErrorReason.SITE_ERROR_REASON_USER_PROFILE_NOT_FOUND:
        return buildResult('目标用户尚未登录过博客，暂无法分配站点角色。', { status, reason })
      case SiteErrorReason.SITE_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('站点配置已变更，请刷新后重试。', { status, reason, isEtagMismatch: true })
      case SiteErrorReason.SITE_ERROR_REASON_NOT_FOUND:
        return buildResult('站点配置不存在。', { status, reason })
      case SiteErrorReason.SITE_ERROR_REASON_DOWNSTREAM_UNAVAILABLE:
        return buildResult('下游权限服务暂时不可用，请稍后重试。', { status, reason })
      default:
        break
    }
  }

  if (isAttachmentErrorReason(reason)) {
    switch (reason) {
      case AttachmentErrorReason.ATTACHMENT_ERROR_REASON_FILE_TOO_LARGE:
        return buildResult('上传文件超过大小上限（默认 200MB）。', { status, reason })
      case AttachmentErrorReason.ATTACHMENT_ERROR_REASON_UPLOAD_NOT_COMPLETED:
        return buildResult('对象存储尚未收到完整文件，请重新上传。', { status, reason })
      case AttachmentErrorReason.ATTACHMENT_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('附件状态已变更，请刷新后重试。', { status, reason, isEtagMismatch: true })
      case AttachmentErrorReason.ATTACHMENT_ERROR_REASON_NOT_FOUND:
        return buildResult('目标附件不存在或已被删除。', { status, reason })
      case AttachmentErrorReason.ATTACHMENT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE:
        return buildResult('对象存储服务暂时不可用，请检查 RustFS/S3 服务状态。', { status, reason })
      default:
        break
    }
  }

  if (isPageErrorReason(reason)) {
    switch (reason) {
      case PageErrorReason.PAGE_ERROR_REASON_SLUG_ALREADY_EXISTS:
        return buildResult('该独立页面短链（slug）已存在，请更换后再试。', { status, reason })
      case PageErrorReason.PAGE_ERROR_REASON_RESERVED_SLUG:
        return buildResult('该短链与系统内置路由冲突，请使用其他路径名（如 about、uses、links）。', { status, reason })
      case PageErrorReason.PAGE_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('独立页面已被其他会话更新，本地内容已保留，请刷新或对比后重试。', { status, reason, isEtagMismatch: true })
      case PageErrorReason.PAGE_ERROR_REASON_NOT_FOUND:
        return buildResult('请求的独立页面不存在或已被删除。', { status, reason })
      default:
        break
    }
  }

  if (isLinkErrorReason(reason)) {
    switch (reason) {
      case LinkErrorReason.LINK_ERROR_REASON_GROUP_NOT_EMPTY:
        return buildResult('该友链分组下仍有友链条目，请先移除或迁移条目后再删除分组。', { status, reason })
      case LinkErrorReason.LINK_ERROR_REASON_GROUP_NOT_FOUND:
        return buildResult('目标友链分组不存在或已被删除。', { status, reason })
      case LinkErrorReason.LINK_ERROR_REASON_LINK_NOT_FOUND:
        return buildResult('目标友链条目不存在或已被删除。', { status, reason })
      case LinkErrorReason.LINK_ERROR_REASON_ETAG_MISMATCH:
        return buildResult('友链数据已变更，请刷新后重试。', { status, reason, isEtagMismatch: true })
      default:
        break
    }
  }

  if (isCommentErrorReason(reason)) {
    switch (reason) {
      case CommentErrorReason.COMMENT_ERROR_REASON_RATE_LIMITED:
        return buildResult('发送太频繁，请稍后再试。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_ANONYMOUS_DISABLED:
        return buildResult('当前站点已关闭匿名评论，请先通过 OIDC 登录后再发表评论。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_COMMENTS_DISABLED:
        return buildResult('当前页面已关闭评论功能。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_INVALID_PARENT:
        return buildResult('回复的目标评论不存在或已被删除，请刷新页面后重试。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_SPAM_REJECTED:
        return buildResult('评论提交未通过校验，请重试。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_TARGET_NOT_FOUND:
        return buildResult('评论所属内容不存在或尚未发布。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_NOT_FOUND:
        return buildResult('目标评论不存在或已被删除。', { status, reason })
      case CommentErrorReason.COMMENT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE:
        return buildResult('评论权限或缓存服务暂时不可用，请稍后重试。', { status, reason })
      default:
        break
    }
  }

  return null
}

export function resolveBlogApiError(err: unknown): ResolvedBlogError {
  const info = classifyApiError(err)

  if (info.kind === 'cancelled') {
    return buildResult('', { silent: true })
  }
  if (info.kind === 'network') {
    return buildResult('网络连接异常，无法连接博客服务，请稍后重试。')
  }
  if (info.isTimeout) {
    return buildResult('请求超时，请检查服务响应后重试。', {
      status: info.httpStatus,
      reason: info.reason,
    })
  }
  if (info.kind !== 'http') {
    return buildResult(info.serverMessage || '发生未知错误，请稍后重试。')
  }

  const domainHit = resolveDomainReason(info.reason, info.httpStatus)
  if (domainHit) {
    return domainHit
  }

  if (info.securityReason) {
    switch (info.securityReason) {
      case SecurityErrorReason.SECURITY_ERROR_REASON_UNAUTHENTICATED:
        return buildResult('登录会话已过期，请重新登录。', {
          status: info.httpStatus,
          reason: info.reason,
          isUnauthenticated: true,
        })
      case SecurityErrorReason.SECURITY_ERROR_REASON_PERMISSION_DENIED:
        return buildResult('当前账号缺少执行该操作的权限。', {
          status: info.httpStatus,
          reason: info.reason,
        })
      case SecurityErrorReason.SECURITY_ERROR_REASON_UNAVAILABLE:
        return buildResult('认证或权限服务暂时不可用，请稍后重试。', {
          status: info.httpStatus,
          reason: info.reason,
        })
      case SecurityErrorReason.SECURITY_ERROR_REASON_INVALID_ARGUMENT:
        return buildResult('提交的参数格式不符合要求，请检查输入项。', {
          status: info.httpStatus,
          reason: info.reason,
        })
      default:
        break
    }
  }

  if (info.crudReason) {
    if (info.crudReason === CrudErrorReason.CRUD_ERROR_REASON_INVALID_PAGE_TOKEN) {
      return buildResult('分页游标已失效，请刷新列表后重试。', {
        status: info.httpStatus,
        reason: info.reason,
      })
    }
    return buildResult('提交的参数格式不符合要求，请检查输入项。', {
      status: info.httpStatus,
      reason: info.reason,
    })
  }

  if (info.isUnauthenticated) {
    return buildResult('登录会话已过期，请重新登录。', {
      status: 401,
      reason: info.reason,
      isUnauthenticated: true,
    })
  }
  if (info.isForbidden) {
    return buildResult('当前账号缺少执行该操作的权限。', {
      status: 403,
      reason: info.reason,
    })
  }
  if (info.httpStatus === 404) {
    return buildResult('请求的资源不存在。', { status: 404, reason: info.reason })
  }
  if (info.httpStatus === 409) {
    return buildResult('资源发生并发冲突，请刷新后重试。', {
      status: 409,
      reason: info.reason,
      isEtagMismatch: true,
    })
  }
  if (info.httpStatus === 429) {
    return buildResult('操作过于频繁，请稍后再试。', { status: 429, reason: info.reason })
  }
  if (info.httpStatus === 502 || info.httpStatus === 503) {
    return buildResult('服务暂时不可用，请稍后重试。', {
      status: info.httpStatus,
      reason: info.reason,
    })
  }
  return buildResult(info.serverMessage || '请求处理失败，请稍后重试。', {
    status: info.httpStatus,
    reason: info.reason,
  })
}
