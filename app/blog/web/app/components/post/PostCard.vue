<script setup lang="ts">
import type { PostSummary } from '@plateau/api/plateau/blog/post/v1'
import { formatDate, formatNumber } from '~/utils/format'

defineProps<{
  post: PostSummary
}>()
</script>

<template>
  <NuxtLink :to="`/posts/${post.slug}`" class="article-card card upraise">
    <img
      v-if="post.coverUri"
      :src="post.coverUri"
      :alt="post.title || ''"
      class="article-cover"
      loading="lazy"
    >
    <article class="article-card-body">
      <div v-if="post.pinned" class="article-pinned">
        <BlogIcon name="tabler:pin-filled" />
        <span>置顶推荐</span>
      </div>

      <h2 class="article-title text-creative">
        {{ post.title }}
      </h2>

      <p v-if="post.summary" class="article-description">
        {{ post.summary }}
      </p>

      <div class="article-info">
        <span v-if="post.publishTime || post.updateTime">
          <BlogIcon name="tabler:calendar" />
          {{ formatDate(post.publishTime || post.updateTime) }}
        </span>

        <span v-if="post.category?.displayName" class="article-cat">
          <BlogIcon name="tabler:folder" />
          {{ post.category.displayName }}
        </span>

        <span v-if="post.owner?.displayName">
          <BlogIcon name="tabler:user" />
          {{ post.owner.displayName }}
        </span>

        <span v-if="post.wordCount">
          <BlogIcon name="tabler:pilcrow" />
          {{ formatNumber(post.wordCount) }} 字 · {{ post.readingTimeMinutes || 1 }} 分钟
        </span>
      </div>
    </article>
  </NuxtLink>
</template>

<style scoped>
.article-card {
  position: relative;
  margin: 0.95rem 0;
  border-radius: 0.85rem;
  color: var(--c-text);
  animation: float-in var(--motion-duration) var(--motion-easing) backwards;
}

.article-card-body {
  display: grid;
  gap: 0.5rem;
  padding: 1.05rem 1.2rem;
}

.article-pinned {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  width: fit-content;
  padding: 0.12rem 0.5rem;
  border-radius: 999px;
  background-color: var(--c-primary-soft);
  font-size: 0.74rem;
  font-weight: 600;
  color: var(--c-primary);
}

.article-title {
  font-size: 1.18rem;
  line-height: 1.38;
  color: var(--c-text);
}

.article-description {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  font-size: 0.9rem;
  line-height: 1.6;
  color: var(--c-text-2);
}

.article-info {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem 1.1rem;
  margin-top: 0.15rem;
  font-size: 0.79rem;
  color: var(--c-text-3);
}

.article-info > span {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.article-cat {
  color: var(--c-primary);
}

.article-cover {
  position: absolute;
  opacity: 0.82;
  inset-inline-end: 0;
  top: 0;
  width: 38%;
  height: 100%;
  mask-image: linear-gradient(to right, transparent, #fff 55%);
  object-fit: cover;
  transition: opacity 0.2s;
}

.article-card:hover .article-cover {
  opacity: 1;
}

.article-cover + .article-card-body {
  position: relative;
  width: 66%;
}

@media (max-width: 600px) {
  .article-cover {
    position: static;
    width: 100%;
    max-height: 11rem;
    mask-image: none;
  }

  .article-cover + .article-card-body {
    width: 100%;
  }
}
</style>
