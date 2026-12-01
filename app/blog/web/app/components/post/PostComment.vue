<script setup lang="ts">
import type {
  Comment,
  CommentAuthorBadge,
  CommentTargetType,
} from '@plateau/api/plateau/blog/comment/v1'
import { CommentName } from '@plateau/api/plateau/blog/comment/v1/comment.crud'
import { resolveBlogApiError } from '~/utils/errors'
import { formatDate, formatRelativeTime } from '~/utils/format'

const props = defineProps<{
  targetType: CommentTargetType
  targetId?: string
  postOwnerId?: string
}>()

const GUEST_STORAGE_KEY = 'blog:guest-commenter'

const EMOJI_PRESETS = [
  '👍', '🎉', '🔥', '❤️', '😂', '🤔', '🙌', '✨',
  '💡', '🚀', '👏', '🥳', '😎', '🤝', '🫡', '☕',
  '👀', '💯', '🌟', '📝', '🐛', '✅', '🙏', '🥹',
]

const KAOMOJI_PRESETS = [
  '(｡･ω･｡)', '(´∀｀)', '(≧∇≦)ﾉ', '(￣▽￣)ノ',
  '(๑•̀ㅂ•́)و✧', '( ´ ▽ ` )ﾉ', '╰(*°▽°*)╯', '(っ˘ω˘ς )',
  '(・ω< )★', '(╥﹏╥)', '╮(╯▽╰)╭', '(°ー°〃)',
]

const api = useBlogApi()
const route = useRoute()
const { session, isAuthenticated, isAdmin, fetchSession, loginHref } = useBlogSession()
const { siteBundle } = usePublicSiteData()

const normalizedTargetId = computed(() =>
  props.targetType === 'COMMENT_TARGET_TYPE_LINKS' ? 'links' : (props.targetId || ''),
)

const allowAnonymous = computed(() =>
  siteBundle.value?.site?.allowAnonymousComment !== false,
)

const currentUserId = computed(() => session.value?.user?.userId || '')
const currentDisplayName = computed(() =>
  session.value?.profile?.effectiveAuthor?.displayName
  || session.value?.user?.profile?.nickname
  || session.value?.user?.profile?.name
  || '已登录用户',
)
const currentAvatarUri = computed(() =>
  session.value?.profile?.effectiveAuthor?.avatarUri
  || session.value?.user?.profile?.picture
  || '',
)

const canModerateTarget = computed(() => {
  if (!isAuthenticated.value) return false
  if (isAdmin.value) return true
  return Boolean(
    props.targetType === 'COMMENT_TARGET_TYPE_POST'
    && props.postOwnerId
    && currentUserId.value === props.postOwnerId,
  )
})

const listKey = computed(() => `blog:comments:${props.targetType}:${normalizedTargetId.value}`)
const listQuery = useAsyncData(
  listKey,
  async () => {
    if (!normalizedTargetId.value) {
      return { comments: [] as Comment[], nextPageToken: '', totalCount: '0' }
    }
    try {
      return await api.comment.ListPublicComments({
        targetType: props.targetType,
        targetId: normalizedTargetId.value,
        pageSize: 20,
      })
    } catch {
      return { comments: [] as Comment[], nextPageToken: '', totalCount: '0' }
    }
  },
  { watch: [normalizedTargetId] },
)

const threads = ref<Comment[]>([])
const nextPageToken = ref('')
const totalCount = ref(0)
const loadingMore = ref(false)

watch(
  () => listQuery.data.value,
  (val) => {
    threads.value = val?.comments ? [...val.comments] : []
    nextPageToken.value = val?.nextPageToken || ''
    totalCount.value = Number(val?.totalCount || 0)
  },
  { immediate: true },
)

const guestForm = reactive({
  name: '',
  email: '',
  website: '',
  honeypot: '',
})

const mainDraft = ref('')
const mainPreview = ref(false)
const replyTarget = ref<{ commentId: string; displayName: string; rootId: string } | null>(null)
const replyDraft = ref('')
const replyPreview = ref(false)

const owoOpenTarget = ref<'main' | 'reply' | null>(null)
const owoTab = ref<'emoji' | 'kaomoji'>('emoji')

const submitting = ref(false)
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)
const expandedRoots = reactive<Record<string, boolean>>({})
const highlightedId = ref('')

// External link guard state (replicates blog-v3 Comment.vue link confirmation bar)
const pendingExternalUrl = ref('')
const linkGuardEditableUrl = ref('')

const mainTextareaRef = ref<HTMLTextAreaElement | null>(null)
const replyTextareaRef = ref<HTMLTextAreaElement | null>(null)
const commentStreamRef = ref<HTMLElement | null>(null)

function bindReplyTextarea(el: unknown) {
  if (el instanceof HTMLTextAreaElement) {
    replyTextareaRef.value = el
  }
}

