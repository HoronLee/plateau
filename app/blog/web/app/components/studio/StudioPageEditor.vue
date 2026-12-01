<script setup lang="ts">
import type { Page, PageStatus } from '@plateau/api/plateau/blog/page/v1'
import { PageName, PageUpdateFields } from '@plateau/api/plateau/blog/page/v1/page.crud'
import { PageErrorReason } from '@plateau/api/plateau/blog/page/v1/page.errors'
import { buildUpdatePatch } from '@servora/plateau-utils/crud'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { resolveBlogApiError } from '~/utils/errors'
import { EDITOR_MDC_SNIPPETS } from '~/utils/markdown'

const props = defineProps<{
  pageId?: string
}>()

const api = useBlogApi()
const router = useRouter()

const editorRef = ref<{ insertSnippet: (s: string) => void } | null>(null)
const viewMode = ref<'split' | 'write' | 'preview'>('split')
const drawerOpen = ref(false)
const attachmentPickerOpen = ref(false)

const loading = ref(false)
const saving = ref(false)
const banner = ref<{ type: 'error' | 'warning' | 'success'; text: string } | null>(null)
const conflictState = ref(false)

interface PageFormSnapshot {
  title: string
  slug: string
  summary: string
  coverUri: string
  icon: string
  contentMarkdown: string
  showInNav: boolean
  allowComment: boolean
  sortOrder: number
  status: PageStatus
}

const loadedPage = ref<Page | null>(null)
const initialForm = ref<PageFormSnapshot | null>(null)

const resourceName = ref('')
const etag = ref('')
const title = ref('')
const slug = ref('')
const summary = ref('')
const coverUri = ref('')
const icon = ref('tabler:file-text')
const showInNav = ref(true)
const allowComment = ref(true)
const sortOrder = ref(0)
const status = ref<PageStatus>('PAGE_STATUS_DRAFT')
const contentMarkdown = ref('')

const snippets = EDITOR_MDC_SNIPPETS

function snapshotCurrentForm(): PageFormSnapshot {
  return {
    title: title.value.trim(),
    slug: slug.value.trim(),
    summary: summary.value.trim(),
    coverUri: coverUri.value.trim(),
    icon: icon.value.trim(),
    contentMarkdown: contentMarkdown.value,
    showInNav: showInNav.value,
    allowComment: allowComment.value,
    sortOrder: Number(sortOrder.value) || 0,
    status: status.value,
  }
}

function hydrateFromPage(page: Page) {
  loadedPage.value = page
  resourceName.value = page.name || ''
  etag.value = page.etag || ''
  title.value = page.title || ''
  slug.value = page.slug || ''
  summary.value = page.summary || ''
  coverUri.value = page.coverUri || ''
  icon.value = page.icon || 'tabler:file-text'
  showInNav.value = Boolean(page.showInNav)
  allowComment.value = page.allowComment ?? true
  sortOrder.value = page.sortOrder ?? 0
  status.value = page.status || 'PAGE_STATUS_DRAFT'
  contentMarkdown.value = page.contentMarkdown || ''
  initialForm.value = snapshotCurrentForm()
}

async function loadPage() {
  if (!props.pageId) return
  loading.value = true
  try {
    const page = await api.page.GetPage({ name: PageName.format({ page: props.pageId }) })
    hydrateFromPage(page)
  } catch (err) {
    const parsed = resolveBlogApiError(err)
    if (!parsed.silent) {
      banner.value = { type: 'error', text: parsed.message }
    }
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadPage()
})

