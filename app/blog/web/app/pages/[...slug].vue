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

const rawSlug = computed(() => {
  const param = route.params.slug
  const segments = Array.isArray(param) ? param.filter(Boolean) : [String(param || '')].filter(Boolean)
  return segments.join('/')
})

const isMultiSegment = computed(() => rawSlug.value.includes('/'))

const pageQuery = useAsyncData(
  () => `blog:page:${rawSlug.value}`,
  async () => {
    if (!rawSlug.value || isMultiSegment.value) return null
    try {
      return await api.page.GetPublicPage({ slug: rawSlug.value })
    } catch {
      return null
    }
  },
  { watch: [rawSlug] },
)

const detail = pageQuery.data
const page = computed(() => detail.value?.page)

onBeforeUnmount(() => {
  activeToc.value = []
})

function handleTocUpdate(items: TocItem[]) {
  activeToc.value = items
}

const canonicalUrl = computed(() => {
  const origin = config.public.siteOrigin.replace(/\/+$/, '')
  return `${origin}/${encodeURIComponent(page.value?.slug || rawSlug.value)}`
})

useSeoMeta({
  title: () => (page.value?.title ? `${page.value.title} | ${siteBundle.value?.site?.title || 'Plateau Blog'}` : '页面未找到'),
  description: () => page.value?.summary || '',
  ogTitle: () => page.value?.title || '页面未找到',
  ogDescription: () => page.value?.summary || '',
  ogType: 'website',
  ogUrl: () => canonicalUrl.value,
  ogImage: () => page.value?.coverUri || undefined,
})

await Promise.all([siteSuspense, pageQuery])

if (detail.value?.redirected && detail.value.page?.slug && detail.value.page.slug !== rawSlug.value) {
  const targetSlug = detail.value.page.slug
  await callWithNuxt(nuxtApp, () =>
    navigateTo(`/${encodeURIComponent(targetSlug)}`, {
      redirectCode: 301,
      replace: true,
    }),
  )
}

if (!detail.value?.page && ssrEvent) {
  ssrEvent.node.res.statusCode = 404
}
</script>

<template>
  <div v-if="page" class="standalone-page proper-height">
    <PostHeader
      :title="page.title"
      :summary="page.summary"
      :cover-uri="page.coverUri"
      :publish-time="page.publishTime"
      :update-time="page.updateTime"
      :word-count="page.wordCount"
      :reading-time-minutes="page.readingTimeMinutes"
      :canonical-url="canonicalUrl"
      :site-title="siteBundle?.site?.title"
    />

    <BlogMarkdown :content="page.contentMarkdown" @toc="handleTocUpdate" />
    <PostComment
      v-if="page.allowComment !== false"
      target-type="COMMENT_TARGET_TYPE_PAGE"
      :target-id="page.pageId"
    />
  </div>

  <div v-else class="not-found-card card">
    <BlogIcon name="tabler:compass-off" class="not-found-icon" />
    <h1 class="text-creative">页面不存在</h1>
    <p class="text-muted">您访问的地址暂无对应的公开页面。</p>
    <NuxtLink to="/" class="btn btn-primary" style="margin-top: 0.75rem;">
      返回首页
    </NuxtLink>
  </div>
</template>

<style scoped>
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
