<script setup lang="ts">
import type { Category } from '@plateau/api/plateau/blog/category/v1'
import type { Post, PostStatus } from '@plateau/api/plateau/blog/post/v1'
import { PostName, PostUpdateFields } from '@plateau/api/plateau/blog/post/v1/post.crud'
import { PostErrorReason } from '@plateau/api/plateau/blog/post/v1/post.errors'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'
import { buildUpdatePatch } from '@servora/plateau-utils/crud'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { resolveBlogApiError } from '~/utils/errors'
import { EDITOR_MDC_SNIPPETS } from '~/utils/markdown'

const props = defineProps<{
  postId?: string
}>()

const api = useBlogApi()
const router = useRouter()
const { isAdmin } = useBlogSession()

const editorRef = ref<{ insertSnippet: (s: string) => void } | null>(null)
const viewMode = ref<'split' | 'write' | 'preview'>('split')
const drawerOpen = ref(false)
const attachmentPickerOpen = ref(false)

const loading = ref(false)
const saving = ref(false)
const banner = ref<{ type: 'error' | 'warning' | 'success'; text: string } | null>(null)
const conflictState = ref(false)

interface PostFormSnapshot {
  title: string
  slug: string
  summary: string
  coverUri: string
  contentMarkdown: string
  category: string
  tags: string[]
  pinned?: boolean
}

const loadedPost = ref<Post | null>(null)
const initialForm = ref<PostFormSnapshot | null>(null)

const resourceName = ref('')
const etag = ref('')
const status = ref<PostStatus>('POST_STATUS_DRAFT')
const title = ref('')
const slug = ref('')
const summary = ref('')
const coverUri = ref('')
const categoryName = ref('')
const selectedTagNames = ref<string[]>([])
const pinned = ref(false)
const contentMarkdown = ref('')

const categories = ref<Category[]>([])
const tags = ref<Tag[]>([])
const newTagInput = ref('')
const creatingTag = ref(false)

function snapshotCurrentForm(): PostFormSnapshot {
  return {
    title: title.value.trim(),
    slug: slug.value.trim(),
    summary: summary.value.trim(),
    coverUri: coverUri.value.trim(),
    contentMarkdown: contentMarkdown.value,
    category: categoryName.value,
    tags: [...selectedTagNames.value],
    ...(isAdmin.value ? { pinned: pinned.value } : {}),
  }
}

function hydrateFromPost(post: Post) {
  loadedPost.value = post
  resourceName.value = post.name || ''
  etag.value = post.etag || ''
  status.value = post.status || 'POST_STATUS_DRAFT'
  title.value = post.title || ''
  slug.value = post.slug || ''
  summary.value = post.summary || ''
  coverUri.value = post.coverUri || ''
  categoryName.value = post.category || ''
  selectedTagNames.value = [...(post.tags ?? [])]
  pinned.value = Boolean(post.pinned)
  contentMarkdown.value = post.contentMarkdown || ''
  initialForm.value = snapshotCurrentForm()
}

async function loadInitialData() {
  loading.value = true
  try {
    const [catRes, tagRes] = await Promise.all([
      api.category.ListCategories({ pageSize: 100 }).catch(() => ({ categories: [] })),
      api.tag.ListTags({ pageSize: 100 }).catch(() => ({ tags: [] })),
    ])
    categories.value = catRes.categories ?? []
    tags.value = tagRes.tags ?? []

    if (props.postId) {
      const post = await api.post.GetPost({ name: PostName.format({ post: props.postId }) })
      hydrateFromPost(post)
    }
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
  loadInitialData()
})

const snippets = EDITOR_MDC_SNIPPETS

function toggleTag(tagName?: string) {
  if (!tagName) return
  const idx = selectedTagNames.value.indexOf(tagName)
  if (idx >= 0) {
    selectedTagNames.value.splice(idx, 1)
  } else {
    selectedTagNames.value.push(tagName)
  }
}

async function createInlineTag() {
  const name = newTagInput.value.trim()
  if (!name || creatingTag.value) return
  creatingTag.value = true
  try {
    const created = await api.tag.CreateTag({ tag: { displayName: name } })
    if (created.name) {
      tags.value = [...tags.value, created]
      if (!selectedTagNames.value.includes(created.name)) {
        selectedTagNames.value.push(created.name)
      }
      newTagInput.value = ''
    }
  } catch (err) {
    banner.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    creatingTag.value = false
  }
}