async function persistPage(targetStatus?: PageStatus) {
  if (!title.value.trim()) {
    banner.value = { type: 'error', text: '请填写独立页面标题。' }
    return
  }
  if (!slug.value.trim()) {
    drawerOpen.value = true
    banner.value = { type: 'error', text: '请在「页面属性」中填写公开路径短链（如 about、uses 或 links）。' }
    return
  }
  if (targetStatus) {
    status.value = targetStatus
  }

  saving.value = true
  banner.value = null
  conflictState.value = false
  try {
    if (!resourceName.value) {
      const created = await api.page.CreatePage({
        page: {
          title: title.value.trim(),
          slug: slug.value.trim(),
          summary: summary.value.trim() || undefined,
          coverUri: coverUri.value.trim() || undefined,
          icon: icon.value.trim() || undefined,
          showInNav: showInNav.value,
          allowComment: allowComment.value,
          sortOrder: Number(sortOrder.value) || 0,
          status: status.value,
          contentMarkdown: contentMarkdown.value,
        },
      })
      hydrateFromPage(created)
      banner.value = { type: 'success', text: status.value === 'PAGE_STATUS_PUBLISHED' ? '独立页面已创建并正式发布。' : '独立页面草稿已创建。' }
      if (created.pageId && !props.pageId) {
        await router.replace(`/studio/pages/${created.pageId}`)
      }
      return
    }

    const currentForm = snapshotCurrentForm()
    const patch = buildUpdatePatch(
      PageUpdateFields,
      initialForm.value ?? {},
      currentForm,
      { clearableFields: ['summary', 'coverUri', 'icon'] },
    )
    if (!patch.hasChanges) {
      banner.value = { type: 'success', text: '页面未发生变化。' }
      return
    }

    const updated = await api.page.UpdatePage({
      page: {
        name: resourceName.value,
        etag: etag.value,
        ...patch.body,
      },
      updateMask: patch.updateMask,
    })
    hydrateFromPage(updated)
    banner.value = { type: 'success', text: updated.status === 'PAGE_STATUS_PUBLISHED' ? '独立页面已更新并生效。' : '独立页面已保存。' }
  } catch (err) {
    const parsed = resolveBlogApiError(err)
    if (parsed.isEtagMismatch || parsed.reason === PageErrorReason.PAGE_ERROR_REASON_ETAG_MISMATCH) {
      conflictState.value = true
      banner.value = { type: 'warning', text: parsed.message }
    } else if (!parsed.silent) {
      banner.value = { type: 'error', text: parsed.message }
    }
  } finally {
    saving.value = false
  }
}

async function copyLocalContent() {
  if (!import.meta.client) return
  await navigator.clipboard.writeText(contentMarkdown.value)
  banner.value = { type: 'success', text: '本地编辑器内容已复制到剪贴板。' }
}
</script>

