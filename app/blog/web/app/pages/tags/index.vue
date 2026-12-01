<script setup lang="ts">
const { siteBundle, tags, suspense } = usePublicSiteData()

useSeoMeta({
  title: () => `话题标签 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: '按细粒度标签检索技术文章。',
})

await suspense
</script>

<template>
  <div class="tags-page proper-height">
    <header class="tags-header">
      <h1 class="text-creative">话题标签</h1>
      <p class="text-muted">共 {{ tags?.length ?? 0 }} 个公开标签</p>
    </header>

    <div v-if="tags?.length" class="card tags-wall">
      <NuxtLink
        v-for="tag in tags"
        :key="tag.tagId || tag.slug"
        :to="`/tags/${tag.slug}`"
        class="pill-badge tag-pill"
      >
        <span>#{{ tag.displayName }}</span>
        <span class="tag-pill-count">{{ tag.postCount ?? '0' }}</span>
      </NuxtLink>
    </div>

    <div v-else class="card empty-box">
      <p class="text-muted">暂无公开标签</p>
    </div>
  </div>
</template>

<style scoped>
.tags-page {
  margin: 0.85rem;
}

.tags-header {
  margin-bottom: 1.2rem;
}

.tags-header h1 {
  font-size: 1.5rem;
  color: var(--c-text);
}

.tags-header p {
  margin-top: 0.25rem;
  font-size: 0.86rem;
}

.tags-wall {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem;
  padding: 1.25rem;
}

.tag-pill {
  padding: 0.35rem 0.85rem;
  font-size: 0.86rem;
}

.tag-pill-count {
  padding: 0.05rem 0.38rem;
  border-radius: 99px;
  background-color: var(--c-bg-3);
  font-size: 0.72rem;
}

.empty-box {
  padding: 2.5rem;
  text-align: center;
}
</style>
