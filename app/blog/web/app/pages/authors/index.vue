<script setup lang="ts">
const api = useBlogApi()
const { siteBundle, suspense: siteSuspense } = usePublicSiteData()

const authorsQuery = useAsyncData('blog:public-authors', () =>
  api.profile.ListPublicAuthors({}),
)

const authorsResp = authorsQuery.data
const authors = computed(() => authorsResp.value?.authors ?? [])

useSeoMeta({
  title: () => `专栏作者 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: '浏览博客创作者主页与代表文章。',
})

await Promise.all([siteSuspense, authorsQuery])
</script>

<template>
  <div class="authors-page proper-height">
    <header class="authors-header">
      <h1 class="text-creative">专栏作者</h1>
      <p class="text-muted">活跃创作者与技术撰稿人</p>
    </header>

    <div v-if="authors.length" class="authors-grid">
      <NuxtLink
        v-for="author in authors"
        :key="author.userId || author.slug"
        :to="`/authors/${author.slug}`"
        class="author-tile card upraise"
      >
        <img v-if="author.avatarUri" :src="author.avatarUri" :alt="author.displayName || ''" class="author-avatar">
        <div v-else class="author-avatar author-fallback">
          {{ (author.displayName || 'A').slice(0, 1).toUpperCase() }}
        </div>
        <div class="author-meta">
          <div class="author-title-row">
            <h2 class="text-creative">{{ author.displayName }}</h2>
            <span class="pill-badge">{{ author.postCount ?? '0' }} 篇</span>
          </div>
          <p v-if="author.bio" class="text-muted author-bio">{{ author.bio }}</p>
        </div>
      </NuxtLink>
    </div>

    <div v-else class="card empty-box">
      <p class="text-muted">暂无公开创作者资料</p>
    </div>
  </div>
</template>

<style scoped>
.authors-page {
  margin: 0.85rem;
}

.authors-header {
  margin-bottom: 1.2rem;
}

.authors-header h1 {
  font-size: 1.5rem;
  color: var(--c-text);
}

.authors-header p {
  margin-top: 0.25rem;
  font-size: 0.86rem;
}

.authors-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(280px, 1fr));
  gap: 0.9rem;
}

.author-tile {
  display: flex;
  align-items: flex-start;
  gap: 0.9rem;
  padding: 1.1rem;
}

.author-avatar {
  flex-shrink: 0;
  width: 3.1rem;
  height: 3.1rem;
  border-radius: 50%;
  object-fit: cover;
}

.author-fallback {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-weight: 700;
  color: #fff;
}

.author-meta {
  flex: 1;
  min-width: 0;
}

.author-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.author-title-row h2 {
  font-size: 1.05rem;
  color: var(--c-text);
}

.author-bio {
  margin-top: 0.3rem;
  font-size: 0.83rem;
  line-height: 1.5;
}

.empty-box {
  padding: 2.5rem;
  text-align: center;
}
</style>
