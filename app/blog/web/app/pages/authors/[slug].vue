<script setup lang="ts">
const ssrEvent = import.meta.server ? useRequestEvent() : undefined
const route = useRoute()
const router = useRouter()
const api = useBlogApi()
const { siteBundle, suspense: siteSuspense } = usePublicSiteData()

const slug = computed(() => String(route.params.slug || ''))
const pageSize = 12
const currentPage = computed(() => Math.max(1, Number(route.query.page) || 1))

const authorQuery = useAsyncData(
  () => `blog:author:${slug.value}`,
  async () => {
    try {
      return await api.profile.GetPublicAuthor({ slug: slug.value })
    } catch {
      return null
    }
  },
  { watch: [slug] },
)

const postsQuery = useAsyncData(
  () => `blog:author-posts:${slug.value}:${currentPage.value}`,
  () =>
    api.post.ListPublicPosts({
      page: currentPage.value,
      pageSize,
      authorSlug: slug.value,
      pinnedFirst: false,
    }),
  { watch: [slug, currentPage] },
)

const authorResp = authorQuery.data
const postsResp = postsQuery.data
const author = computed(() => authorResp.value?.author)
const posts = computed(() => postsResp.value?.posts ?? [])

useSeoMeta({
  title: () => `${author.value?.displayName || slug.value} · 作者主页 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: () => author.value?.bio || '',
})

await Promise.all([siteSuspense, authorQuery, postsQuery])

if (!author.value && ssrEvent) {
  ssrEvent.node.res.statusCode = 404
}

function goPage(nextPage: number) {
  router.push({
    path: `/authors/${slug.value}`,
    query: nextPage > 1 ? { page: String(nextPage) } : {},
  })
}
</script>

<template>
  <div v-if="author" class="author-detail-page proper-height">
    <header class="author-hero card">
      <img v-if="author.avatarUri" :src="author.avatarUri" :alt="author.displayName || ''" class="hero-avatar">
      <div v-else class="hero-avatar hero-fallback">
        {{ (author.displayName || 'A').slice(0, 1).toUpperCase() }}
      </div>
      <div class="hero-body">
        <div class="hero-top">
          <h1 class="text-creative">{{ author.displayName }}</h1>
          <span class="pill-badge">{{ author.postCount ?? '0' }} 篇已发布</span>
        </div>
        <p v-if="author.bio" class="text-muted hero-bio">{{ author.bio }}</p>
        <div v-if="author.socialLinks?.length" class="hero-links">
          <a
            v-for="(link, idx) in author.socialLinks"
            :key="idx"
            :href="link.uri"
            target="_blank"
            rel="noopener noreferrer"
            class="pill-badge"
          >
            <BlogIcon name="tabler:external-link" />
            <span>{{ link.label || link.platform || link.uri }}</span>
          </a>
        </div>
      </div>
    </header>

    <menu v-if="posts.length">
      <li v-for="post in posts" :key="post.postId || post.slug">
        <PostCard :post="post" />
      </li>
    </menu>
    <div v-else class="card empty-box">
      <p class="text-muted">该作者暂未发布公开文章</p>
    </div>

    <PostPagination
      :page="currentPage"
      :page-size="pageSize"
      :total-size="postsResp?.totalSize"
      @change="goPage"
    />
  </div>

  <div v-else class="card empty-box" style="margin: 1.5rem 0.85rem;">
    <h1 class="text-creative">作者不存在</h1>
    <p class="text-muted" style="margin-top: 0.35rem;">未找到对应的公开创作者主页。</p>
    <NuxtLink to="/authors" class="btn btn-primary" style="margin-top: 0.85rem;">
      查看全部作者
    </NuxtLink>
  </div>
</template>

<style scoped>
.author-detail-page {
  margin: 0.85rem;
}

.author-hero {
  display: flex;
  align-items: flex-start;
  gap: 1.15rem;
  margin-bottom: 1.2rem;
  padding: 1.35rem;
  background-color: var(--c-bg-2);
}

@media (max-width: 560px) {
  .author-hero {
    flex-direction: column;
  }
}

.hero-avatar {
  flex-shrink: 0;
  width: 4.2rem;
  height: 4.2rem;
  border-radius: 50%;
  object-fit: cover;
}

.hero-fallback {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-size: 1.4rem;
  font-weight: 700;
  color: #fff;
}

.hero-body {
  flex: 1;
  min-width: 0;
}

.hero-top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.65rem;
}

.hero-top h1 {
  font-size: 1.45rem;
  color: var(--c-text);
}

.hero-bio {
  margin-top: 0.4rem;
  font-size: 0.9rem;
  line-height: 1.6;
}

.hero-links {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
  margin-top: 0.75rem;
}

.empty-box {
  padding: 2.5rem;
  text-align: center;
}
</style>