function loadSavedGuestInfo() {
  if (!import.meta.client) return
  try {
    const raw = localStorage.getItem(GUEST_STORAGE_KEY)
    if (!raw) return
    const parsed = JSON.parse(raw) as { name?: string; email?: string; website?: string }
    guestForm.name = parsed.name || ''
    guestForm.email = parsed.email || ''
    guestForm.website = parsed.website || ''
  } catch {
    // Ignore malformed localStorage entries
  }
}

function saveGuestInfo() {
  if (!import.meta.client) return
  try {
    localStorage.setItem(GUEST_STORAGE_KEY, JSON.stringify({
      name: guestForm.name.trim(),
      email: guestForm.email.trim(),
      website: guestForm.website.trim(),
    }))
  } catch {
    // Ignore storage quota errors
  }
}

function focusHashComment() {
  if (!import.meta.client) return
  const hash = window.location.hash || ''
  if (!hash.startsWith('#comment-')) return
  const targetCommentId = hash.slice('#comment-'.length)
  if (!targetCommentId) return

  for (const root of threads.value) {
    if (root.replies?.some(r => r.commentId === targetCommentId)) {
      if (root.commentId) {
        expandedRoots[root.commentId] = true
      }
      break
    }
  }

  highlightedId.value = targetCommentId
  nextTick(() => {
    const el = document.getElementById(`comment-${targetCommentId}`)
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  })
}

onMounted(async () => {
  loadSavedGuestInfo()
  await fetchSession()
  focusHashComment()
})

watch(() => route.hash, () => {
  focusHashComment()
})

function badgeMeta(badge?: CommentAuthorBadge): { label: string; cls: string } | null {
  switch (badge) {
    case 'COMMENT_AUTHOR_BADGE_ADMIN':
      return { label: '站长', cls: 'is-admin' }
    case 'COMMENT_AUTHOR_BADGE_AUTHOR':
      return { label: '作者', cls: 'is-author' }
    case 'COMMENT_AUTHOR_BADGE_GUEST':
      return { label: '访客', cls: 'is-guest' }
    default:
      return null
  }
}

function canDeleteComment(item: Comment): boolean {
  if (!isAuthenticated.value || !item.commentId) return false
  if (canModerateTarget.value) return true
  return Boolean(!item.deleted && item.ownerUserId && item.ownerUserId === currentUserId.value)
}

function canPinComment(item: Comment): boolean {
  return Boolean(canModerateTarget.value && !item.deleted && !item.rootId && item.commentId)
}

function visibleReplies(root: Comment): Comment[] {
  const all = root.replies ?? []
  if (all.length <= 3 || (root.commentId && expandedRoots[root.commentId])) {
    return all
  }
  return all.slice(0, 3)
}

function insertAtCursor(target: 'main' | 'reply', token: string) {
  const isReply = target === 'reply'
  const textarea = isReply ? replyTextareaRef.value : mainTextareaRef.value
  const currentVal = isReply ? replyDraft.value : mainDraft.value
  if (!textarea) {
    if (isReply) replyDraft.value += token
    else mainDraft.value += token
    owoOpenTarget.value = null
    return
  }
  const start = textarea.selectionStart ?? currentVal.length
  const end = textarea.selectionEnd ?? currentVal.length
  const nextVal = currentVal.slice(0, start) + token + currentVal.slice(end)
  if (isReply) replyDraft.value = nextVal
  else mainDraft.value = nextVal
  owoOpenTarget.value = null
  nextTick(() => {
    textarea.focus()
    const cursor = start + token.length
    textarea.setSelectionRange(cursor, cursor)
  })
}

function startReply(item: Comment, rootCommentId: string) {
  if (!item.commentId || item.deleted) return
  replyTarget.value = {
    commentId: item.commentId,
    displayName: item.displayName || '匿名访客',
    rootId: rootCommentId,
  }
  replyDraft.value = ''
  replyPreview.value = false
  owoOpenTarget.value = null
  nextTick(() => {
    replyTextareaRef.value?.focus()
  })
}

function cancelReply() {
  replyTarget.value = null
  replyDraft.value = ''
  replyPreview.value = false
  owoOpenTarget.value = null
  replyTextareaRef.value = null
}

async function reloadFirstPage() {
  if (!normalizedTargetId.value) return
  const res = await api.comment.ListPublicComments({
    targetType: props.targetType,
    targetId: normalizedTargetId.value,
    pageSize: 20,
  })
  threads.value = res.comments ?? []
  nextPageToken.value = res.nextPageToken || ''
  totalCount.value = Number(res.totalCount || 0)
}

async function loadMoreComments() {
  if (!nextPageToken.value || loadingMore.value || !normalizedTargetId.value) return
  loadingMore.value = true
  try {
    const res = await api.comment.ListPublicComments({
      targetType: props.targetType,
      targetId: normalizedTargetId.value,
      pageSize: 20,
      pageToken: nextPageToken.value,
    })
    threads.value.push(...(res.comments ?? []))
    nextPageToken.value = res.nextPageToken || ''
    totalCount.value = Number(res.totalCount || totalCount.value)
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    loadingMore.value = false
  }
}

