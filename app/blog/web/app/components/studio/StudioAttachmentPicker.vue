<script setup lang="ts">
import type { Attachment, AttachmentKind } from '@plateau/api/plateau/blog/attachment/v1'
import { AttachmentFields } from '@plateau/api/plateau/blog/attachment/v1/attachment.crud'
import { buildFilter, buildOrderBy, enumFilterValue } from '@servora/plateau-utils/crud'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { useAttachmentUpload } from '~/composables/useAttachmentUpload'
import { resolveBlogApiError } from '~/utils/errors'
import { formatBytes } from '~/utils/format'
import { formatAttachmentSnippet } from '~/utils/markdown'

const props = withDefaults(defineProps<{
  open: boolean
  allowSetCover?: boolean
}>(), {
  allowSetCover: true,
})

const emit = defineEmits<{
  'update:open': [value: boolean]
  insert: [snippet: string]
  'select-cover': [url: string]
}>()

const api = useBlogApi()
const { isAdmin } = useBlogSession()
const { uploading, uploadProgressText, uploadFiles } = useAttachmentUpload()

const kindTab = ref<'ALL' | AttachmentKind>('ALL')
const allAuthors = ref(false)
const items = ref<Attachment[]>([])
const loading = ref(false)
const errorText = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

async function loadAttachments() {
  loading.value = true
  errorText.value = ''
  try {
    const filter = kindTab.value === 'ALL'
      ? undefined
      : buildFilter(AttachmentFields, {
          field: AttachmentFields.kind,
          operator: '=',
          value: enumFilterValue<AttachmentKind>(kindTab.value),
        })
    const orderBy = buildOrderBy(AttachmentFields, [
      { field: AttachmentFields.createTime, direction: 'desc' },
    ])
    const res = await api.attachment.ListAttachments({
      pageSize: 30,
      filter,
      orderBy,
      allAuthors: isAdmin.value ? allAuthors.value : false,
    })
    items.value = res.attachments ?? []
  } catch (err) {
    errorText.value = resolveBlogApiError(err).message
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.open, kindTab.value, allAuthors.value],
  ([isOpen]) => {
    if (isOpen) loadAttachments()
  },
)

async function handleSelectFiles(ev: Event) {
  const input = ev.target as HTMLInputElement
  if (!input.files?.length) return
  errorText.value = ''
  try {
    const uploaded = await uploadFiles(input.files)
    if (uploaded.length === 1 && uploaded[0]) {
      emit('insert', formatAttachmentSnippet(uploaded[0]))
    }
    await loadAttachments()
  } catch (err) {
    errorText.value = resolveBlogApiError(err).message
  } finally {
    input.value = ''
  }
}

function insertItem(att: Attachment) {
  const snippet = formatAttachmentSnippet(att)
  if (!snippet) return
  emit('insert', snippet)
  emit('update:open', false)
}

function pickCover(att: Attachment) {
  if (!att.url) return
  emit('select-cover', att.url)
  emit('update:open', false)
}
</script>