async function saveDraft(silentIfUnchanged = false): Promise<Post | null> {
  if (!title.value.trim()) {
    banner.value = { type: 'error', text: '请先填写文章标题。' }
    return null
  }
  saving.value = true
  banner.value = null
  conflictState.value = false
  try {
    if (!resourceName.value) {
      const created = await api.post.CreatePost({
        post: {
          title: title.value.trim(),
          slug: slug.value.trim() || undefined,
          summary: summary.value.trim() || undefined,
          coverUri: coverUri.value.trim() || undefined,
          category: categoryName.value || undefined,
          tags: selectedTagNames.value,
          pinned: isAdmin.value ? pinned.value : false,
          contentMarkdown: contentMarkdown.value,
        },
      })
      hydrateFromPost(created)
      banner.value = { type: 'success', text: '草稿已创建并保存。' }
      if (created.postId && !props.postId) {
        await router.replace(`/studio/posts/${created.postId}`)
      }
      return created
    }

    const currentForm = snapshotCurrentForm()
    const patch = buildUpdatePatch(
      PostUpdateFields,
      initialForm.value ?? {},
      currentForm,
      { clearableFields: ['summary', 'coverUri', 'category'] },
    )
    if (!patch.hasChanges) {
      if (!silentIfUnchanged) {
        banner.value = { type: 'success', text: '内容未发生变化，无需重复保存。' }
      }
      return loadedPost.value
    }

    const updated = await api.post.UpdatePost({
      post: {
        name: resourceName.value,
        etag: etag.value,
        ...patch.body,
      },
      updateMask: patch.updateMask,
    })
    hydrateFromPost(updated)
    banner.value = { type: 'success', text: '更改已保存。' }
    return updated
  } catch (err) {
    const parsed = resolveBlogApiError(err)
    if (parsed.isEtagMismatch || parsed.reason === PostErrorReason.POST_ERROR_REASON_ETAG_MISMATCH) {
      conflictState.value = true
      banner.value = { type: 'warning', text: parsed.message }
    } else if (!parsed.silent) {
      banner.value = { type: 'error', text: parsed.message }
    }
    return null
  } finally {
    saving.value = false
  }
}

async function saveAndPublish() {
  const saved = await saveDraft(true)
  if (!saved?.name) return
  saving.value = true
  try {
    const published = await api.post.PublishPost({
      name: saved.name,
      etag: saved.etag,
    })
    hydrateFromPost(published)
    banner.value = { type: 'success', text: '文章已正式发布并同步至搜索索引。' }
  } catch (err) {
    banner.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    saving.value = false
  }
}

async function handleArchive() {
  if (!resourceName.value) return
  saving.value = true
  try {
    const archived = await api.post.ArchivePost({
      name: resourceName.value,
      etag: etag.value,
    })
    hydrateFromPost(archived)
    banner.value = { type: 'success', text: '文章已下线归档。' }
  } catch (err) {
    banner.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    saving.value = false
  }
}

async function copyLocalContent() {
  if (!import.meta.client) return
  await navigator.clipboard.writeText(contentMarkdown.value)
  banner.value = { type: 'success', text: '本地编辑器全文已复制到剪贴板，您可以安全刷新或合并。' }
}