async function submit(mode: 'main' | 'reply') {
  const content = (mode === 'reply' ? replyDraft.value : mainDraft.value).trim()
  if (!content) {
    feedback.value = { type: 'error', text: '请输入评论内容。' }
    return
  }
  if (!isAuthenticated.value) {
    if (!allowAnonymous.value) {
      feedback.value = { type: 'error', text: '当前站点仅开放登录用户发表评论。' }
      return
    }
    if (!guestForm.name.trim()) {
      feedback.value = { type: 'error', text: '请填写您的昵称（或点击右上角 OIDC 登录）。' }
      return
    }
  }

  const parentId = mode === 'reply' ? (replyTarget.value?.commentId || '') : ''
  const expandRootId = mode === 'reply' ? (replyTarget.value?.rootId || '') : ''

  submitting.value = true
  feedback.value = null
  try {
    let created: Comment
    if (isAuthenticated.value) {
      created = await api.comment.SubmitComment({
        targetType: props.targetType,
        targetId: normalizedTargetId.value,
        parentId,
        contentMarkdown: content,
      })
    } else {
      saveGuestInfo()
      created = await api.comment.SubmitAnonymousComment({
        targetType: props.targetType,
        targetId: normalizedTargetId.value,
        parentId,
        guestName: guestForm.name.trim(),
        guestEmail: guestForm.email.trim(),
        guestWebsite: guestForm.website.trim(),
        contentMarkdown: content,
        honeypot: guestForm.honeypot,
      })
    }

    if (mode === 'reply') {
      cancelReply()
      if (expandRootId) {
        expandedRoots[expandRootId] = true
      }
    } else {
      mainDraft.value = ''
      mainPreview.value = false
    }

    await reloadFirstPage()
    if (created.commentId) {
      highlightedId.value = created.commentId
    }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    submitting.value = false
  }
}

function onEditorKeydown(e: KeyboardEvent, mode: 'main' | 'reply') {
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
    e.preventDefault()
    submit(mode)
  }
}

