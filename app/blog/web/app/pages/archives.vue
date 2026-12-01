<script setup lang="ts">
import { formatDate } from '~/utils/format'

const api = useBlogApi()
const { siteBundle, suspense: siteSuspense } = usePublicSiteData()

const archivesQuery = useAsyncData('blog:archives', () =>
  api.post.ListArchives({}),
)

const archivesResp = archivesQuery.data
const groups = computed(() => archivesResp.value?.groups ?? [])

useSeoMeta({
  title: () => `时间归档 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: '按年份归档浏览全部已发布文章。',
})

await Promise.all([siteSuspense, archivesQuery])
</script>

<template>
  <div class="archive-page proper-height">
    <header class="page-heading">
      <h1 class="text-creative">时间归档</h1>
      <span class="pill-badge">共 {{ archivesResp?.totalSize ?? '0' }} 篇</span>
    </header>

    <template v-if="groups.length">
      <section v-for="group in groups" :key="group.year" class="archive-year-section">
        <div class="archive-year-bar">
          <h2 class="archive-year-num">{{ group.year }}</h2>
          <span class="archive-year-count">{{ group.posts?.length ?? 0 }} 篇</span>
        </div>

        <menu class="archive-items card">
          <li v-for="post in group.posts" :key="post.postId || post.slug" class="archive-row">
            <time class="archive-date">{{ formatDate(post.publishTime || post.updateTime).slice(5) }}</time>
            <NuxtLink :to="`/posts/${post.slug}`" class="archive-link">
              {{ post.title }}
            </NuxtLink>
            <NuxtLink
              v-if="post.category?.slug"
              :to="`/categories/${post.category.slug}`"
              class="archive-cat"
            >
              {{ post.category.displayName }}
            </NuxtLink>
          </li>
        </menu>
      </section>
    </template>

    <div v-else class="card empty-state">
      <p class="text-muted">暂无归档记录</p>
    </div>
  </div>
</template>

<style scoped>
.archive-page {
  margin: 0.85rem;
}

.page-heading {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin-bottom: 1.5rem;
}

.page-heading h1 {
  font-size: 1.5rem;
  color: var(--c-text);
}

.archive-year-section {
  margin-bottom: 2rem;
}

.archive-year-bar {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin-bottom: 0.5rem;
  padding: 0 0.25rem;
}

.archive-year-num {
  font-family: var(--font-stroke-free);
  font-size: 2rem;
  font-weight: 800;
  color: var(--c-text);
}

.archive-year-count {
  font-size: 0.82rem;
  color: var(--c-text-3);
}

.archive-items {
  padding: 0.35rem 0;
}

.archive-row {
  display: flex;
  align-items: center;
  gap: 0.85rem;
  padding: 0.6rem 1rem;
  border-bottom: 1px solid var(--c-border);
  transition: background-color 0.15s;
}

.archive-row:last-child {
  border-bottom: none;
}

.archive-row:hover {
  background-color: var(--c-bg-1);
}

.archive-date {
  flex-shrink: 0;
  font-family: var(--font-monospace);
  font-size: 0.8rem;
  color: var(--c-text-3);
}

.archive-link {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  font-weight: 500;
  color: var(--c-text-1);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.archive-link:hover {
  color: var(--c-primary);
}

.archive-cat {
  flex-shrink: 0;
  font-size: 0.76rem;
  color: var(--c-text-3);
}

.archive-cat:hover {
  color: var(--c-primary);
}

.empty-state {
  padding: 2.5rem;
  text-align: center;
}
</style>
