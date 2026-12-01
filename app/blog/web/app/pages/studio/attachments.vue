<script setup lang="ts">
import type { Attachment, AttachmentKind } from '@plateau/api/plateau/blog/attachment/v1'
import { AttachmentFields } from '@plateau/api/plateau/blog/attachment/v1/attachment.crud'
import type { FilterExpression } from '@servora/plateau-utils/crud'
import {
  applyCursorPage,
  buildFilter,
  buildOrderBy,
  createCursorPagination,
  currentCursorToken,
  enumFilterValue,
  filterContains,
  hasNextCursorPage,
  hasPrevCursorPage,
  nextCursorPage,
  prevCursorPage,
  resetCursorPagination,
} from '@servora/plateau-utils/crud'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { useAttachmentUpload } from '~/composables/useAttachmentUpload'
import { resolveBlogApiError } from '~/utils/errors'
import { formatBytes, formatDate } from '~/utils/format'
import { formatAttachmentSnippet } from '~/utils/markdown'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '附件中心 | 创作工作台',
})

const api = useBlogApi()
const { canWrite, isAdmin } = useBlogSession()
const { uploading, uploadProgressText, uploadFiles } = useAttachmentUpload()

const kindFilter = ref<'ALL' | AttachmentKind>('ALL')
const searchKeyword = ref('')
const allAuthors = ref(false)
const attachments = ref<Attachment[]>([])
const pagination = ref(createCursorPagination(24))
const loading = ref(false)
const dragOver = ref(false)
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)
const pendingDelete = ref<Attachment | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)

const canGoPrev = computed(() => hasPrevCursorPage(pagination.value))
const canGoNext = computed(() => hasNextCursorPage(pagination.value))

async function fetchAttachments() {
  if (!canWrite.value) return
  loading.value = true
  try {
    const clauses: Array<FilterExpression<(typeof AttachmentFields)[keyof typeof AttachmentFields]>> = []
    if (kindFilter.value !== 'ALL') {
      clauses.push({
        field: AttachmentFields.kind,
        operator: '=',
        value: enumFilterValue<AttachmentKind>(kindFilter.value),
      })
    }
    const kw = searchKeyword.value.trim()
    if (kw) {
      clauses.push({
        field: AttachmentFields.filename,
        operator: '=',
        value: filterContains(kw),
      })
    }
    const filter = clauses.length === 0
      ? undefined
      : clauses.length === 1
        ? buildFilter(AttachmentFields, clauses[0])
        : buildFilter(AttachmentFields, { and: clauses })

    const orderBy = buildOrderBy(AttachmentFields, [
      { field: AttachmentFields.createTime, direction: 'desc' },
    ])
    const res = await api.attachment.ListAttachments({
      pageSize: pagination.value.pageSize,
      pageToken: currentCursorToken(pagination.value),
      filter,
      orderBy,
      allAuthors: isAdmin.value ? allAuthors.value : false,
      includeTotal: true,
    })
    const items = res.attachments ?? []
    const applied = applyCursorPage(pagination.value, {
      itemCount: items.length,
      nextPageToken: res.nextPageToken,
      totalSize: res.totalSize,
    })
    pagination.value = applied.state
    if (applied.fallbackToPreviousPage) {
      await fetchAttachments()
      return
    }
    attachments.value = items
  } catch (err) {
    const parsed = resolveBlogApiError(err)
    if (!parsed.silent) {
      feedback.value = { type: 'error', text: parsed.message }
    }
  } finally {
    loading.value = false
  }
}

watch([canWrite, kindFilter, allAuthors], () => {
  pagination.value = resetCursorPagination(pagination.value)
  fetchAttachments()
}, { immediate: true })

function triggerSearch() {
  pagination.value = resetCursorPagination(pagination.value)
  fetchAttachments()
}

function goPrevPage() {
  const prev = prevCursorPage(pagination.value)
  if (!prev) return
  pagination.value = prev
  fetchAttachments()
}

function goNextPage() {
  const next = nextCursorPage(pagination.value)
  if (!next) return
  pagination.value = next
  fetchAttachments()
}

