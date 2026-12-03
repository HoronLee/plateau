<script setup lang="ts">
import type { Post, PostStatus } from '@plateau/api/plateau/blog/post/v1'
import { PostFields } from '@plateau/api/plateau/blog/post/v1/post.crud'
import {
  applyCursorPage,
  buildFilter,
  buildOrderBy,
  createCursorPagination,
  currentCursorToken,
  enumFilterValue,
  hasNextCursorPage,
  hasPrevCursorPage,
  nextCursorPage,
  prevCursorPage,
  resetCursorPagination,
} from '@servora/plateau-utils/crud'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { resolveBlogApiError } from '~/utils/errors'
import { formatDate } from '~/utils/format'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '文章管理 | 创作工作台',
})

const api = useBlogApi()
const { isAuthenticated, isAdmin, canWrite, loginHref } = useBlogSession()

const statusFilter = ref<'ALL' | PostStatus>('ALL')
const allAuthors = ref(false)
const posts = ref<Post[]>([])
const pagination = ref(createCursorPagination(20))
const loading = ref(false)
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)
const pendingDelete = ref<Post | null>(null)

const canGoPrev = computed(() => hasPrevCursorPage(pagination.value))
const canGoNext = computed(() => hasNextCursorPage(pagination.value))

async function fetchPosts() {
  if (!canWrite.value) return
  loading.value = true
  try {
    const filter = statusFilter.value === 'ALL'
      ? undefined
      : buildFilter(PostFields, {
          field: PostFields.status,
          operator: '=',
          value: enumFilterValue<PostStatus>(statusFilter.value),
        })
    const orderBy = buildOrderBy(PostFields, [
      { field: PostFields.updateTime, direction: 'desc' },
    ])
    const res = await api.post.ListPosts({
      pageSize: pagination.value.pageSize,
      pageToken: currentCursorToken(pagination.value),
      filter,
      orderBy,
      allAuthors: isAdmin.value ? allAuthors.value : false,
      includeTotal: true,
    })
    const items = res.posts ?? []
    const applied = applyCursorPage(pagination.value, {
      itemCount: items.length,
      nextPageToken: res.nextPageToken,
      totalSize: res.totalSize,
    })
    pagination.value = applied.state
    if (applied.fallbackToPreviousPage) {
      await fetchPosts()
      return
    }
    posts.value = items
  } catch (err) {
    const parsed = resolveBlogApiError(err)
    if (!parsed.silent) {
      feedback.value = { type: 'error', text: parsed.message }
    }
  } finally {
    loading.value = false
  }
}

watch([canWrite, statusFilter, allAuthors], () => {
  pagination.value = resetCursorPagination(pagination.value)
  fetchPosts()
}, { immediate: true })

function goPrevPage() {
  const prev = prevCursorPage(pagination.value)
  if (!prev) return
  pagination.value = prev
  fetchPosts()
}

function goNextPage() {
  const next = nextCursorPage(pagination.value)
  if (!next) return
  pagination.value = next
  fetchPosts()
}

