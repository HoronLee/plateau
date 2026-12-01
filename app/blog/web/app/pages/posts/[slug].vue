<script setup lang="ts">
import { callWithNuxt } from '#app'
import type { TocItem } from '~/utils/markdown'
import { formatDate, formatNumber } from '~/utils/format'

const nuxtApp = useNuxtApp()
const ssrEvent = import.meta.server ? useRequestEvent() : undefined
const route = useRoute()
const config = useRuntimeConfig()
const api = useBlogApi()
const { siteBundle, suspense: siteSuspense } = usePublicSiteData()
const { activeToc } = useBlogLayoutState()

const slug = computed(() => String(route.params.slug || ''))

const detailQuery = useAsyncData(
  () => `blog:post:${slug.value}`,
  async () => {
    try {
      return await api.post.GetPublicPost({ slug: slug.value })
    } catch {
      return null
    }
  },
  { watch: [slug] },
)

const detail = detailQuery.data
const error = detailQuery.error
const post = computed(() => detail.value?.post)

onBeforeUnmount(() => {
  activeToc.value = []
})

function handleTocUpdate(items: TocItem[]) {
  activeToc.value = items
}

const canonicalUrl = computed(() => {
  const origin = config.public.siteOrigin.replace(/\/+$/, '')
  return `${origin}/posts/${encodeURIComponent(post.value?.slug || slug.value)}`
})

useSeoMeta({
  title: () => (post.value?.title ? `${post.value.title} | ${siteBundle.value?.site?.title || 'Plateau Blog'}` : '文章未找到'),
  description: () => post.value?.summary || '',
  ogTitle: () => post.value?.title || '文章未找到',
  ogDescription: () => post.value?.summary || '',
  ogType: 'article',
  ogUrl: () => canonicalUrl.value,
  ogImage: () => post.value?.coverUri || undefined,
  articlePublishedTime: () => post.value?.publishTime || undefined,
  articleModifiedTime: () => post.value?.updateTime || undefined,
})

useHead(() => {
  if (!post.value) return {}
  const jsonLd = {
    '@context': 'https://schema.org',
    '@type': 'BlogPosting',
    headline: post.value.title,
    description: post.value.summary || '',
    datePublished: post.value.publishTime || post.value.createTime,
    dateModified: post.value.updateTime || post.value.publishTime,
    mainEntityOfPage: canonicalUrl.value,
    ...(post.value.coverUri ? { image: [post.value.coverUri] } : {}),
    ...(post.value.owner?.displayName
      ? {
          author: {
            '@type': 'Person',
            name: post.value.owner.displayName,
          },
        }
      : {}),
  }
  return {
    link: [{ rel: 'canonical', href: canonicalUrl.value }],
    script: [
      {
        type: 'application/ld+json',
        innerHTML: JSON.stringify(jsonLd),
      },
    ],
  }
})

await Promise.all([siteSuspense, detailQuery])

if (detail.value?.redirected && detail.value.post?.slug && detail.value.post.slug !== slug.value) {
  const targetSlug = detail.value.post.slug
  await callWithNuxt(nuxtApp, () =>
    navigateTo(`/posts/${encodeURIComponent(targetSlug)}`, {
      redirectCode: 301,
      replace: true,
    }),
  )
}

if (!detail.value?.post && ssrEvent) {
  ssrEvent.node.res.statusCode = 404
}
</script>

<template>
  <div v-if="post" class="post-detail-page">
    <header class="post-header" :class="{ 'has-cover': Boolean(post.coverUri) }">
      <img v-if="post.coverUri" :src="post.coverUri" :alt="post.title || ''" class="post-cover">
      <div class="post-meta-bar">
        <span v-if="post.publishTime">
          <BlogIcon name="tabler:calendar" />
          {{ formatDate(post.publishTime) }}
        </span>
        <NuxtLink
          v-if="post.categoryDetail?.slug"
          :to="`/categories/${post.categoryDetail.slug}`"
          class="post-meta-link"
        >
          <BlogIcon name="tabler:folder" />
          {{ post.categoryDetail.displayName }}
        </NuxtLink>
        <span v-if="post.wordCount">
          <BlogIcon name="tabler:pilcrow" />
          {{ formatNumber(post.wordCount) }} 字 · 约 {{ post.readingTimeMinutes || 1 }} 分钟阅读
        </span>
      </div>

      <h1 class="post-title text-creative">
        {{ post.title }}
      </h1>
    </header>

    <div v-if="post.summary" class="post-excerpt card">
      <BlogIcon name="tabler:sparkles" class="excerpt-icon" />
      <p>{{ post.summary }}</p>
    </div>

    <details v-if="activeToc.length" class="mobile-toc card hide-above-tablet">
      <summary>
        <BlogIcon name="tabler:list-tree" />
        <span>文章目录</span>
      </summary>
      <ol>
        <li v-for="item in activeToc" :key="item.id">
          <a :href="`#${item.id}`">{{ item.text }}</a>
        </li>
      </ol>
    </details>

    <BlogMarkdown :content="post.contentMarkdown" @toc="handleTocUpdate" />

    <footer class="post-footer">
      <div v-if="post.tagDetails?.length" class="post-tags">
        <NuxtLink
          v-for="tag in post.tagDetails"
          :key="tag.tagId || tag.slug"
          :to="`/tags/${tag.slug}`"
          class="pill-badge"
        >
          #{{ tag.displayName }}
        </NuxtLink>
      </div>

      <NuxtLink
        v-if="post.owner?.slug"
        :to="`/authors/${post.owner.slug}`"
        class="author-card card upraise"
      >
        <img v-if="post.owner.avatarUri" :src="post.owner.avatarUri" :alt="post.owner.displayName || ''" class="author-avatar">
        <div v-else class="author-avatar author-placeholder">
          {{ (post.owner.displayName || 'A').slice(0, 1).toUpperCase() }}
        </div>
        <div class="author-info">
          <div class="author-name text-creative">{{ post.owner.displayName }}</div>
          <div v-if="post.owner.bio" class="author-bio">{{ post.owner.bio }}</div>
        </div>
        <BlogIcon name="tabler:chevron-right" class="author-arrow" />
      </NuxtLink>

      <nav v-if="detail?.previousPost || detail?.nextPost" class="surround-nav" aria-label="相邻文章">
        <NuxtLink
          v-if="detail?.previousPost?.slug"
          :to="`/posts/${detail.previousPost.slug}`"
          class="surround-card card upraise"
        >
          <span class="surround-hint">← 上一篇</span>
          <span class="surround-title">{{ detail.previousPost.title }}</span>
        </NuxtLink>
        <div v-else />

        <NuxtLink
          v-if="detail?.nextPost?.slug"
          :to="`/posts/${detail.nextPost.slug}`"
          class="surround-card card upraise is-next"
        >
          <span class="surround-hint">下一篇 →</span>
          <span class="surround-title">{{ detail.nextPost.title }}</span>
        </NuxtLink>
      </nav>
    </footer>
  </div>

  <div v-else class="not-found-card card">
    <BlogIcon name="tabler:file-off" class="not-found-icon" />
    <h1 class="text-creative">文章不存在或尚未发布</h1>
    <p class="text-muted">{{ error ? '无法读取请求的文章内容。' : '该链接对应的文章可能已被移除或归档。' }}</p>
    <NuxtLink to="/" class="btn btn-primary" style="margin-top: 0.75rem;">
      返回首页
    </NuxtLink>
  </div>