async function reloadRemotePost() {
  if (!resourceName.value) return
  loading.value = true
  try {
    const fresh = await api.post.GetPost({ name: resourceName.value })
    hydrateFromPost(fresh)
    conflictState.value = false
    banner.value = { type: 'success', text: '已加载服务端最新版本。' }
  } catch (err) {
    banner.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="editor-workspace">
    <div v-if="banner" class="studio-banner" :class="`is-${banner.type}`">
      <span>{{ banner.text }}</span>
      <div v-if="conflictState" class="conflict-actions">
        <button type="button" class="btn btn-sm" @click="copyLocalContent">复制本地草稿</button>
        <button type="button" class="btn btn-danger btn-sm" @click="reloadRemotePost">加载远端版本覆盖</button>
      </div>
    </div>

    <div class="editor-header-bar card">
      <input
        v-model="title"
        type="text"
        placeholder="输入文章标题…"
        class="editor-title-input text-creative"
      >

      <div class="editor-actions">
        <span
          class="status-badge"
          :class="{
            'status-published': status === 'POST_STATUS_PUBLISHED',
            'status-archived': status === 'POST_STATUS_ARCHIVED',
            'status-draft': status !== 'POST_STATUS_PUBLISHED' && status !== 'POST_STATUS_ARCHIVED',
          }"
        >
          {{ status === 'POST_STATUS_PUBLISHED' ? '已发布' : status === 'POST_STATUS_ARCHIVED' ? '已归档' : '草稿' }}
        </span>

        <NuxtLink
          v-if="status === 'POST_STATUS_PUBLISHED' && slug"
          :to="`/posts/${slug}`"
          target="_blank"
          class="btn btn-ghost btn-sm"
        >
          <BlogIcon name="tabler:external-link" />
          <span>查看线上页</span>
        </NuxtLink>

        <button type="button" class="btn btn-sm" @click="drawerOpen = true">
          <BlogIcon name="tabler:adjustments" />
          <span>文章属性</span>
        </button>

        <button type="button" class="btn btn-sm" :disabled="saving || loading" @click="saveDraft(false)">
          <BlogIcon name="tabler:device-floppy" />
          <span>{{ saving ? '保存中…' : '保存' }}</span>
        </button>

        <button
          v-if="status === 'POST_STATUS_PUBLISHED'"
          type="button"
          class="btn btn-sm"
          :disabled="saving"
          @click="handleArchive"
        >
          下线归档
        </button>

        <button type="button" class="btn btn-primary btn-sm" :disabled="saving || loading" @click="saveAndPublish">
          <BlogIcon name="tabler:send" />
          <span>{{ status === 'POST_STATUS_PUBLISHED' ? '保存并更新发布' : '发布文章' }}</span>
        </button>
      </div>
    </div>

    <div class="editor-toolbar card">
      <div class="snippet-buttons">
        <button
          type="button"
          class="btn btn-sm"
          @click="attachmentPickerOpen = true"
        >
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
        <div class="preview-header">实时渲染预览（与读者端同源安全白名单）</div>
        <BlogMarkdown :content="contentMarkdown" />
      </div>
    </div>

    <DialogRoot v-model:open="drawerOpen">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-drawer">
          <div class="drawer-top">
            <DialogTitle class="text-creative" style="font-size: 1.1rem;">文章元数据与分类设置</DialogTitle>
            <button type="button" class="btn btn-ghost btn-sm" @click="drawerOpen = false">关闭</button>
          </div>
          <DialogDescription class="field-hint" style="margin-bottom: 1rem;">
            配置公开访问短链、摘要、封面外链及分类标签归属。
          </DialogDescription>

          <div class="drawer-fields">
            <div class="field-group">
              <label class="field-label">自定义短链（Slug）</label>
              <input v-model="slug" type="text" class="field-input" placeholder="留空将根据标题自动生成，修改已发布短链会自动保留 301 重定向">
            </div>

            <div class="field-group">
              <label class="field-label">所属分类专栏</label>
              <select v-model="categoryName" class="field-select">
                <option value="">未选择分类</option>
                <option v-for="cat in categories" :key="cat.name" :value="cat.name">
                  {{ cat.displayName }}
                </option>
              </select>
            </div>

            <div class="field-group">
              <label class="field-label">话题标签</label>
              <div class="tag-selector">
                <button
                  v-for="tag in tags"
                  :key="tag.name"
                  type="button"
                  class="pill-badge"
                  :class="{ 'is-selected': tag.name && selectedTagNames.includes(tag.name) }"
                  @click="toggleTag(tag.name)"
                >
                  #{{ tag.displayName }}
                </button>
              </div>
              <div class="inline-tag-creator">
                <input
                  v-model="newTagInput"
                  type="text"
                  class="field-input"
                  placeholder="新建标签名称…"
                  @keydown.enter.prevent="createInlineTag"
                >
                <button type="button" class="btn btn-sm" :disabled="creatingTag" @click="createInlineTag">
                  添加
                </button>
              </div>
            </div>

            <div class="field-group">
              <label class="field-label">封面图链接</label>
              <div style="display: flex; gap: 0.45rem;">
                <input v-model="coverUri" type="url" class="field-input" style="flex: 1;" placeholder="https://s3.plateau.localhost:8443/blog/...">
                <button type="button" class="btn btn-sm" @click="attachmentPickerOpen = true">选择附件</button>
              </div>
            </div>

            <div class="field-group">
              <label class="field-label">摘要简介</label>
              <textarea v-model="summary" class="field-textarea" placeholder="用于首页卡片、RSS 订阅与搜索引擎摘要…" />
            </div>

            <label v-if="isAdmin" class="checkbox-row">
              <input v-model="pinned" type="checkbox">
              <span>在博客首页置顶展示（仅站长可设置）</span>
            </label>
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

.conflict-actions {
  display: flex;
  gap: 0.5rem;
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

.editor-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
}

.editor-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.45rem 0.75rem;
}

.snippet-buttons,
.view-mode-group {
  display: flex;
  flex-wrap: wrap;
  gap: 0.3rem;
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
  gap: 1rem;
}

.tag-selector {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.pill-badge.is-selected {
  border-color: var(--c-primary);
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.inline-tag-creator {
  display: flex;
  gap: 0.45rem;
  margin-top: 0.35rem;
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