async function handleBatchUpload(raw: FileList | File[]) {
  feedback.value = null
  try {
    const uploaded = await uploadFiles(raw)
    if (uploaded.length) {
      feedback.value = { type: 'success', text: `已成功直传 ${uploaded.length} 个文件至对象存储。` }
      pagination.value = resetCursorPagination(pagination.value)
      await fetchAttachments()
    }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function onFileInputChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  if (input.files?.length) {
    await handleBatchUpload(input.files)
  }
  input.value = ''
}

async function onDropZone(ev: DragEvent) {
  dragOver.value = false
  if (ev.dataTransfer?.files?.length) {
    await handleBatchUpload(ev.dataTransfer.files)
  }
}

async function copyText(text: string, label: string) {
  if (!import.meta.client || !text) return
  await navigator.clipboard.writeText(text)
  feedback.value = { type: 'success', text: `${label}已复制到剪贴板。` }
}

async function confirmDelete() {
  const target = pendingDelete.value
  if (!target?.name) return
  try {
    await api.attachment.DeleteAttachment({ name: target.name, etag: target.etag })
    pendingDelete.value = null
    feedback.value = { type: 'success', text: `附件「${target.filename}」已从对象存储彻底移除。` }
    await fetchAttachments()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}
</script>

<template>
  <div v-if="!canWrite" class="card" style="padding: 2.5rem; text-align: center;">
    <p class="text-muted">需要创作者或站长权限方可访问附件中心。</p>
    <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">返回创作台</NuxtLink>
  </div>

  <div v-else class="attachments-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div
      class="upload-dropzone card"
      :class="{ 'is-dragover': dragOver }"
      @dragover.prevent="dragOver = true"
      @dragleave="dragOver = false"
      @drop.prevent="onDropZone"
    >
      <input
        ref="fileInput"
        type="file"
        multiple
        style="display: none;"
        @change="onFileInputChange"
      >
      <BlogIcon name="tabler:cloud-upload" class="dropzone-icon" />
      <div class="dropzone-text">
        <strong class="text-creative">拖拽图片、音视频或文档到此处，直接上传至 RustFS / S3</strong>
        <span class="text-muted">扁平化统一附件库，单文件默认上限 200MB；写作时也可直接在编辑器粘贴或拖入文件。</span>
      </div>
      <button type="button" class="btn btn-primary" :disabled="uploading" @click="fileInput?.click()">
        <BlogIcon name="tabler:upload" />
        <span>{{ uploading ? uploadProgressText || '上传中…' : '选择文件上传' }}</span>
      </button>
    </div>

    <div class="studio-toolbar">
      <div class="filter-tabs">
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindFilter === 'ALL' }" @click="kindFilter = 'ALL'">全部</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindFilter === 'ATTACHMENT_KIND_IMAGE' }" @click="kindFilter = 'ATTACHMENT_KIND_IMAGE'">图片</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindFilter === 'ATTACHMENT_KIND_MEDIA' }" @click="kindFilter = 'ATTACHMENT_KIND_MEDIA'">音视频</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindFilter === 'ATTACHMENT_KIND_FILE' }" @click="kindFilter = 'ATTACHMENT_KIND_FILE'">文件</button>
      </div>

      <div class="toolbar-right">
        <div class="search-inline">
          <input
            v-model="searchKeyword"
            type="search"
            class="field-input"
            placeholder="按文件名筛选…"
            @keydown.enter.prevent="triggerSearch"
          >
          <button type="button" class="btn btn-sm" @click="triggerSearch">查询</button>
        </div>

        <label v-if="isAdmin" class="all-toggle">
          <input v-model="allAuthors" type="checkbox">
          <span>查看全站所有作者附件</span>
        </label>
      </div>
    </div>

    <div v-if="loading" class="card empty-box text-muted">
      正在加载附件列表…
    </div>
    <div v-else-if="!attachments.length" class="card empty-box text-muted">
      当前筛选下暂无已就绪附件。
    </div>
    <div v-else class="attachment-grid">
      <article v-for="att in attachments" :key="att.attachmentId" class="attachment-card card">
        <div class="att-preview">
          <img
            v-if="att.kind === 'ATTACHMENT_KIND_IMAGE' && att.url"
            :src="att.url"
            :alt="att.filename || ''"
            loading="lazy"
          >
          <video
            v-else-if="att.kind === 'ATTACHMENT_KIND_MEDIA' && att.url && !(att.mimeType || '').startsWith('audio/')"
            :src="att.url"
            preload="metadata"
            muted
          />
          <div v-else class="att-icon-placeholder">
            <BlogIcon :name="(att.mimeType || '').startsWith('audio/') ? 'tabler:music' : 'tabler:file-description'" />
            <span>{{ att.mimeType || 'file' }}</span>
          </div>
        </div>

        <div class="att-body">
          <div class="att-name" :title="att.filename">{{ att.filename }}</div>
          <div class="att-meta text-muted">
            <span>{{ formatBytes(att.sizeBytes) }}</span>
            <span>·</span>
            <span>{{ formatDate(att.createTime) }}</span>
            <template v-if="isAdmin && allAuthors && att.owner?.displayName">
              <span>·</span>
              <span>{{ att.owner.displayName }}</span>
            </template>
          </div>
          <div class="att-actions">
            <button type="button" class="btn btn-sm" @click="copyText(formatAttachmentSnippet(att).trim(), 'MDC 语法')">
              复制 MDC
            </button>
            <button type="button" class="btn btn-ghost btn-sm" @click="copyText(att.url || '', '公开直链')">
              复制直链
            </button>
            <button type="button" class="btn btn-danger btn-sm" style="margin-inline-start: auto;" @click="pendingDelete = att">
              删除
            </button>
          </div>
        </div>
      </article>
    </div>

    <div v-if="pagination.totalSize > 0 || canGoPrev || canGoNext" class="studio-pagination">
      <span class="text-muted">共 {{ pagination.totalSize }} 个附件 · 第 {{ pagination.currentPageIndex + 1 }} 页</span>
      <div style="display: flex; gap: 0.45rem;">
        <button type="button" class="btn btn-sm" :disabled="loading || !canGoPrev" @click="goPrevPage">上一页</button>
        <button type="button" class="btn btn-sm" :disabled="loading || !canGoNext" @click="goNextPage">下一页</button>
      </div>
    </div>

    <DialogRoot :open="Boolean(pendingDelete)" @update:open="v => { if (!v) pendingDelete = null }">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-dialog">
          <DialogTitle class="text-creative" style="font-size: 1.15rem;">确认删除附件</DialogTitle>
          <DialogDescription class="text-muted" style="margin: 0.65rem 0 1.25rem; font-size: 0.9rem;">
            确定要永久删除「{{ pendingDelete?.filename }}」吗？对象存储中的底层文件也会同步移除。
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
.attachments-page {
  display: grid;
  gap: 1rem;
}

