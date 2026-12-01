<script setup lang="ts">
const api = useBlogApi()
const route = useRoute()
const router = useRouter()
const { siteBundle, categories, suspense: siteSuspense } = usePublicSiteData()

const pageSize = 12
const currentPage = computed(() => Math.max(1, Number(route.query.page) || 1))
const selectedCategory = computed(() => (typeof route.query.category === 'string' ? route.query.category : ''))

const postsQuery = useAsyncData(
  () => `blog:home:${currentPage.value}:${selectedCategory.value}`,
  () =>
    api.post.ListPublicPosts({
      page: currentPage.value,
      pageSize,
      categorySlug: selectedCategory.value || undefined,
      pinnedFirst: !selectedCategory.value,
    }),
  { watch: [currentPage, selectedCategory] },
)

const listResp = postsQuery.data
const pending = postsQuery.pending
const posts = computed(() => listResp.value?.posts ?? [])

useSeoMeta({
  title: () => {
    const base = siteBundle.value?.site?.title || 'Plateau Blog'
    return currentPage.value > 1 ? `第 ${currentPage.value} 页 | ${base}` : base
  },
  description: () => siteBundle.value?.site?.description || siteBundle.value?.site?.subtitle || '',
  ogTitle: () => siteBundle.value?.site?.title || 'Plateau Blog',
  ogDescription: () => siteBundle.value?.site?.description || '',
  ogType: 'website',
})

await Promise.all([siteSuspense, postsQuery])

function selectCategory(slug: string) {
  router.push({
    path: '/',
    query: slug ? { category: slug } : {},
  })
}

function goPage(nextPage: number) {
  router.push({
    path: '/',
    query: {
      ...(selectedCategory.value ? { category: selectedCategory.value } : {}),
      ...(nextPage > 1 ? { page: String(nextPage) } : {}),
    },
  })
}
</script>

<template>
  <div class="feed-page proper-height">
    <div v-if="categories?.length" class="category-filter-bar">
      <button
        type="button"
        class="filter-chip"
        :class="{ active: !selectedCategory }"
        @click="selectCategory('')"
      >
        全部文章
      </button>
      <button
        v-for="cat in categories"
        :key="cat.categoryId || cat.slug"
        type="button"
        class="filter-chip"
        :class="{ active: selectedCategory === cat.slug }"
        @click="selectCategory(cat.slug || '')"
      >
        <span>{{ cat.displayName }}</span>
        <span v-if="cat.postCount && cat.postCount !== '0'" class="chip-count">{{ cat.postCount }}</span>
      </button>
    </div>

    <div v-if="pending" class="empty-card card">
      <p class="text-muted">正在加载文章列表…</p>
    </div>

    <template v-else-if="posts.length">
      <menu class="post-feed-list">
        <li v-for="post in posts" :key="post.postId || post.slug">
          <PostCard :post="post" />
        </li>
      </menu>

      <PostPagination
        :page="currentPage"
        :page-size="pageSize"
        :total-size="listResp?.totalSize"
        @change="goPage"
      />
    </template>

    <div v-else class="empty-card card">
      <BlogIcon name="tabler:notebook" class="empty-icon" />
      <h2 class="text-creative">暂无已发布文章</h2>
      <p class="text-muted">创作者可通过创作工作台撰写并发布第一篇技术文章。</p>
      <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">
        <BlogIcon name="tabler:sparkles" />
        <span>前往创作台</span>
      </NuxtLink>
    </div>
  </div>
</template>

<style scoped>
.feed-page {
  margin: 0.75rem;
}

.category-filter-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
  margin-bottom: 1rem;
}

.filter-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.32rem 0.78rem;
  border: 1px solid var(--c-border);
  border-radius: 999px;
  background-color: var(--ld-bg-card);
  font-size: 0.82rem;
  color: var(--c-text-2);
  transition: all 0.16s;
}

.filter-chip:hover {
  border-color: var(--c-primary-soft);
  color: var(--c-text);
}

.filter-chip.active {
  border-color: var(--c-primary);
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.chip-count {
  opacity: 0.7;
  font-size: 0.74rem;
}

.empty-card {
  display: grid;
  justify-items: center;
  gap: 0.45rem;
  margin-top: 1.5rem;
  padding: 3rem 1.5rem;
  text-align: center;
}

.empty-icon {
  font-size: 2.4rem;
  color: var(--c-primary);
}
</style>
