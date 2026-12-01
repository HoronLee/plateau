<script setup lang="ts">
import type { SearchPostHit } from '@plateau/api/plateau/blog/post/v1'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { formatDate, sanitizeHighlightHtml } from '~/utils/format'

const api = useBlogApi()
const { searchOpen, closeSearch } = useBlogLayoutState()

const query = ref('')
const hits = ref<SearchPostHit[]>([])
const loading = ref(false)
const errorMsg = ref('')

let timer: ReturnType<typeof setTimeout> | undefined

watch(query, (next) => {
  clearTimeout(timer)
  const trimmed = next.trim()
  if (!trimmed) {
    hits.value = []
    errorMsg.value = ''
    loading.value = false
    return
  }
  loading.value = true
  timer = setTimeout(async () => {
    try {
      const res = await api.post.SearchPublicPosts({ query: trimmed, limit: 15 })
      hits.value = res.hits ?? []
      errorMsg.value = ''
    } catch {
      errorMsg.value = '搜索服务暂时不可用，请稍后重试。'
    } finally {
      loading.value = false
    }
  }, 220)
})

onMounted(() => {
  const onKeydown = (ev: KeyboardEvent) => {
    if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === 'k') {
      ev.preventDefault()
      searchOpen.value = !searchOpen.value
    }
  }
  window.addEventListener('keydown', onKeydown)
  onBeforeUnmount(() => {
    window.removeEventListener('keydown', onKeydown)
  })
})

function handleSelect() {
  closeSearch()
}
</script>

<template>
  <DialogRoot v-model:open="searchOpen">
    <DialogPortal>
      <DialogOverlay class="reka-overlay" />
      <DialogContent class="reka-dialog search-dialog">
        <DialogTitle class="sr-only">搜索博客文章</DialogTitle>
        <DialogDescription class="sr-only">输入关键词实时搜索已发布文章标题、摘要与正文</DialogDescription>

        <div class="search-input-bar">
          <BlogIcon name="tabler:search" class="search-icon" />
          <input
            v-model="query"
            type="search"
            placeholder="输入关键词搜索文章标题、摘要或正文…"
            class="search-input"
            autofocus
          >
          <button type="button" class="btn btn-ghost btn-sm" @click="closeSearch">ESC</button>
        </div>

        <div class="search-body scrollcheck-y">
          <p v-if="loading" class="search-hint">正在检索…</p>
          <p v-else-if="errorMsg" class="search-hint is-error">{{ errorMsg }}</p>
          <p v-else-if="query.trim() && !hits.length" class="search-hint">未找到与「{{ query.trim() }}」相关的已发布文章</p>
          <p v-else-if="!query.trim()" class="search-hint">支持中文分词与代码片段检索，按 Enter 或点击条目跳转阅读</p>

          <ul v-if="hits.length" class="search-hit-list">
            <li v-for="hit in hits" :key="hit.postId || hit.slug">
              <NuxtLink
                :to="`/posts/${hit.slug}`"
                class="search-hit-item"
                @click="handleSelect"
              >
                <div
                  class="search-hit-title"
                  v-html="sanitizeHighlightHtml(hit.highlightedTitle || hit.title)"
                />
                <div
                  v-if="hit.snippet"
                  class="search-hit-snippet"
                  v-html="sanitizeHighlightHtml(hit.snippet)"
                />
                <div class="search-hit-meta">
                  <span v-if="hit.categoryName">{{ hit.categoryName }}</span>
                  <span v-if="hit.authorName">{{ hit.authorName }}</span>
                  <span v-if="hit.publishUnix">{{ formatDate(new Date(Number(hit.publishUnix) * 1000).toISOString()) }}</span>
                </div>
              </NuxtLink>
            </li>
          </ul>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}

.search-dialog {
  width: min(640px, calc(100vw - 1.5rem));
  padding: 0;
  overflow: hidden;
}

.search-input-bar {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  padding: 0.85rem 1rem;
  border-bottom: 1px solid var(--c-border);
}

.search-icon {
  font-size: 1.2rem;
  color: var(--c-primary);
}

.search-input {
  flex: 1;
  border: none;
  outline: none;
  background: transparent;
  font-size: 0.96rem;
}

.search-body {
  max-height: min(62vh, 460px);
  padding: 0.75rem;
}

.search-hint {
  padding: 1.5rem 0.5rem;
  text-align: center;
  font-size: 0.86rem;
  color: var(--c-text-3);
}

.search-hint.is-error {
  color: var(--c-error);
}

.search-hit-list {
  display: grid;
  gap: 0.45rem;
}

.search-hit-item {
  display: grid;
  gap: 0.28rem;
  padding: 0.7rem 0.85rem;
  border: 1px solid transparent;
  border-radius: 0.6rem;
  transition: all 0.16s;
}

.search-hit-item:hover {
  border-color: var(--c-primary-soft);
  background-color: var(--c-bg-2);
}

.search-hit-title {
  font-size: 0.95rem;
  font-weight: 600;
  color: var(--c-text);
}

.search-hit-snippet {
  font-size: 0.82rem;
  line-height: 1.5;
  color: var(--c-text-2);
}

.search-hit-meta {
  display: flex;
  gap: 0.75rem;
  font-size: 0.75rem;
  color: var(--c-text-3);
}
</style>
