<script setup lang="ts">
import type { Category } from '@plateau/api/plateau/blog/category/v1'
import { formatDate, formatNumber } from '~/utils/format'
import { resolveCategoryIcon } from '~/utils/icons'

const props = defineProps<{
  title?: string
  summary?: string
  coverUri?: string
  publishTime?: string
  updateTime?: string
  category?: Category
  wordCount?: number
  readingTimeMinutes?: number
  canonicalUrl?: string
  siteTitle?: string
}>()

const copied = ref(false)

const showUpdated = computed(() => {
  if (!props.publishTime || !props.updateTime) return false
  return formatDate(props.publishTime) !== formatDate(props.updateTime)
})

async function shareAsText() {
  if (!import.meta.client) return
  const head = `【${props.siteTitle || 'Plateau Blog'}】${props.title || ''}`
  const body = props.summary ? `\n\n${props.summary}` : ''
  const link = `\n\n${props.canonicalUrl || window.location.href}`
  await navigator.clipboard.writeText(`${head}${body}${link}`)
  copied.value = true
  setTimeout(() => {
    copied.value = false
  }, 1600)
}
</script>

<template>
  <header class="post-header" :class="{ 'has-cover': Boolean(coverUri) }">
    <img v-if="coverUri" :src="coverUri" :alt="title || ''" class="post-cover">

    <div class="post-nav">
      <div class="operations">
        <button type="button" class="share-btn" @click="shareAsText">
          <BlogIcon :name="copied ? 'tabler:check' : 'tabler:share'" />
          <span>{{ copied ? '已复制分享文本' : '文字分享' }}</span>
        </button>
      </div>

      <div class="post-info">
        <span v-if="publishTime" :title="`发布于 ${formatDate(publishTime, true)}`">
          <BlogIcon name="tabler:pencil-minus" />
          {{ formatDate(publishTime) }}
        </span>

        <span v-if="showUpdated" :title="`更新于 ${formatDate(updateTime, true)}`">
          <BlogIcon name="tabler:clock-edit" />
          {{ formatDate(updateTime) }}
        </span>

        <NuxtLink
          v-if="category?.slug"
          :to="`/categories/${category.slug}`"
          class="post-cat-link"
        >
          <BlogIcon :name="resolveCategoryIcon(category.displayName || category.slug)" />
          {{ category.displayName }}
        </NuxtLink>

        <span v-if="wordCount">
          <BlogIcon name="tabler:pilcrow" />
          {{ formatNumber(wordCount) }} 字 · {{ readingTimeMinutes || 1 }} 分钟
        </span>
      </div>
    </div>

    <h1 class="post-title text-creative">
      {{ title }}
    </h1>
  </header>
</template>

<style scoped>
.post-header {
  contain: paint;
  position: relative;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 1rem;
  margin: 0.5rem;
  border: 1px solid var(--c-border);
  border-radius: 1rem;
  background-color: var(--c-bg-2);
  color: var(--c-text);
}

@media (max-width: 768px) {
  .post-header {
    margin: 0;
    border-inline: none;
    border-radius: 0;
  }
}

.post-header:hover .operations,
.post-header:focus-within .operations {
  opacity: 1;
}

.post-header.has-cover {
  min-height: 16rem;
  max-height: 20rem;
  color: #fff;
}

.post-header.has-cover .post-info {
  filter: drop-shadow(0 1px 2px #000);
}

.post-header.has-cover .post-title {
  background-image: linear-gradient(transparent, rgb(0 0 0 / 22%), rgb(0 0 0 / 48%));
  text-shadow: var(--text-shadow-black);
}

.post-cover {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  filter: brightness(0.75);
}

.operations {
  position: absolute;
  opacity: 0;
  top: 0.75rem;
  inset-inline-end: 0.9rem;
  transition: opacity 0.2s;
  z-index: 2;
}

.share-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.32rem 0.7rem;
  border: 1px solid var(--c-border);
  border-radius: 0.5rem;
  background-color: var(--ld-bg-blur);
  backdrop-filter: blur(8px);
  font-size: 0.78rem;
  color: var(--c-text-1);
  transition: border-color 0.18s, color 0.18s;
}

.share-btn:hover {
  border-color: var(--c-primary);
  color: var(--c-primary);
}

.post-nav {
  position: relative;
  padding: 0.85em 1.1rem;
  font-size: 0.82em;
  z-index: 1;
}

.post-info {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5em clamp(1em, 3%, 1.5em);
}

.post-info > * {
  display: inline-flex;
  align-items: center;
  gap: 0.28em;
}

.post-cat-link:hover {
  text-decoration: underline;
}

.post-title {
  position: relative;
  padding: 0.8em 1.1rem;
  font-size: 1.62em;
  line-height: 1.25;
  z-index: 1;
}
</style>
