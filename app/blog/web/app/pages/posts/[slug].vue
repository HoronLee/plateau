<script setup lang="ts">
import { callWithNuxt } from '#app'
import type { TocItem } from '~/utils/markdown'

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
    <PostHeader
      :title="post.title"
      :summary="post.summary"
      :cover-uri="post.coverUri"
      :publish-time="post.publishTime"
      :update-time="post.updateTime"
      :category="post.categoryDetail"
      :word-count="post.wordCount"
      :reading-time-minutes="post.readingTimeMinutes"
      :canonical-url="canonicalUrl"
      :site-title="siteBundle?.site?.title"
    />

    <div v-if="post.summary" class="post-excerpt">
      <BlogIcon name="tabler:sparkles" class="excerpt-icon" />
      <p>{{ post.summary }}</p>
    </div>

    <BlogMarkdown :content="post.contentMarkdown" @toc="handleTocUpdate" />

    <PostFooter :tags="post.tagDetails" :owner="post.owner" />
    <PostSurround :previous-post="detail?.previousPost" :next-post="detail?.nextPost" />
    <PostComment
      target-type="COMMENT_TARGET_TYPE_POST"
      :target-id="post.postId"
      :post-owner-id="post.owner?.userId"
    />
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
.post-excerpt {
  display: flex;
  align-items: flex-start;
  gap: 0.55rem;
  margin: 0.85rem 1rem 0.5rem;
  padding: 0.75rem 0.95rem;
  border: 1px solid var(--c-border);
  border-radius: 0.7rem;
  background-color: var(--c-bg-2);
  font-size: 0.88rem;
  color: var(--c-text-2);
}

.excerpt-icon {
  flex-shrink: 0;
  margin-top: 0.18rem;
  color: var(--c-primary);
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