<template>
  <div class="editor-workspace">
    <div v-if="banner" class="studio-banner" :class="`is-${banner.type}`">
      <span>{{ banner.text }}</span>
      <div v-if="conflictState" style="display: flex; gap: 0.5rem;">
        <button type="button" class="btn btn-sm" @click="copyLocalContent">复制本地内容</button>
        <button type="button" class="btn btn-danger btn-sm" @click="loadPage">重新拉取远端版本</button>
      </div>
    </div>

    <div class="editor-header-bar card">
      <input
        v-model="title"
        type="text"
        placeholder="输入独立页面标题（如：关于我 / 友链说明）…"
        class="editor-title-input text-creative"
      >

      <div class="editor-actions">
        <span
          class="status-badge"
          :class="status === 'PAGE_STATUS_PUBLISHED' ? 'status-published' : 'status-draft'"
        >
          {{ status === 'PAGE_STATUS_PUBLISHED' ? '已发布' : '草稿' }}
        </span>

        <NuxtLink
          v-if="status === 'PAGE_STATUS_PUBLISHED' && slug"
          :to="`/${slug}`"
          target="_blank"
          class="btn btn-ghost btn-sm"
        >
          <BlogIcon name="tabler:external-link" />
          <span>查看线上页</span>
        </NuxtLink>

        <button type="button" class="btn btn-sm" @click="drawerOpen = true">
          <BlogIcon name="tabler:adjustments" />
          <span>页面属性 ({{ slug ? `/${slug}` : '未设短链' }})</span>
        </button>

        <button type="button" class="btn btn-sm" :disabled="saving || loading" @click="persistPage()">
          <BlogIcon name="tabler:device-floppy" />
          <span>{{ saving ? '保存中…' : '保存' }}</span>
        </button>

        <button
          type="button"
          class="btn btn-primary btn-sm"
          :disabled="saving || loading"
          @click="persistPage('PAGE_STATUS_PUBLISHED')"
        >
          <BlogIcon name="tabler:send" />
          <span>{{ status === 'PAGE_STATUS_PUBLISHED' ? '保存并更新发布' : '正式发布' }}</span>
        </button>
      </div>
    </div>

    <div class="editor-toolbar card">
      <div class="snippet-buttons">
        <button type="button" class="btn btn-sm" @click="attachmentPickerOpen = true">
          <BlogIcon name="tabler:cloud-upload" />
          <span>上传 / 附件库</span>
        </button>
        <button
          v-for="item in snippets"
          :key="item.label"
          type="button"
          class="btn btn-ghost btn-sm"
          @click="editorRef?.insertSnippet(item.code)"
        >
          <BlogIcon :name="item.icon" />
          <span>{{ item.label }}</span>
        </button>
      </div>

      <div class="view-mode-group">
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': viewMode === 'write' }" @click="viewMode = 'write'">源码</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': viewMode === 'split' }" @click="viewMode = 'split'">分栏</button>
        <button type="button" class="btn btn-sm" :class="{ 'btn-primary': viewMode === 'preview' }" @click="viewMode = 'preview'">预览</button>
      </div>
    </div>

    <div class="editor-panes" :class="`mode-${viewMode}`">
      <div v-show="viewMode !== 'preview'" class="editor-pane-source">
        <ClientOnly>
          <StudioCodeMirrorEditor
            ref="editorRef"
            v-model="contentMarkdown"
            @upload-error="msg => { banner = { type: 'error', text: msg } }"
            @upload-success="n => { banner = { type: 'success', text: `已直传并插入 ${n} 个附件。` } }"
          />
          <template #fallback>
            <textarea v-model="contentMarkdown" class="field-textarea" style="min-height: 540px;" />
          </template>
        </ClientOnly>
      </div>

      <div v-show="viewMode !== 'write'" class="editor-pane-preview card scrollcheck-y">
        <div class="preview-header">实时渲染预览</div>
        <BlogMarkdown :content="contentMarkdown" />
      </div>
    </div>

    <DialogRoot v-model:open="drawerOpen">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-drawer">
          <div class="drawer-top">
            <DialogTitle class="text-creative" style="font-size: 1.1rem;">独立页面路由与导航设置</DialogTitle>
            <button type="button" class="btn btn-ghost btn-sm" @click="drawerOpen = false">关闭</button>
          </div>
          <DialogDescription class="field-hint" style="margin-bottom: 1rem;">
            填写 <code>about</code> 将挂载至 <code>/about</code>；填写 <code>links</code> 将作为友链页底部「申请友链」标签页正文。
          </DialogDescription>

          <div class="drawer-fields">
            <div class="field-group">
              <label class="field-label">页面短链（必填，不含前导斜杠）</label>
              <input v-model="slug" type="text" class="field-input" placeholder="about / uses / links">
            </div>

            <div class="field-group">
              <label class="field-label">发布状态</label>
              <select v-model="status" class="field-select">
                <option value="PAGE_STATUS_DRAFT">草稿（不公开）</option>
                <option value="PAGE_STATUS_PUBLISHED">已发布（公开可访问）</option>
              </select>
            </div>

            <label class="checkbox-row">
              <input v-model="showInNav" type="checkbox">
              <span>显示在博客左侧导航栏与页脚菜单中</span>
            </label>

            <label class="checkbox-row">
              <input v-model="allowComment" type="checkbox">
              <span>开启本页面底部评论互动区</span>
            </label>

            <div class="field-group">
              <label class="field-label">导航图标（Iconify 名称）</label>
              <input v-model="icon" type="text" class="field-input" placeholder="tabler:info-circle">
            </div>

            <div class="field-group">
              <label class="field-label">导航排序权重（越小越靠前）</label>
              <input v-model.number="sortOrder" type="number" class="field-input">
            </div>

            <div class="field-group">
              <label class="field-label">横幅封面图链接</label>
              <div style="display: flex; gap: 0.45rem;">
                <input v-model="coverUri" type="url" class="field-input" style="flex: 1;" placeholder="可选封面图 URL">
                <button type="button" class="btn btn-sm" @click="attachmentPickerOpen = true">选择附件</button>
              </div>
            </div>

            <div class="field-group">
              <label class="field-label">SEO 摘要说明</label>
              <textarea v-model="summary" class="field-textarea" placeholder="用于页面搜索引擎描述…" />
            </div>
          </div>
        </DialogContent>
      </DialogPortal>
    </DialogRoot>

    <StudioAttachmentPicker
      v-model:open="attachmentPickerOpen"
      @insert="snippet => editorRef?.insertSnippet(snippet)"
      @select-cover="url => { coverUri = url }"
    />
  </div>
</template>

<style scoped>
.editor-workspace {
  display: grid;
  gap: 0.85rem;
}

.editor-header-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.75rem 1rem;
}

.editor-title-input {
  flex: 1;
  min-width: 220px;
  border: none;
  outline: none;
  background: transparent;
  font-size: 1.3rem;
  color: var(--c-text);
}

.editor-actions,
.snippet-buttons,
.view-mode-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}

.editor-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.45rem 0.75rem;
}

.editor-panes {
  display: grid;
  gap: 1rem;
  min-height: 68vh;
}

.editor-panes.mode-split {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

@media (max-width: 960px) {
  .editor-panes.mode-split {
    grid-template-columns: 1fr;
  }
}

.editor-pane-preview {
  max-height: 74vh;
  padding: 0.5rem 0.75rem;
}

.preview-header {
  padding: 0.35rem 0.75rem 0.6rem;
  border-bottom: 1px solid var(--c-border);
  font-size: 0.76rem;
  color: var(--c-text-3);
}

.drawer-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 0.35rem;
}

.drawer-fields {
  display: grid;
  gap: 0.95rem;
}

.checkbox-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.86rem;
  color: var(--c-text-1);
  cursor: pointer;
}
</style>