<template>
  <DialogRoot :open="open" @update:open="v => emit('update:open', v)">
    <DialogPortal>
      <DialogOverlay class="reka-overlay" />
      <DialogContent class="reka-drawer picker-drawer">
        <div class="drawer-top">
          <DialogTitle class="text-creative" style="font-size: 1.1rem;">上传或选入附件</DialogTitle>
          <button type="button" class="btn btn-ghost btn-sm" @click="emit('update:open', false)">关闭</button>
        </div>
        <DialogDescription class="field-hint" style="margin-bottom: 0.85rem;">
          图片自动插入 <code>:pic</code>，音视频插入播放器，文档包插入下载卡片。
        </DialogDescription>

        <div v-if="errorText" class="studio-banner is-error" style="margin-bottom: 0.75rem;">
          <span>{{ errorText }}</span>
        </div>

        <div class="picker-upload-bar">
          <input
            ref="fileInput"
            type="file"
            multiple
            style="display: none;"
            @change="handleSelectFiles"
          >
          <button type="button" class="btn btn-primary btn-sm" :disabled="uploading" @click="fileInput?.click()">
            <BlogIcon name="tabler:cloud-upload" />
            <span>{{ uploading ? uploadProgressText || '上传中…' : '上传本地文件' }}</span>
          </button>

          <label v-if="isAdmin" class="picker-all-toggle">
            <input v-model="allAuthors" type="checkbox">
            <span>全站附件</span>
          </label>
        </div>

        <div class="picker-tabs">
          <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindTab === 'ALL' }" @click="kindTab = 'ALL'">全部</button>
          <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindTab === 'ATTACHMENT_KIND_IMAGE' }" @click="kindTab = 'ATTACHMENT_KIND_IMAGE'">图片</button>
          <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindTab === 'ATTACHMENT_KIND_MEDIA' }" @click="kindTab = 'ATTACHMENT_KIND_MEDIA'">音视频</button>
          <button type="button" class="btn btn-sm" :class="{ 'btn-primary': kindTab === 'ATTACHMENT_KIND_FILE' }" @click="kindTab = 'ATTACHMENT_KIND_FILE'">文件</button>
        </div>

        <div class="picker-list scrollcheck-y">
          <p v-if="loading" class="text-muted picker-empty">正在读取附件列表…</p>
          <p v-else-if="!items.length" class="text-muted picker-empty">暂无已上传附件，也可直接在编辑器中拖拽或粘贴文件。</p>
          <div v-for="att in items" :key="att.attachmentId" class="picker-item card">
            <img
              v-if="att.kind === 'ATTACHMENT_KIND_IMAGE' && att.url"
              :src="att.url"
              :alt="att.filename || ''"
              class="picker-thumb"
              loading="lazy"
            >
            <div v-else class="picker-thumb picker-thumb-icon">
              <BlogIcon :name="att.kind === 'ATTACHMENT_KIND_MEDIA' ? 'tabler:movie' : 'tabler:file-zip'" />
            </div>

            <div class="picker-meta">
              <div class="picker-name" :title="att.filename">{{ att.filename }}</div>
              <div class="picker-size">{{ formatBytes(att.sizeBytes) }}</div>
            </div>

            <div class="picker-actions">
              <button type="button" class="btn btn-sm" @click="insertItem(att)">插入正文</button>
              <button
                v-if="allowSetCover && att.kind === 'ATTACHMENT_KIND_IMAGE'"
                type="button"
                class="btn btn-ghost btn-sm"
                @click="pickCover(att)"
              >
                设为封面
              </button>
            </div>
          </div>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.picker-drawer {
  display: flex;
  flex-direction: column;
  width: min(30rem, 94vw);
}

.drawer-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 0.25rem;
}

.picker-upload-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.picker-all-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.82rem;
  color: var(--c-text-2);
  cursor: pointer;
}

.picker-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  margin-bottom: 0.75rem;
}

.picker-list {
  flex: 1;
  display: grid;
  align-content: start;
  gap: 0.55rem;
  max-height: 68dvh;
}

.picker-empty {
  padding: 2rem 0.5rem;
  text-align: center;
  font-size: 0.86rem;
}

.picker-item {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  padding: 0.55rem 0.7rem;
}

.picker-thumb {
  flex-shrink: 0;
  width: 2.8rem;
  height: 2.8rem;
  border-radius: 0.45rem;
  object-fit: cover;
  background-color: var(--c-bg-2);
}

.picker-thumb-icon {
  display: grid;
  place-items: center;
  font-size: 1.25rem;
  color: var(--c-primary);
}

.picker-meta {
  flex: 1;
  min-width: 0;
}

.picker-name {
  overflow: hidden;
  font-size: 0.86rem;
  font-weight: 500;
  color: var(--c-text-1);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.picker-size {
  font-size: 0.75rem;
  color: var(--c-text-3);
}

.picker-actions {
  display: flex;
  flex-shrink: 0;
  gap: 0.3rem;
}
</style>
