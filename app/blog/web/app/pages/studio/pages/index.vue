<script setup lang="ts">
import type { Page, PageStatus } from '@plateau/api/plateau/blog/page/v1'
import { PageFields } from '@plateau/api/plateau/blog/page/v1/page.crud'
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
  title: '独立页面 | 创作工作台',
})

const api = useBlogApi()
const { isAdmin } = useBlogSession()

const statusFilter = ref<'ALL' | PageStatus>('ALL')
const pages = ref<Page[]>([])
const pagination = ref(createCursorPagination(20))
const loading = ref(false)
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)
const pendingDelete = ref<Page | null>(null)

const canGoPrev = computed(() => hasPrevCursorPage(pagination.value))
const canGoNext = computed(() => hasNextCursorPage(pagination.value))

async function fetchPages() {
  if (!isAdmin.value) return
  loading.value = true
  try {
    const filter = statusFilter.value === 'ALL'
      ? undefined
      : buildFilter(PageFields, {
          field: PageFields.status,
          operator: '=',
          value: enumFilterValue<PageStatus>(statusFilter.value),
        })
    const orderBy = buildOrderBy(PageFields, [
      { field: PageFields.sortOrder, direction: 'asc' },
    ])
    const res = await api.page.ListPages({
      pageSize: pagination.value.pageSize,
      pageToken: currentCursorToken(pagination.value),
      filter,
      orderBy,
      includeTotal: true,
    })
    const items = res.pages ?? []
    const applied = applyCursorPage(pagination.value, {
      itemCount: items.length,
      nextPageToken: res.nextPageToken,
      totalSize: res.totalSize,
    })
    pagination.value = applied.state
    if (applied.fallbackToPreviousPage) {
      await fetchPages()
      return
    }
    pages.value = items
  } catch (err) {
    const parsed = resolveBlogApiError(err)
    if (!parsed.silent) {
      feedback.value = { type: 'error', text: parsed.message }
    }
  } finally {
    loading.value = false
  }
}

watch([isAdmin, statusFilter], () => {
  pagination.value = resetCursorPagination(pagination.value)
  fetchPages()
}, { immediate: true })

function goPrevPage() {
  const prev = prevCursorPage(pagination.value)
  if (!prev) return
  pagination.value = prev
  fetchPages()
}

function goNextPage() {
  const next = nextCursorPage(pagination.value)
  if (!next) return
  pagination.value = next
  fetchPages()
}

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target?.name) return
  try {
    await api.page.DeletePage({ name: target.name, etag: target.etag })
    pendingDelete.value = null
    feedback.value = { type: 'success', text: `独立页面《${target.title}》已删除。` }
    await fetchPages()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}
</script>

<template>
  <div v-if="!isAdmin" class="card" style="padding: 2.5rem; text-align: center;">
    <p class="text-muted">独立页面属于全站公共导航资源，仅站点管理员可管理。</p>
    <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">返回创作台</NuxtLink>
  </div>

  <div v-else class="studio-list-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div class="studio-toolbar">
      <div class="filter-tabs">
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'ALL' }" @click="statusFilter = 'ALL'">全部</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'PAGE_STATUS_DRAFT' }" @click="statusFilter = 'PAGE_STATUS_DRAFT'">草稿</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': statusFilter === 'PAGE_STATUS_PUBLISHED' }" @click="statusFilter = 'PAGE_STATUS_PUBLISHED'">已发布</button>
      </div>

      <NuxtLink to="/studio/pages/new" class="btn btn-primary">
        <BlogIcon name="tabler:plus" />
        <span>新建独立页面</span>
      </NuxtLink>
    </div>

    <div class="studio-table-wrap">
      <table class="studio-table">
        <thead>
          <tr>
            <th>页面标题与路径</th>
            <th>状态</th>
            <th>导航栏展示</th>
            <th>排序</th>
            <th>更新时间</th>
            <th style="text-align: right;">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loading">
            <td colspan="6" style="text-align: center; padding: 2rem;" class="text-muted">正在加载独立页面…</td>
          </tr>
          <tr v-else-if="!pages.length">
            <td colspan="6" style="text-align: center; padding: 2.5rem;" class="text-muted">
              暂无独立页面，可新建 <code>about</code>（关于页）或 <code>links</code>（友链申请说明）。
            </td>
          </tr>
          <tr v-for="item in pages" :key="item.pageId">
            <td>
              <div class="row-title">
                <NuxtLink :to="`/studio/pages/${item.pageId}`" class="row-title-link">{{ item.title }}</NuxtLink>
              </div>
              <div class="row-sub">/{{ item.slug }}</div>
            </td>
            <td>
              <span
                class="status-badge"
                :class="item.status === 'PAGE_STATUS_PUBLISHED' ? 'status-published' : 'status-draft'"
              >
                {{ item.status === 'PAGE_STATUS_PUBLISHED' ? '已发布' : '草稿' }}
              </span>
            </td>
            <td>
              <span v-if="item.showInNav" class="pill-badge">
                <BlogIcon :name="item.icon || 'tabler:file-text'" />
                <span>展示</span>
              </span>
              <span v-else class="text-muted">隐藏</span>
            </td>
            <td>{{ item.sortOrder ?? 0 }}</td>
            <td class="text-muted">{{ formatDate(item.updateTime, true) }}</td>
            <td>
              <div class="row-actions">
                <NuxtLink :to="`/studio/pages/${item.pageId}`" class="btn btn-sm">编辑</NuxtLink>
                <NuxtLink
                  v-if="item.status === 'PAGE_STATUS_PUBLISHED' && item.slug"
                  :to="`/${item.slug}`"
                  target="_blank"
                  class="btn btn-ghost btn-sm"
                >
                  查看
                </NuxtLink>
                <button type="button" class="btn btn-danger btn-sm" @click="pendingDelete = item">删除</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="pagination.totalSize > 0 || canGoPrev || canGoNext" class="studio-pagination">
      <span class="text-muted">共 {{ pagination.totalSize }} 个页面 · 第 {{ pagination.currentPageIndex + 1 }} 页</span>
      <div style="display: flex; gap: 0.45rem;">
        <button type="button" class="btn btn-sm" :disabled="loading || !canGoPrev" @click="goPrevPage">上一页</button>
        <button type="button" class="btn btn-sm" :disabled="loading || !canGoNext" @click="goNextPage">下一页</button>
      </div>
    </div>

    <DialogRoot :open="Boolean(pendingDelete)" @update:open="v => { if (!v) pendingDelete = null }">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-dialog">
          <DialogTitle class="text-creative" style="font-size: 1.15rem;">确认删除独立页面</DialogTitle>
          <DialogDescription class="text-muted" style="margin: 0.65rem 0 1.25rem; font-size: 0.9rem;">
            确定要删除《{{ pendingDelete?.title }}》（/{{ pendingDelete?.slug }}）吗？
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

.filter-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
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
</style>