async function quickPublish(post: Post) {
  if (!post.name) return
  try {
    await api.post.PublishPost({ name: post.name, etag: post.etag })
    feedback.value = { type: 'success', text: `《${post.title}》已发布。` }
    await fetchPosts()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function quickArchive(post: Post) {
  if (!post.name) return
  try {
    await api.post.ArchivePost({ name: post.name, etag: post.etag })
    feedback.value = { type: 'success', text: `《${post.title}》已下线归档。` }
    await fetchPosts()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target?.name) return
  try {
    await api.post.DeletePost({ name: target.name, etag: target.etag })
    pendingDelete.value = null
    feedback.value = { type: 'success', text: `《${target.title}》已移入回收删除状态。` }
    await fetchPosts()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}
</script>

<template>
  <div v-if="!isAuthenticated" class="gate-card card">
    <BlogIcon name="tabler:lock-open" class="gate-icon" />
    <h1 class="text-creative">登录博客创作工作台</h1>
    <p class="text-muted">使用 Plateau Account Center 统一身份认证登录，管理个人专栏文章与作者画像。</p>
    <a :href="loginHref('/studio')" class="btn btn-primary" style="margin-top: 0.75rem;">
      <BlogIcon name="tabler:login" />
      <span>通过 Plateau Account Center 登录</span>
    </a>
  </div>

  <div v-else-if="!canWrite" class="gate-card card">
    <BlogIcon name="tabler:user-check" class="gate-icon" />
    <h1 class="text-creative">已登录读者账号</h1>
    <p class="text-muted">
      您已成功登录，当前账号尚未开通博客创作者权限。您可以先完善个人博客画像，并联系站点管理员在「成员角色」中将您的账号设为创作者（Author）。
    </p>
    <div style="display: flex; gap: 0.65rem; margin-top: 0.75rem;">
      <NuxtLink to="/studio/profile" class="btn btn-primary">编辑个人画像</NuxtLink>
      <NuxtLink to="/" class="btn">返回阅读首页</NuxtLink>
    </div>
  </div>

  <div v-else class="studio-list-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div class="studio-toolbar">
      <div class="filter-tabs">
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'ALL' }" @click="statusFilter = 'ALL'">全部</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'POST_STATUS_DRAFT' }" @click="statusFilter = 'POST_STATUS_DRAFT'">草稿</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'POST_STATUS_PUBLISHED' }" @click="statusFilter = 'POST_STATUS_PUBLISHED'">已发布</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'POST_STATUS_ARCHIVED' }" @click="statusFilter = 'POST_STATUS_ARCHIVED'">已归档</button>
      </div>

      <div class="toolbar-right">
        <label v-if="isAdmin" class="all-authors-toggle">
          <input v-model="allAuthors" type="checkbox">
          <span>查看全站所有作者文章</span>
        </label>

        <NuxtLink to="/studio/posts/new" class="btn btn-primary">
          <BlogIcon name="tabler:plus" />
          <span>新建文章</span>
        </NuxtLink>
      </div>
    </div>

    <div class="studio-table-wrap">
      <table class="studio-table">
        <thead>
          <tr>
            <th>标题与短链</th>
            <th>状态</th>
            <th>分类</th>
            <th v-if="isAdmin && allAuthors">作者</th>
            <th>更新时间</th>
            <th style="text-align: right;">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loading">
            <td :colspan="isAdmin && allAuthors ? 6 : 5" style="text-align: center; padding: 2rem;" class="text-muted">
              正在加载文章…
            </td>
          </tr>
          <tr v-else-if="!posts.length">
            <td :colspan="isAdmin && allAuthors ? 6 : 5" style="text-align: center; padding: 2.5rem;" class="text-muted">
              当前筛选条件下暂无文章，点击右上角「新建文章」开始创作。
            </td>
          </tr>
          <tr v-for="post in posts" :key="post.postId">
            <td>
              <div class="row-title">
                <span v-if="post.pinned" class="pill-badge" style="margin-right: 0.4rem;">置顶</span>
                <NuxtLink :to="`/studio/posts/${post.postId}`" class="row-title-link">{{ post.title }}</NuxtLink>
              </div>
              <div class="row-sub">/posts/{{ post.slug }}</div>
            </td>
            <td>
              <span
                class="status-badge"
                :class="{
                  'status-published': post.status === 'POST_STATUS_PUBLISHED',
                  'status-archived': post.status === 'POST_STATUS_ARCHIVED',
                  'status-draft': post.status === 'POST_STATUS_DRAFT',
                }"
              >
                {{ post.status === 'POST_STATUS_PUBLISHED' ? '已发布' : post.status === 'POST_STATUS_ARCHIVED' ? '已归档' : '草稿' }}
              </span>
            </td>
            <td>{{ post.categoryDetail?.displayName || '—' }}</td>
            <td v-if="isAdmin && allAuthors">{{ post.owner?.displayName || '—' }}</td>
            <td class="text-muted">{{ formatDate(post.updateTime, true) }}</td>
            <td>
              <div class="row-actions">
                <NuxtLink :to="`/studio/posts/${post.postId}`" class="btn btn-sm">编辑</NuxtLink>
                <NuxtLink
                  v-if="post.status === 'POST_STATUS_PUBLISHED' && post.slug"
                  :to="`/posts/${post.slug}`"
                  target="_blank"
                  class="btn btn-ghost btn-sm"
                >
                  查看
                </NuxtLink>
                <button
                  v-if="post.status !== 'POST_STATUS_PUBLISHED'"
                  type="button"
                  class="btn btn-sm"
                  @click="quickPublish(post)"
                >
                  发布
                </button>
                <button
                  v-else
                  type="button"
                  class="btn btn-sm"
                  @click="quickArchive(post)"
                >
                  下线
                </button>
                <button type="button" class="btn btn-danger btn-sm" @click="pendingDelete = post">
                  删除
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="pagination.totalSize > 0 || canGoPrev || canGoNext" class="studio-pagination">
      <span class="text-muted">共 {{ pagination.totalSize }} 篇文章 · 第 {{ pagination.currentPageIndex + 1 }} 页</span>
      <div class="pagination-actions">
        <button type="button" class="btn btn-sm" :disabled="loading || !canGoPrev" @click="goPrevPage">上一页</button>
        <button type="button" class="btn btn-sm" :disabled="loading || !canGoNext" @click="goNextPage">下一页</button>
      </div>
    </div>

    <DialogRoot :open="Boolean(pendingDelete)" @update:open="(v) => { if (!v) pendingDelete = null }">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-dialog">
          <DialogTitle class="text-creative" style="font-size: 1.15rem;">确认删除文章</DialogTitle>
          <DialogDescription class="text-muted" style="margin: 0.65rem 0 1.25rem; font-size: 0.9rem;">
            确定要删除《{{ pendingDelete?.title }}》吗？删除后将立即从公开列表与搜索索引中移除。
          </DialogDescription>
          <div style="display: flex; justify-content: flex-end; gap: 0.5rem;">
            <button type="button" class="btn" @click="pendingDelete = null">取消</button>
            <button type="button" class="btn btn-danger" @click="confirmDelete">确认删除</button>
          </div>
        </DialogContent>
      </DialogPortal>
    </DialogRoot>
  </div>
</template>

<style scoped>
.gate-card {
  display: grid;
  justify-items: center;
  gap: 0.5rem;
  max-width: 540px;
  margin: 4rem auto;
  padding: 2.75rem 2rem;
  text-align: center;
}

.gate-icon {
  font-size: 2.6rem;
  color: var(--c-primary);
}

.studio-list-page {
  display: grid;
  gap: 1rem;
}

.studio-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.filter-tabs,
.toolbar-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
}

.all-authors-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  margin-inline-end: 0.5rem;
  font-size: 0.84rem;
  color: var(--c-text-2);
  cursor: pointer;
}

.row-title {
  font-weight: 600;
  color: var(--c-text);
}

.row-title-link:hover {
  color: var(--c-primary);
}

.row-sub {
  margin-top: 0.15rem;
  font-family: var(--font-monospace);
  font-size: 0.75rem;
  color: var(--c-text-3);
}

.row-actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.35rem;
}

.studio-pagination {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  font-size: 0.85rem;
}

.pagination-actions {
  display: flex;
  gap: 0.45rem;
}
</style>
