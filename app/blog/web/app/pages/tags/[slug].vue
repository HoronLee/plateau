<script setup lang="ts">
const route = useRoute()
const router = useRouter()
const api = useBlogApi()
const { siteBundle, tags, suspense: siteSuspense } = usePublicSiteData()

const slug = computed(() => String(route.params.slug || ''))
const pageSize = 12
const currentPage = computed(() => Math.max(1, Number(route.query.page) || 1))
const currentTag = computed(() => tags.value?.find(t => t.slug === slug.value))

const postsQuery = useAsyncData(
  () => `blog:tag-posts:${slug.value}:${currentPage.value}`,
  () =>
    api.post.ListPublicPosts({
      page: currentPage.value,
      pageSize,
      tagSlug: slug.value,
      pinnedFirst: false,
    }),
  { watch: [slug, currentPage] },
)

const listResp = postsQuery.data
const posts = computed(() => listResp.value?.posts ?? [])

useSeoMeta({
  title: () => `#${currentTag.value?.displayName || slug.value} · 标签 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
})

await Promise.all([siteSuspense, postsQuery])

function goPage(nextPage: number) {
  router.push({
    path: `/tags/${slug.value}`,
    query: nextPage > 1 ? { page: String(nextPage) } : {},
  })
}
</script>

<template>
  <div class="collection-page proper-height">
    <header class="collection-banner card">
      <div class="collection-crumb">
        <NuxtLink to="/tags">话题标签</NuxtLink>
        <span>/</span>
        <span>#{{ currentTag?.displayName || slug }}</span>
      </div>
      <h1 class="text-creative">#{{ currentTag?.displayName || slug }}</h1>
    </header>

    <menu v-if="posts.length">
      <li v-for="post in posts" :key="post.postId || post.slug">
        <PostCard :post="post" />
      </li>
    </menu>
    <div v-else class="card empty-box">
      <p class="text-muted">该标签下暂无已发布文章</p>
    </div>

    <PostPagination
      :page="currentPage"
      :page-size="pageSize"
      :total-size="listResp?.totalSize"
      @change="goPage"
    />
  </div>
</template>

<style scoped>
.collection-page {
  margin: 0.85rem;
}

.collection-banner {
  display: grid;
  gap: 0.35rem;
  margin-bottom: 1.1rem;
  padding: 1.15rem 1.3rem;
  background-color: var(--c-bg-2);
}

.collection-crumb {
  display: flex;
  gap: 0.4rem;
  font-size: 0.8rem;
  color: var(--c-text-3);
}

.collection-crumb a:hover {
  color: var(--c-primary);
}

.collection-banner h1 {
  font-size: 1.45rem;
  color: var(--c-text);
}

.empty-box {
  padding: 2.5rem;
  text-align: center;
}
</style>
