<script setup lang="ts">
const { siteBundle, categories, suspense } = usePublicSiteData()

useSeoMeta({
  title: () => `分类专栏 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: '按专题分类浏览技术文章。',
})

await suspense
</script>

<template>
  <div class="taxonomy-page proper-height">
    <header class="taxonomy-header">
      <h1 class="text-creative">分类专栏</h1>
      <p class="text-muted">按主题系统化整理的技术专栏</p>
    </header>

    <div v-if="categories?.length" class="category-grid">
      <NuxtLink
        v-for="cat in categories"
        :key="cat.categoryId || cat.slug"
        :to="`/categories/${cat.slug}`"
        class="category-card card upraise"
      >
        <div class="category-card-top">
          <BlogIcon name="tabler:folder" class="category-icon" />
          <span class="pill-badge">{{ cat.postCount ?? '0' }} 篇</span>
        </div>
        <h2 class="text-creative">{{ cat.displayName }}</h2>
        <p v-if="cat.description" class="text-muted">{{ cat.description }}</p>
      </NuxtLink>
    </div>

    <div v-else class="card empty-box">
      <p class="text-muted">暂未创建任何分类专栏</p>
    </div>
  </div>
</template>

<style scoped>
.taxonomy-page {
  margin: 0.85rem;
}

.taxonomy-header {
  margin-bottom: 1.25rem;
}

.taxonomy-header h1 {
  font-size: 1.5rem;
  color: var(--c-text);
}

.taxonomy-header p {
  margin-top: 0.25rem;
  font-size: 0.88rem;
}

.category-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
  gap: 0.9rem;
}

.category-card {
  display: grid;
  gap: 0.45rem;
  padding: 1.1rem 1.2rem;
}

.category-card-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.category-icon {
  font-size: 1.4rem;
  color: var(--c-primary);
}

.category-card h2 {
  font-size: 1.1rem;
  color: var(--c-text);
}

.category-card p {
  font-size: 0.84rem;
  line-height: 1.5;
}

.empty-box {
  padding: 2.5rem;
  text-align: center;
}
</style>
