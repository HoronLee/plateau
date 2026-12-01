<script setup lang="ts">
import type { PostSortField } from '~/components/post/PostOrderToggle.vue'

const api = useBlogApi()
const route = useRoute()
const router = useRouter()
const { siteBundle, categories, suspense: siteSuspense } = usePublicSiteData()

const pageSize = 12
const currentPage = computed(() => Math.max(1, Number(route.query.page) || 1))
const selectedCategory = computed({
  get: () => (typeof route.query.category === 'string' ? route.query.category : ''),
  set: (slug: string) => {
    router.push({
      path: '/',
      query: {
        ...(slug ? { category: slug } : {}),
        ...(sortBy.value !== 'publish_time' ? { sort: sortBy.value } : {}),
        ...(ascending.value ? { asc: '1' } : {}),
      },
    })
  },
})

const sortBy = computed<PostSortField>({
  get: () => (route.query.sort === 'update_time' ? 'update_time' : 'publish_time'),
  set: (next: PostSortField) => {
    router.push({
      path: '/',
      query: {
        ...(selectedCategory.value ? { category: selectedCategory.value } : {}),
        ...(next !== 'publish_time' ? { sort: next } : {}),
        ...(ascending.value ? { asc: '1' } : {}),
      },
    })
  },
})

const ascending = computed<boolean>({
  get: () => route.query.asc === '1',
  set: (next: boolean) => {
    router.push({
      path: '/',
      query: {
        ...(selectedCategory.value ? { category: selectedCategory.value } : {}),
        ...(sortBy.value !== 'publish_time' ? { sort: sortBy.value } : {}),
        ...(next ? { asc: '1' } : {}),
      },
    })
  },
})

const isDefaultFirstPage = computed(
  () => currentPage.value === 1 && !selectedCategory.value && sortBy.value === 'publish_time' && !ascending.value,
)

const postsQuery = useAsyncData(
  () => `blog:home:${currentPage.value}:${selectedCategory.value}:${sortBy.value}:${ascending.value}`,
  () =>
    api.post.ListPublicPosts({
      page: currentPage.value,
      pageSize,
      categorySlug: selectedCategory.value || undefined,
      pinnedFirst: isDefaultFirstPage.value,
      sortBy: sortBy.value,
      ascending: ascending.value,
    }),
  { watch: [currentPage, selectedCategory, sortBy, ascending] },
)

const listResp = postsQuery.data
const pending = postsQuery.pending
const posts = computed(() => listResp.value?.posts ?? [])
const pinnedPosts = computed(() => (isDefaultFirstPage.value ? (listResp.value?.pinnedPosts ?? []) : []))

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

function goPage(nextPage: number) {
  router.push({
    path: '/',
    query: {
      ...(selectedCategory.value ? { category: selectedCategory.value } : {}),
      ...(sortBy.value !== 'publish_time' ? { sort: sortBy.value } : {}),
      ...(ascending.value ? { asc: '1' } : {}),
      ...(nextPage > 1 ? { page: String(nextPage) } : {}),
    },
  })
}
</script>

<template>
  <div class="proper-height">
    <PostSlide v-if="pinnedPosts.length" :list="pinnedPosts" />

    <div class="post-list">
      <PostOrderToggle
        v-model:category="selectedCategory"
        v-model:sort-by="sortBy"
        v-model:ascending="ascending"
        :categories="categories"
      />

      <div v-if="pending" class="empty-card card">
        <p class="text-muted">正在加载文章列表…</p>
      </div>

      <template v-else-if="posts.length">
        <menu class="post-feed-list">
          <li
            v-for="(post, idx) in posts"
            :key="post.postId || post.slug"
            :style="{ '--delay': `${(idx * 0.04).toFixed(2)}s` }"
          >
            <PostCard :post="post" :use-updated="sortBy === 'update_time'" />
          </li>
        </menu>

        <PostPagination
          :page="currentPage"
          :page-size="pageSize"
          :total-size="listResp?.totalSize"
          sticky
          @change="goPage"
        />
      </template>

      <div v-else class="empty-card card">
        <BlogIcon name="tabler:notebook" class="empty-icon" />
        <h2 class="text-creative">暂无匹配文章</h2>
        <p class="text-muted">创作者可通过创作工作台撰写并发布技术文章。</p>
        <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">
          <BlogIcon name="tabler:sparkles" />
          <span>前往创作台</span>
        </NuxtLink>
      </div>
    </div>
  </div>
</template>

<style scoped>
.post-list {
  margin: 0.85rem 1rem;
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
