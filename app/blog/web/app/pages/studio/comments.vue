<script setup lang="ts">
import type { CommentTargetType, StudioComment } from '@plateau/api/plateau/blog/comment/v1'
import { CommentName } from '@plateau/api/plateau/blog/comment/v1/comment.crud'
import { resolveBlogApiError } from '~/utils/errors'
import { formatDate, formatRelativeTime } from '~/utils/format'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '评论管理 | 创作工作台',
})

const api = useBlogApi()
const { isAuthenticated, canWrite, isAdmin, loginHref } = useBlogSession()

const items = ref<StudioComment[]>([])
const totalCount = ref(0)
const nextPageToken = ref('')
const loading = ref(false)
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)

const targetFilter = ref<'' | CommentTargetType>('')
const keyword = ref('')

async function loadComments(reset = true) {
  if (!canWrite.value) return
  loading.value = true
  try {
    const res = await api.comment.ListStudioComments({
      pageSize: 25,
      pageToken: reset ? '' : nextPageToken.value,
      targetType: targetFilter.value || undefined,
      keyword: keyword.value.trim() || undefined,
    })
    if (reset) {
      items.value = res.comments ?? []
    } else {
      items.value.push(...(res.comments ?? []))
    }
    nextPageToken.value = res.nextPageToken || ''
    totalCount.value = Number(res.totalCount || 0)
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadComments(true)
})

function targetTypeLabel(t?: CommentTargetType): string {
  switch (t) {
    case 'COMMENT_TARGET_TYPE_POST':
      return '文章'
    case 'COMMENT_TARGET_TYPE_PAGE':
      return '独立页'
    case 'COMMENT_TARGET_TYPE_LINKS':
      return '友链页'
    default:
      return '其他'
  }
}