</template>

<style scoped>
.post-header {
  position: relative;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 1.25rem;
  margin: 0.5rem 0.75rem 1rem;
  padding: 1.25rem 1.4rem;
  border: 1px solid var(--c-border);
  border-radius: 1rem;
  background-color: var(--c-bg-2);
  color: var(--c-text);
}

.post-header.has-cover {
  min-height: 15.5rem;
  color: #fff;
}

.post-cover {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  filter: brightness(0.62);
}

.post-meta-bar {
  position: relative;
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem 1.2rem;
  font-size: 0.82rem;
  opacity: 0.92;
  z-index: 1;
}

.post-meta-bar > * {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
}

.post-meta-link:hover {
  text-decoration: underline;
}

.post-title {
  position: relative;
  font-size: 1.68rem;
  line-height: 1.3;
  z-index: 1;
}

.post-header.has-cover .post-title {
  text-shadow: var(--text-shadow-black);
}

.post-excerpt {
  display: flex;
  align-items: flex-start;
  gap: 0.65rem;
  margin: 0 1rem 1rem;
  padding: 0.8rem 1rem;
  background-color: var(--c-bg-2);
  font-size: 0.9rem;
  color: var(--c-text-2);
}

.excerpt-icon {
  flex-shrink: 0;
  margin-top: 0.2rem;
  color: var(--c-primary);
}

.mobile-toc {
  margin: 0 1rem 1rem;
  padding: 0.65rem 0.95rem;
  font-size: 0.88rem;
}

.mobile-toc summary {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  font-weight: 600;
  cursor: pointer;
}

.mobile-toc ol {
  margin-top: 0.5rem;
  padding-inline-start: 1.2rem;
  display: grid;
  gap: 0.25rem;
}

.post-footer {
  display: grid;
  gap: 1.25rem;
  margin: 2rem 1rem 1rem;
  padding-top: 1.25rem;
  border-top: 1px solid var(--c-border);
}

.post-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
}

.author-card {
  display: flex;
  align-items: center;
  gap: 0.9rem;
  padding: 0.95rem 1.15rem;
}

.author-avatar {
  flex-shrink: 0;
  width: 3rem;
  height: 3rem;
  border-radius: 50%;
  object-fit: cover;
}

.author-placeholder {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-weight: 700;
  color: #fff;
}

.author-info {
  flex: 1;
  min-width: 0;
}

.author-name {
  font-size: 1rem;
  color: var(--c-text);
}

.author-bio {
  margin-top: 0.15rem;
  font-size: 0.82rem;
  color: var(--c-text-2);
}

.author-arrow {
  color: var(--c-text-3);
}

.surround-nav {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.85rem;
}

@media (max-width: 600px) {
  .surround-nav {
    grid-template-columns: 1fr;
  }
}

.surround-card {
  display: grid;
  gap: 0.25rem;
  padding: 0.85rem 1rem;
}

.surround-card.is-next {
  text-align: right;
}

.surround-hint {
  font-size: 0.76rem;
  color: var(--c-text-3);
}

.surround-title {
  overflow: hidden;
  font-weight: 600;
  font-size: 0.92rem;
  color: var(--c-text);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.not-found-card {
  display: grid;
  justify-items: center;
  gap: 0.5rem;
  margin: 2rem 1rem;
  padding: 3.5rem 1.5rem;
  text-align: center;
}

.not-found-icon {
  font-size: 2.5rem;
  color: var(--c-text-3);
}
</style>