async function togglePin(item: Comment) {
  if (!item.commentId) return
  try {
    await api.comment.SetCommentPinned({
      name: item.name || CommentName.format({ comment: item.commentId }),
      pinned: !item.pinned,
    })
    await reloadFirstPage()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function removeComment(item: Comment) {
  if (!item.commentId) return
  if (import.meta.client && !window.confirm('确认删除这条评论吗？')) return
  try {
    await api.comment.DeleteComment({
      name: item.name || CommentName.format({ comment: item.commentId }),
    })
    await reloadFirstPage()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

function openExternalLinkGuard(url: string) {
  pendingExternalUrl.value = url
  linkGuardEditableUrl.value = url
}

function handleStreamClick(e: MouseEvent) {
  if (!(e.target instanceof Element)) return
  const anchor = e.target.closest('a[href]')
  if (!(anchor instanceof HTMLAnchorElement)) return
  const rawHref = anchor.getAttribute('href') || ''
  if (!rawHref.startsWith('http://') && !rawHref.startsWith('https://')) return
  try {
    const parsed = new URL(rawHref)
    if (import.meta.client && parsed.origin === window.location.origin) return
    e.preventDefault()
    openExternalLinkGuard(parsed.href)
  } catch {
    // Ignore malformed links
  }
}

function confirmExternalVisit() {
  const target = linkGuardEditableUrl.value.trim()
  if (!target) return
  if (import.meta.client) {
    window.open(target, '_blank', 'noopener,noreferrer')
  }
  pendingExternalUrl.value = ''
}

function avatarInitial(name?: string): string {
  const trimmed = (name || '?').trim()
  return (trimmed[0] || '?').toUpperCase()
}
</script>

<template>
  <section id="comments" class="z-comment">
    <div class="comment-section-head">
      <h3 class="text-creative">
        <span>评论区</span>
        <span v-if="totalCount > 0" class="comment-total">{{ totalCount }}</span>
      </h3>

      <a
        v-if="!isAuthenticated"
        :href="loginHref(`${route.path}#comments`)"
        class="btn btn-ghost btn-sm"
      >
        <BlogIcon name="tabler:user-check" />
        <span>OIDC 登录（免填资料）</span>
      </a>
    </div>

    <div v-if="feedback" class="comment-feedback" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <!-- Top-level composer -->
    <div v-if="isAuthenticated || allowAnonymous" class="comment-composer card">
      <div v-if="isAuthenticated" class="composer-identity">
        <img v-if="currentAvatarUri" :src="currentAvatarUri" :alt="currentDisplayName" class="tk-avatar">
        <span v-else class="tk-avatar tk-avatar-fallback">{{ avatarInitial(currentDisplayName) }}</span>
        <div class="identity-meta">
          <span class="tk-nick">{{ currentDisplayName }}</span>
          <span class="identity-sub">已通过 OIDC 认证</span>
        </div>
        <NuxtLink to="/studio/profile" class="identity-edit-link">修改笔名/头像</NuxtLink>
      </div>

      <div v-else class="guest-fields-grid">
        <input
          v-model="guestForm.name"
          type="text"
          maxlength="40"
          class="field-input guest-input"
          placeholder="昵称 *"
          required
        >
        <input
          v-model="guestForm.email"
          type="email"
          maxlength="160"
          class="field-input guest-input"
          placeholder="邮箱（选填，用于头像，绝不公开）"
        >
        <input
          v-model="guestForm.website"
          type="url"
          maxlength="255"
          class="field-input guest-input"
          placeholder="个人网站（选填 https://）"
        >
        <input
          v-model="guestForm.honeypot"
          type="text"
          tabindex="-1"
          autocomplete="off"
          aria-hidden="true"
          class="honeypot-field"
        >
      </div>

      <div v-if="!mainPreview" class="composer-input-wrap">
        <textarea
          ref="mainTextareaRef"
          v-model="mainDraft"
          rows="4"
          maxlength="4000"
          class="tk-input field-textarea"
          placeholder="写下你的想法…（支持 Markdown 语法，Ctrl/Cmd + Enter 快捷发送）"
          @keydown="onEditorKeydown($event, 'main')"
        />
      </div>
      <div v-else class="tk-preview-container">
        <BlogMarkdown v-if="mainDraft.trim()" :content="mainDraft" />
        <p v-else class="text-muted" style="font-size: 0.85rem;">暂无可预览内容</p>
      </div>

      <div class="composer-toolbar">
        <div class="toolbar-left">
          <div class="owo-anchor">
            <button
              type="button"
              class="btn btn-ghost btn-sm"
              @click="owoOpenTarget = owoOpenTarget === 'main' ? null : 'main'"
            >
              <BlogIcon name="tabler:mood-smile" />
              <span>表情</span>
            </button>

            <div v-if="owoOpenTarget === 'main'" class="owo-popover card">
              <div class="owo-tabs">
                <button type="button" :class="{ active: owoTab === 'emoji' }" @click="owoTab = 'emoji'">Emoji</button>
                <button type="button" :class="{ active: owoTab === 'kaomoji' }" @click="owoTab = 'kaomoji'">颜文字</button>
              </div>
              <div v-if="owoTab === 'emoji'" class="owo-grid is-emoji">
                <button
                  v-for="emo in EMOJI_PRESETS"
                  :key="emo"
                  type="button"
                  class="owo-item"
                  @click="insertAtCursor('main', emo)"
                >
                  {{ emo }}
                </button>
              </div>
              <div v-else class="owo-grid is-kaomoji">
                <button
                  v-for="km in KAOMOJI_PRESETS"
                  :key="km"
                  type="button"
                  class="owo-item"
                  @click="insertAtCursor('main', ` ${km} `)"
                >
                  {{ km }}
                </button>
              </div>
            </div>
          </div>

          <button type="button" class="btn btn-ghost btn-sm" @click="mainPreview = !mainPreview">
            <BlogIcon :name="mainPreview ? 'tabler:edit' : 'tabler:eye'" />
            <span>{{ mainPreview ? '返回编辑' : '预览' }}</span>
          </button>
        </div>

        <button type="button" class="btn btn-primary btn-sm" :disabled="submitting" @click="submit('main')">
          <BlogIcon name="tabler:send" />
          <span>{{ submitting && !replyTarget ? '发送中…' : '发表评论' }}</span>
        </button>
      </div>
    </div>

    <div v-else class="comment-login-gate card">
      <p class="text-muted">当前站点仅开放已登录读者发表评论。</p>
      <a :href="loginHref(`${route.path}#comments`)" class="btn btn-primary btn-sm">
        <BlogIcon name="tabler:login" />
        <span>通过 OIDC 登录参与评论</span>
      </a>
    </div>

    <!-- External link confirmation bar (replicates blog-v3 Comment.vue link guard) -->
    <div v-if="pendingExternalUrl" class="link-guard-bar card">
      <div class="link-guard-label">
        <BlogIcon name="tabler:external-link" />
        <span>即将离开本站访问外部链接，请核对目标地址：</span>
      </div>
      <div class="popover-confirm">
        <input v-model="linkGuardEditableUrl" type="url" class="field-input link-guard-input">
        <button
          v-if="linkGuardEditableUrl !== pendingExternalUrl"
          type="button"
          class="btn btn-ghost btn-sm"
          title="恢复原始地址"
          @click="linkGuardEditableUrl = pendingExternalUrl"
        >
          <BlogIcon name="tabler:arrow-back-up" />
        </button>
        <button type="button" class="btn btn-primary btn-sm" @click="confirmExternalVisit">访问</button>
        <button type="button" class="btn btn-ghost btn-sm" @click="pendingExternalUrl = ''">取消</button>
      </div>
    </div>

    <!-- Comment threads -->
    <div ref="commentStreamRef" class="comment-stream" @click="handleStreamClick">
      <div v-if="!threads.length" class="empty-comments">
        <BlogIcon name="tabler:message-2-code" class="empty-icon" />
        <p>来做第一个留言的人吧～</p>
      </div>

      <article
        v-for="root in threads"
        :id="`comment-${root.commentId}`"
        :key="root.commentId"
        class="comment-thread"
        :class="{ 'is-highlighted': highlightedId === root.commentId }"
      >
        <div class="comment-row">
          <img
            v-if="!root.deleted && root.avatarUri"
            :src="root.avatarUri"
            :alt="root.displayName"
            class="tk-avatar"
            loading="lazy"
          >
          <span v-else class="tk-avatar tk-avatar-fallback">
            {{ root.deleted ? '×' : avatarInitial(root.displayName) }}
          </span>

          <div class="comment-main">
            <div class="comment-meta-bar">
              <div class="comment-author-line">
                <NuxtLink
                  v-if="!root.deleted && root.authorSlug"
                  :to="`/authors/${root.authorSlug}`"
                  class="tk-nick"
                >
                  {{ root.displayName }}
                </NuxtLink>
                <a
                  v-else-if="!root.deleted && root.websiteUri"
                  :href="root.websiteUri"
                  target="_blank"
                  rel="noopener noreferrer nofollow"
                  class="tk-nick is-link"
                >
                  {{ root.displayName }}
                </a>
                <span v-else class="tk-nick" :class="{ 'is-deleted-name': root.deleted }">
                  {{ root.deleted ? '已删除' : root.displayName }}
                </span>

                <span
                  v-if="!root.deleted && badgeMeta(root.authorBadge)"
                  class="comment-badge"
                  :class="badgeMeta(root.authorBadge)?.cls"
                >
                  {{ badgeMeta(root.authorBadge)?.label }}
                </span>

                <span v-if="root.pinned && !root.deleted" class="comment-badge is-pinned">
                  置顶
                </span>

                <time
                  class="tk-time"
                  :datetime="root.createTime"
                  :title="formatDate(root.createTime, true)"
                >
                  {{ formatRelativeTime(root.createTime) }}
                </time>
              </div>

              <div class="comment-actions">
                <button
                  v-if="!root.deleted && (isAuthenticated || allowAnonymous)"
                  type="button"
                  class="action-link"
                  @click="startReply(root, root.commentId || '')"
                >
                  回复
                </button>
                <button
                  v-if="canPinComment(root)"
                  type="button"
                  class="action-link"
                  @click="togglePin(root)"
                >
                  {{ root.pinned ? '取消置顶' : '置顶' }}
                </button>
                <button
                  v-if="canDeleteComment(root)"
                  type="button"
                  class="action-link is-danger"
                  @click="removeComment(root)"
                >
                  删除
                </button>
              </div>
            </div>

            <p v-if="root.deleted" class="tombstone-placeholder">该评论已删除</p>
            <div v-else class="tk-content">
              <BlogMarkdown :content="root.contentMarkdown" />
            </div>

            <!-- Inline reply box when replying directly to root -->
            <div v-if="replyTarget?.commentId === root.commentId" class="inline-reply-box card">
              <div class="inline-reply-header">
                <span>正在回复 <strong>@{{ replyTarget?.displayName }}</strong></span>
                <button type="button" class="action-link" @click="cancelReply">取消回复</button>
              </div>

              <div v-if="!isAuthenticated" class="guest-fields-grid" style="margin-bottom: 0.55rem;">
                <input v-model="guestForm.name" type="text" maxlength="40" class="field-input guest-input" placeholder="昵称 *">
                <input v-model="guestForm.email" type="email" maxlength="160" class="field-input guest-input" placeholder="邮箱（选填）">
                <input v-model="guestForm.website" type="url" maxlength="255" class="field-input guest-input" placeholder="个人网站（选填）">
              </div>

              <textarea
                v-if="!replyPreview"
                :ref="bindReplyTextarea"
                v-model="replyDraft"
                rows="3"
                maxlength="4000"
                class="tk-input field-textarea"
                :placeholder="`回复 @${replyTarget?.displayName}…`"
                @keydown="onEditorKeydown($event, 'reply')"
              />
              <div v-else class="tk-preview-container">
                <BlogMarkdown v-if="replyDraft.trim()" :content="replyDraft" />
                <p v-else class="text-muted" style="font-size: 0.85rem;">暂无可预览内容</p>
              </div>

              <div class="composer-toolbar">
                <div class="toolbar-left">
                  <div class="owo-anchor">
                    <button
                      type="button"
                      class="btn btn-ghost btn-sm"
                      @click="owoOpenTarget = owoOpenTarget === 'reply' ? null : 'reply'"
                    >
                      <BlogIcon name="tabler:mood-smile" />
                      <span>表情</span>
                    </button>
                    <div v-if="owoOpenTarget === 'reply'" class="owo-popover card">
                      <div class="owo-grid is-emoji">
                        <button
                          v-for="emo in EMOJI_PRESETS"
                          :key="emo"
                          type="button"
                          class="owo-item"
                          @click="insertAtCursor('reply', emo)"
                        >
                          {{ emo }}
                        </button>
                      </div>
                    </div>
                  </div>
                  <button type="button" class="btn btn-ghost btn-sm" @click="replyPreview = !replyPreview">
                    <span>{{ replyPreview ? '返回编辑' : '预览' }}</span>
                  </button>
                </div>
                <button type="button" class="btn btn-primary btn-sm" :disabled="submitting" @click="submit('reply')">
                  <span>{{ submitting ? '发送中…' : '发送回复' }}</span>
                </button>
              </div>
            </div>

            <!-- 2nd-level flattened replies -->
            <div
              v-if="root.replies?.length"
              class="tk-replies"
              :class="{ 'tk-replies-collapsed': root.replies.length > 3 && !(root.commentId && expandedRoots[root.commentId]) }"
            >
              <div
                v-for="rep in visibleReplies(root)"
                :id="`comment-${rep.commentId}`"
                :key="rep.commentId"
                class="comment-row is-reply"
                :class="{ 'is-highlighted': highlightedId === rep.commentId }"
              >
                <img
                  v-if="rep.avatarUri"
                  :src="rep.avatarUri"
                  :alt="rep.displayName"
                  class="tk-avatar is-sm"
                  loading="lazy"
                >
                <span v-else class="tk-avatar tk-avatar-fallback is-sm">
                  {{ avatarInitial(rep.displayName) }}
                </span>

                <div class="comment-main">
                  <div class="comment-meta-bar">
                    <div class="comment-author-line">
                      <NuxtLink
                        v-if="rep.authorSlug"
                        :to="`/authors/${rep.authorSlug}`"
                        class="tk-nick"
                      >
                        {{ rep.displayName }}
                      </NuxtLink>
                      <a
                        v-else-if="rep.websiteUri"
                        :href="rep.websiteUri"
                        target="_blank"
                        rel="noopener noreferrer nofollow"
                        class="tk-nick is-link"
                      >
                        {{ rep.displayName }}
                      </a>
                      <span v-else class="tk-nick">{{ rep.displayName }}</span>

                      <span
                        v-if="badgeMeta(rep.authorBadge)"
                        class="comment-badge"
                        :class="badgeMeta(rep.authorBadge)?.cls"
                      >
                        {{ badgeMeta(rep.authorBadge)?.label }}
                      </span>

                      <span v-if="rep.replyToName" class="reply-to-chip">
                        回复 <strong>@{{ rep.replyToName }}</strong>
                      </span>

                      <time
                        class="tk-time"
                        :datetime="rep.createTime"
                        :title="formatDate(rep.createTime, true)"
                      >
                        {{ formatRelativeTime(rep.createTime) }}
                      </time>
                    </div>

                    <div class="comment-actions">
                      <button
                        v-if="isAuthenticated || allowAnonymous"
                        type="button"
                        class="action-link"
                        @click="startReply(rep, root.commentId || '')"
                      >
                        回复
                      </button>
                      <button
                        v-if="canDeleteComment(rep)"
                        type="button"
                        class="action-link is-danger"
                        @click="removeComment(rep)"
                      >
                        删除
                      </button>
                    </div>
                  </div>

                  <div class="tk-content">
                    <BlogMarkdown :content="rep.contentMarkdown" />
                  </div>

                  <div v-if="replyTarget?.commentId === rep.commentId" class="inline-reply-box card">
                    <div class="inline-reply-header">
                      <span>正在回复 <strong>@{{ replyTarget?.displayName }}</strong></span>
                      <button type="button" class="action-link" @click="cancelReply">取消回复</button>
                    </div>

                    <div v-if="!isAuthenticated" class="guest-fields-grid" style="margin-bottom: 0.55rem;">
                      <input v-model="guestForm.name" type="text" maxlength="40" class="field-input guest-input" placeholder="昵称 *">
                      <input v-model="guestForm.email" type="email" maxlength="160" class="field-input guest-input" placeholder="邮箱（选填）">
                      <input v-model="guestForm.website" type="url" maxlength="255" class="field-input guest-input" placeholder="个人网站（选填）">
                    </div>

                    <textarea
                      v-if="!replyPreview"
                      :ref="bindReplyTextarea"
                      v-model="replyDraft"
                      rows="3"
                      maxlength="4000"
                      class="tk-input field-textarea"
                      :placeholder="`回复 @${replyTarget?.displayName}…`"
                      @keydown="onEditorKeydown($event, 'reply')"
                    />
                    <div v-else class="tk-preview-container">
                      <BlogMarkdown v-if="replyDraft.trim()" :content="replyDraft" />
                      <p v-else class="text-muted" style="font-size: 0.85rem;">暂无可预览内容</p>
                    </div>

                    <div class="composer-toolbar">
                      <button type="button" class="btn btn-ghost btn-sm" @click="replyPreview = !replyPreview">
                        <span>{{ replyPreview ? '返回编辑' : '预览' }}</span>
                      </button>
                      <button type="button" class="btn btn-primary btn-sm" :disabled="submitting" @click="submit('reply')">
                        <span>{{ submitting ? '发送中…' : '发送回复' }}</span>
                      </button>
                    </div>
                  </div>
                </div>
              </div>

              <button
                v-if="root.replies.length > 3 && root.commentId && !expandedRoots[root.commentId]"
                type="button"
                class="tk-expand"
                @click="expandedRoots[root.commentId] = true"
              >
                展开全部 {{ root.replies.length }} 条回复
              </button>
            </div>
          </div>
        </div>
      </article>

      <div v-if="nextPageToken" class="load-more-wrap">
        <button type="button" class="btn btn-sm" :disabled="loadingMore" @click="loadMoreComments">
          {{ loadingMore ? '加载中…' : '加载更多评论' }}
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.z-comment {
  margin: 2.75rem 1rem 2rem;
}

.comment-section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.65rem;
  margin-bottom: 1rem;
}

.comment-section-head > h3 {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 1.25rem;
  color: var(--c-text);
}

.comment-total {
  padding: 0.08rem 0.5rem;
  border-radius: 999px;
  background-color: var(--c-bg-soft);
  font-family: var(--font-basic);
  font-size: 0.8rem;
  font-variant-numeric: tabular-nums;
  color: var(--c-text-2);
}

.comment-feedback {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.85rem;
  padding: 0.55rem 0.85rem;
  border: 1px solid var(--c-border);
  border-radius: 0.6rem;
  background-color: var(--c-bg-2);
  font-size: 0.85rem;
}

.comment-feedback.is-error {
  border-color: color-mix(in srgb, #ef4444 45%, var(--c-border));
  color: #dc2626;
}

.comment-composer {
  display: grid;
  gap: 0.7rem;
  padding: 0.95rem 1rem;
}

.composer-identity {
  display: flex;
  align-items: center;
  gap: 0.65rem;
}

.identity-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.45rem;
  flex: 1;
}

.identity-sub {
  font-size: 0.75rem;
  color: var(--c-text-3);
}

.identity-edit-link {
  font-size: 0.78rem;
  color: var(--c-primary);
}

.guest-fields-grid {
  position: relative;
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0.5rem;
}

@media (max-width: 720px) {
  .guest-fields-grid {
    grid-template-columns: 1fr;
  }
}

.guest-input {
  font-size: 0.84rem;
  padding: 0.42rem 0.65rem;
}

.honeypot-field {
  position: absolute;
  left: -9999px;
  width: 1px;
  height: 1px;
  opacity: 0;
  pointer-events: none;
}

.tk-input {
  width: 100%;
  font-family: var(--font-monospace);
  font-size: 0.88rem;
  line-height: 1.55;
  resize: vertical;
}

.tk-preview-container {
  min-height: 5rem;
  padding: 0.65rem 0.85rem;
  border: 1px dashed var(--c-border);
  border-radius: 0.55rem;
  background-color: var(--c-bg-1);
}

.composer-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.toolbar-left {
  display: flex;
  align-items: center;
  gap: 0.35rem;
}

.owo-anchor {
  position: relative;
}

.owo-popover {
  position: absolute;
  bottom: calc(100% + 0.4rem);
  inset-inline-start: 0;
  width: 18rem;
  max-width: 82vw;
  padding: 0.6rem;
  z-index: 30;
}

.owo-tabs {
  display: flex;
  gap: 0.35rem;
  margin-bottom: 0.45rem;
  padding-bottom: 0.35rem;
  border-bottom: 1px solid var(--c-border);
}

.owo-tabs > button {
  padding: 0.18rem 0.55rem;
  border-radius: 0.35rem;
  font-size: 0.76rem;
  color: var(--c-text-2);
}

.owo-tabs > button.active {
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.owo-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem;
  max-height: 10rem;
  overflow-y: auto;
}

.owo-item {
  padding: 0.28rem 0.42rem;
  border-radius: 0.35rem;
  font-size: 0.92rem;
  transition: background-color 0.14s;
}

.owo-grid.is-kaomoji .owo-item {
  font-size: 0.78rem;
}

.owo-item:hover {
  background-color: var(--c-bg-soft);
}

.comment-login-gate {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 1rem 1.2rem;
}

.link-guard-bar {
  display: grid;
  gap: 0.45rem;
  margin-top: 0.85rem;
  padding: 0.75rem 0.95rem;
  border-color: var(--c-primary);
}

.link-guard-label {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.8rem;
  color: var(--c-text-2);
}

.popover-confirm {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}

.link-guard-input {
  flex: 1;
  min-width: 180px;
  font-family: var(--font-monospace);
  font-size: 0.82rem;
}

.comment-stream {
  display: grid;
  gap: 1.15rem;
  margin-top: 1.4rem;
}

.empty-comments {
  display: grid;
  justify-items: center;
  gap: 0.35rem;
  padding: 2.2rem 1rem;
  color: var(--c-text-3);
  font-size: 0.88rem;
}

.empty-icon {
  font-size: 1.8rem;
  opacity: 0.65;
}

.comment-thread {
  padding: 0.75rem;
  border-radius: 0.75rem;
  transition: background-color 0.25s;
}

.comment-thread.is-highlighted,
.comment-row.is-highlighted {
  background-color: var(--c-primary-soft);
}

.comment-row {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
}

.comment-row.is-reply {
  padding: 0.55rem 0.45rem;
  border-radius: 0.55rem;
}

.tk-avatar {
  flex-shrink: 0;
  width: 2.35rem;
  height: 2.35rem;
  border-radius: 50%;
  object-fit: cover;
  background-color: var(--c-bg-soft);
}

@supports (corner-shape: squircle) {
  .tk-avatar {
    corner-shape: superellipse(1.2);
  }
}

.tk-avatar.is-sm {
  width: 1.85rem;
  height: 1.85rem;
  font-size: 0.78rem;
}

.tk-avatar-fallback {
  display: grid;
  place-items: center;
  font-family: var(--font-creative);
  font-size: 0.92rem;
  font-weight: 700;
  color: var(--c-primary);
}

.comment-main {
  flex: 1;
  min-width: 0;
}

.comment-meta-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.35rem 0.75rem;
}

.comment-author-line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.42rem;
}

.tk-nick {
  font-family: var(--font-creative);
  font-size: 0.94rem;
  font-weight: 650;
  color: var(--c-text);
}

.tk-nick.is-link:hover,
a.tk-nick:hover {
  color: var(--c-primary);
}

.tk-nick.is-deleted-name {
  color: var(--c-text-3);
}

.comment-badge {
  padding: 0.06rem 0.42rem;
  border-radius: 0.35rem;
  font-size: 0.7rem;
  font-weight: 600;
}

.comment-badge.is-admin {
  background-color: var(--c-primary-soft);
  color: var(--c-primary);
}

.comment-badge.is-author {
  background-color: color-mix(in srgb, var(--c-accent) 16%, transparent);
  color: var(--c-accent);
}

.comment-badge.is-guest {
  background-color: var(--c-bg-soft);
  color: var(--c-text-3);
}

.comment-badge.is-pinned {
  border: 1px solid var(--c-primary);
  color: var(--c-primary);
}

.reply-to-chip {
  font-size: 0.78rem;
  color: var(--c-text-3);
}

.reply-to-chip > strong {
  font-weight: 600;
  color: var(--c-primary);
}

.tk-time {
  font-size: 0.76rem;
  color: var(--c-text-3);
}

.comment-actions {
  display: flex;
  align-items: center;
  gap: 0.55rem;
}

.action-link {
  font-size: 0.76rem;
  color: var(--c-text-3);
  transition: color 0.15s;
}

.action-link:hover {
  color: var(--c-primary);
}

.action-link.is-danger:hover {
  color: #dc2626;
}

.tombstone-placeholder {
  margin: 0.35rem 0;
  font-size: 0.86rem;
  font-style: italic;
  color: var(--c-text-3);
}

.tk-content {
  margin-top: 0.25rem;
  font-size: 0.92rem;
}

.tk-content :deep(.article) {
  padding: 0;
  margin: 0;
  font-size: 0.92rem;
}

.tk-content :deep(p) {
  margin: 0.25em 0;
}

.tk-content :deep(pre) {
  overflow: auto;
  border-radius: 0.5em;
  font-size: 0.84em;
}

.tk-content :deep(blockquote) {
  margin: 0.45em 0;
  padding: 0.2em 0.6em;
  border-inline-start: 4px solid var(--c-border);
  border-radius: 4px;
  background-color: var(--c-bg-2);
  font-size: 0.9em;
}

.inline-reply-box {
  display: grid;
  gap: 0.55rem;
  margin-top: 0.65rem;
  padding: 0.75rem;
}

.inline-reply-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 0.8rem;
  color: var(--c-text-2);
}

.tk-replies {
  display: grid;
  gap: 0.35rem;
  margin-top: 0.6rem;
  padding-inline-start: 0.65rem;
  border-inline-start: 2px solid var(--c-border);
}

.tk-expand {
  justify-self: start;
  margin-top: 0.25rem;
  padding: 0.25rem 0.65rem;
  border-radius: 0.45rem;
  background-color: var(--c-bg-soft);
  font-size: 0.78rem;
  color: var(--c-primary);
  transition: opacity 0.15s;
}

.tk-expand:hover {
  opacity: 0.85;
}

.load-more-wrap {
  display: flex;
  justify-content: center;
  margin-top: 0.5rem;
}
</style>
