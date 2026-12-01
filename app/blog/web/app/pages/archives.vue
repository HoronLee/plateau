<script setup lang="ts">
import type { PostSummary } from '@plateau/api/plateau/blog/post/v1'
import type { PostSortField } from '~/components/post/PostOrderToggle.vue'
import { formatNumber } from '~/utils/format'

const api = useBlogApi()
const { siteBundle, categories, suspense: siteSuspense } = usePublicSiteData()

const category = ref('')
const sortBy = ref<PostSortField>('publish_time')
const ascending = ref(false)
const showTuning = ref(false)
const spacing = ref(0.15)
const column = ref(1)

const archivesQuery = useAsyncData('blog:archives:all', () =>
  api.post.ListArchives({}),
)

const allPosts = computed<PostSummary[]>(() => {
  const out: PostSummary[] = []
  for (const g of archivesQuery.data.value?.groups ?? []) {
    out.push(...(g.posts ?? []))
  }
  return out
})

const groupedYears = computed(() => {
  const filtered = category.value
    ? allPosts.value.filter(p => p.category?.slug === category.value)
    : allPosts.value

  const sorted = [...filtered].sort((a, b) => {
    const rawA = sortBy.value === 'update_time' ? (a.updateTime || a.publishTime) : (a.publishTime || a.updateTime)
    const rawB = sortBy.value === 'update_time' ? (b.updateTime || b.publishTime) : (b.publishTime || b.updateTime)
    const tA = rawA ? new Date(rawA).getTime() : 0
    const tB = rawB ? new Date(rawB).getTime() : 0
    return ascending.value ? tA - tB : tB - tA
  })

  const buckets = new Map<string, PostSummary[]>()
  for (const post of sorted) {
    const raw = sortBy.value === 'update_time' ? (post.updateTime || post.publishTime) : (post.publishTime || post.updateTime)
    const year = raw ? String(new Date(raw).getFullYear()) : '未定'
    const list = buckets.get(year)
    if (list) {
      list.push(post)
    } else {
      buckets.set(year, [post])
    }
  }

  return Array.from(buckets.entries()).map(([year, posts]) => {
    const words = posts.reduce((acc, item) => acc + (item.wordCount || 0), 0)
    return { year, posts, words }
  })
})

useSeoMeta({
  title: () => `时间归档 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: '按年份归档浏览全部已发布文章。',
})

await Promise.all([siteSuspense, archivesQuery])
</script>

<template>
  <div class="archive proper-height">
    <PostOrderToggle
      v-model:category="category"
      v-model:sort-by="sortBy"
      v-model:ascending="ascending"
      :categories="categories"
    >
      <button
        type="button"
        class="tuning-toggle"
        :class="{ active: showTuning }"
        @click="showTuning = !showTuning"
      >
        <BlogIcon name="tabler:adjustments-horizontal" />
        <span>密度调节</span>
      </button>
    </PostOrderToggle>

    <template v-if="groupedYears.length">
      <section
        v-for="group in groupedYears"
        :key="group.year"
        class="archive-group"
        :class="{ 'hide-info': column > 1 }"
        :style="{
          '--archive-item-gap': `${spacing}em`,
          '--archive-item-column': String(column),
        }"
      >
        <div class="archive-title">
          <h2 class="archive-year">
            {{ group.year }}
          </h2>
          <div class="archive-info">
            <span>{{ formatNumber(group.words) }}字</span>
            <span>{{ group.posts.length }}篇</span>
          </div>
        </div>

        <menu class="archive-list">
          <PostArchive
            v-for="(post, idx) in group.posts"
            :key="post.postId || post.slug"
            :post="post"
            :show-category="column < 3"
            :use-updated="sortBy === 'update_time'"
            :style="{ '--delay': `${Math.min(idx * 0.025, 0.4).toFixed(3)}s` }"
          />
        </menu>
      </section>
    </template>

    <div v-else class="card empty-state">
      <p class="text-muted">暂无归档记录</p>
    </div>

    <div v-if="showTuning" class="archive-tuning card">
      <label class="tuning-row">
        <span>行距</span>
        <input v-model.number="spacing" type="range" min="-0.3" max="0.5" step="0.05">
        <code>{{ spacing.toFixed(2) }}em</code>
      </label>
      <label class="tuning-row">
        <span>列数</span>
        <input v-model.number="column" type="range" min="1" max="4" step="1">
        <code>{{ column }} 列</code>
      </label>
    </div>
  </div>
</template>

<style scoped>
.archive {
  padding: 0.85rem 1rem;
}

.tuning-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  opacity: 0.65;
  padding: 0.2em 0.45em;
  border-radius: 0.4em;
  font-size: 0.82rem;
  transition: opacity 0.18s, color 0.18s, background-color 0.18s;
}

.tuning-toggle:hover,
.tuning-toggle.active {
  opacity: 1;
  background-color: var(--c-primary-soft);
  color: var(--c-primary);
}

.archive-group {
  margin: 1.1rem 0 2.75rem;
}

.archive-list {
  display: grid;
  grid-template-columns: repeat(var(--archive-item-column, 1), minmax(0, 1fr));
  column-gap: 0.75rem;
}

.archive-group.hide-info :deep(.dim-hover) {
  display: none;
}

.archive-title {
  position: sticky;
  top: 0;
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 1em;
  opacity: 0.55;
  font-size: min(1.45em, 5vw);
  color: transparent;
  transition: color 0.2s;
  z-index: 1;
}

.archive-group:hover > .archive-title,
.archive-title::selection {
  color: var(--c-text-3);
}

.archive-year {
  margin-bottom: -0.28em;
  mask-image: linear-gradient(#fff 50%, transparent);
  font-family: var(--font-stroke-free);
  font-size: 3em;
  font-variant-numeric: tabular-nums;
  font-weight: 800;
  line-height: 1;
  -webkit-text-stroke: 1px var(--c-text-3);
}

.archive-info {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  column-gap: 0.55em;
  font-size: 0.78em;
  color: var(--c-text-3);
}

.archive-tuning {
  position: sticky;
  bottom: min(2em, 5%);
  display: grid;
  gap: 0.55rem;
  max-width: 24rem;
  margin-inline: auto;
  padding: 0.75rem 1rem;
  background-color: var(--ld-bg-blur);
  backdrop-filter: blur(10px);
  z-index: 25;
}

.tuning-row {
  display: grid;
  grid-template-columns: 3rem 1fr 4.2rem;
  align-items: center;
  gap: 0.65rem;
  font-size: 0.82rem;
  color: var(--c-text-2);
}

.tuning-row input[type="range"] {
  accent-color: var(--c-primary);
}

.tuning-row code {
  text-align: end;
  font-size: 0.78rem;
  color: var(--c-text-3);
}

.empty-state {
  margin-top: 1.5rem;
  padding: 2.5rem;
  text-align: center;
}
</style>