async function togglePin(entry: StudioComment) {
  const cmt = entry.comment
  if (!cmt?.commentId) return
  try {
    await api.comment.SetCommentPinned({
      name: cmt.name || CommentName.format({ comment: cmt.commentId }),
      pinned: !cmt.pinned,
    })
    feedback.value = { type: 'success', text: cmt.pinned ? '已取消置顶。' : '评论已置顶。' }
    await loadComments(true)
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function removeEntry(entry: StudioComment) {
  const cmt = entry.comment
  if (!cmt?.commentId) return
  if (import.meta.client && !window.confirm('确认彻底删除该评论（若为顶层评论将一并清理其子回复）吗？')) return
  try {
    await api.comment.DeleteComment({
      name: cmt.name || CommentName.format({ comment: cmt.commentId }),
    })
    feedback.value = { type: 'success', text: '评论已删除。' }
    await loadComments(true)
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}
</script>

<template>
  <div v-if="!isAuthenticated" class="card" style="max-width: 520px; margin: 3rem auto; padding: 2.5rem; text-align: center;">
    <h1 class="text-creative">请先登录</h1>
    <p class="text-muted" style="margin: 0.5rem 0 1rem;">登录后可管理博客互动评论。</p>
    <a :href="loginHref('/studio/comments')" class="btn btn-primary">OIDC 登录</a>
  </div>

  <div v-else-if="!canWrite" class="card" style="max-width: 520px; margin: 3rem auto; padding: 2.5rem; text-align: center;">
    <h1 class="text-creative">需要创作者或站长权限</h1>
    <p class="text-muted" style="margin-top: 0.5rem;">普通读者可在公开文章下直接管理自己发表的评论。</p>
  </div>

  <div v-else class="studio-comments-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div class="studio-toolbar card">
      <div>
        <h1 class="text-creative" style="font-size: 1.25rem;">
          评论管理
          <span class="pill-badge" style="margin-left: 0.45rem;">{{ totalCount }}</span>
        </h1>
        <p class="field-hint">
          {{ isAdmin ? '查看、置顶或清理全站文章、独立页面与友链页下的登录及匿名评论。' : '查看、置顶或清理您本人文章下的登录及匿名评论。' }}
        </p>
      </div>

      <form class="filter-bar" @submit.prevent="loadComments(true)">
        <select v-model="targetFilter" class="field-select" style="width: 140px;" @change="loadComments(true)">
          <option value="">全部来源</option>
          <option value="COMMENT_TARGET_TYPE_POST">文章评论</option>
          <option v-if="isAdmin" value="COMMENT_TARGET_TYPE_PAGE">独立页评论</option>
          <option v-if="isAdmin" value="COMMENT_TARGET_TYPE_LINKS">友链留言</option>
        </select>

        <input
          v-model="keyword"
          type="search"
          class="field-input"
          style="width: 220px;"
          placeholder="搜索正文 / 昵称 / 匿名邮箱…"
        >
        <button type="submit" class="btn btn-sm" :disabled="loading">筛选</button>
      </form>
    </div>

    <div class="card studio-table-wrap">
      <table class="studio-table">
        <thead>
          <tr>
            <th>发言人</th>
            <th>评论内容</th>
            <th>所属页面</th>
            <th>时间</th>
            <th style="text-align: right;">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="entry in items" :key="entry.comment?.commentId">
            <td style="min-width: 170px;">
              <div class="author-cell">
                <strong>{{ entry.comment?.displayName }}</strong>
                <span v-if="entry.comment?.authorBadge === 'COMMENT_AUTHOR_BADGE_GUEST'" class="pill-badge">访客</span>
                <span v-else-if="entry.comment?.authorBadge === 'COMMENT_AUTHOR_BADGE_ADMIN'" class="pill-badge">站长</span>
                <span v-else-if="entry.comment?.authorBadge === 'COMMENT_AUTHOR_BADGE_AUTHOR'" class="pill-badge">作者</span>
              </div>
              <div v-if="entry.guestEmail" class="meta-sub">{{ entry.guestEmail }}</div>
              <div v-if="entry.clientIp" class="meta-sub">IP: {{ entry.clientIp }}</div>
            </td>

            <td style="max-width: 440px;">
              <div class="content-cell">
                <span v-if="entry.comment?.pinned" class="pill-badge" style="margin-right: 0.35rem;">置顶</span>
                <span v-if="entry.comment?.rootId" class="meta-sub" style="margin-right: 0.35rem;">
                  [回复{{ entry.comment?.replyToName ? ` @${entry.comment.replyToName}` : '' }}]
                </span>
                <span>{{ entry.comment?.contentMarkdown }}</span>
              </div>
            </td>

            <td style="min-width: 160px;">
              <span class="pill-badge" style="margin-right: 0.35rem;">{{ targetTypeLabel(entry.comment?.targetType) }}</span>
              <NuxtLink v-if="entry.targetPath" :to="entry.targetPath" target="_blank" class="target-link">
                {{ entry.targetTitle || entry.targetPath }}
              </NuxtLink>
              <span v-else class="text-muted">{{ entry.targetTitle || '—' }}</span>
            </td>

            <td class="text-muted" style="white-space: nowrap;" :title="formatDate(entry.comment?.createTime, true)">
              {{ formatRelativeTime(entry.comment?.createTime) }}
            </td>

            <td style="text-align: right; white-space: nowrap;">
              <div class="row-actions">
                <button
                  v-if="!entry.comment?.rootId"
                  type="button"
                  class="btn btn-ghost btn-sm"
                  @click="togglePin(entry)"
                >
                  {{ entry.comment?.pinned ? '取消置顶' : '置顶' }}
                </button>
                <button type="button" class="btn btn-danger btn-sm" @click="removeEntry(entry)">
                  删除
                </button>
              </div>
            </td>
          </tr>

          <tr v-if="!items.length && !loading">
            <td colspan="5" class="text-muted" style="text-align: center; padding: 2.25rem;">
              暂无匹配的评论记录
            </td>
          </tr>
        </tbody>
      </table>

      <div v-if="nextPageToken" style="display: flex; justify-content: center; padding: 0.9rem;">
        <button type="button" class="btn btn-sm" :disabled="loading" @click="loadComments(false)">
          {{ loading ? '加载中…' : '加载更多' }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.studio-comments-page {
  display: grid;
  gap: 1rem;
}

.studio-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.85rem;
  padding: 1rem 1.25rem;
}

.filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
}

.author-cell {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.35rem;
}

.meta-sub {
  font-size: 0.75rem;
  color: var(--c-text-3);
}

.content-cell {
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
  line-height: 1.5;
  word-break: break-word;
}

.target-link {
  font-size: 0.85rem;
  color: var(--c-primary);
}

.row-actions {
  display: inline-flex;
  gap: 0.4rem;
}
</style>