.upload-dropzone {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 1rem;
  padding: 1.15rem 1.35rem;
  border-style: dashed;
  border-width: 1.5px;
}

.upload-dropzone.is-dragover {
  border-color: var(--c-primary);
  background-color: var(--c-primary-soft);
}

.dropzone-icon {
  font-size: 2rem;
  color: var(--c-primary);
}

.dropzone-text {
  flex: 1;
  min-width: 240px;
  display: grid;
  gap: 0.2rem;
  font-size: 0.88rem;
}

.studio-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.filter-tabs,
.toolbar-right,
.search-inline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
}

.all-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.84rem;
  color: var(--c-text-2);
  cursor: pointer;
}

.empty-box {
  padding: 2.75rem 1.5rem;
  text-align: center;
}

.attachment-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  gap: 0.9rem;
}

.attachment-card {
  display: flex;
  flex-direction: column;
  overflow: hidden;
}

.att-preview {
  height: 9.5rem;
  background-color: var(--c-bg-2);
  overflow: hidden;
}

.att-preview img,
.att-preview video {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.att-icon-placeholder {
  display: grid;
  place-content: center;
  justify-items: center;
  gap: 0.35rem;
  height: 100%;
  font-size: 2rem;
  color: var(--c-primary);
}

.att-icon-placeholder span {
  font-size: 0.75rem;
  color: var(--c-text-3);
}

.att-body {
  display: grid;
  gap: 0.45rem;
  padding: 0.75rem 0.85rem;
}

.att-name {
  overflow: hidden;
  font-size: 0.9rem;
  font-weight: 600;
  color: var(--c-text);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.att-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 0.3rem;
  font-size: 0.76rem;
}

.att-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  margin-top: 0.2rem;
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
