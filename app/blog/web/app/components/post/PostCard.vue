<script setup lang="ts">
import type { PostSummary } from '@plateau/api/plateau/blog/post/v1'
import { formatDate, formatNumber } from '~/utils/format'
import { resolveCategoryIcon } from '~/utils/icons'

const props = defineProps<{
  post: PostSummary
  useUpdated?: boolean
}>()

const showDualDate = computed(() => {
  if (!props.useUpdated || !props.post.publishTime || !props.post.updateTime) return false
  return formatDate(props.post.publishTime) !== formatDate(props.post.updateTime)
})
</script>

<template>
  <NuxtLink :to="`/posts/${post.slug}`" class="article-card card">
    <img
      v-if="post.coverUri"
      :src="post.coverUri"
      :alt="post.title || ''"
      class="article-cover"
      loading="lazy"
    >
    <article>
      <h2 class="article-title text-creative">
        {{ post.title }}
      </h2>

      <p v-if="post.summary" class="article-descr">
        {{ post.summary }}
      </p>

      <div class="article-info">
        <span v-if="post.pinned" class="pinned-tag">
          <BlogIcon name="tabler:pin-filled" />
          <span>置顶</span>
        </span>

        <span v-if="post.publishTime && (!useUpdated || showDualDate)">
          <BlogIcon name="tabler:pencil-minus" />
          {{ formatDate(post.publishTime) }}
        </span>

        <span v-if="useUpdated && post.updateTime" class="updated-date">
          <BlogIcon name="tabler:clock-edit" />
          {{ formatDate(post.updateTime) }}
        </span>

        <span v-if="post.category?.displayName" class="article-cat">
          <BlogIcon :name="resolveCategoryIcon(post.category.displayName || post.category.slug)" />
          {{ post.category.displayName }}
        </span>

        <span v-if="post.wordCount">
          <BlogIcon name="tabler:pilcrow" />
          {{ formatNumber(post.wordCount) }} 字
        </span>
      </div>
    </article>
  </NuxtLink>
</template>

<style scoped>
.article-card {
  contain: paint;
  position: relative;
  margin: 1rem 0;
  border-radius: 0.8rem;
  color: var(--c-text);
  animation: float-in 0.2s var(--delay, 0s) backwards;
}

.article-card:hover {
  border-color: var(--c-primary-soft);
  box-shadow: var(--box-shadow-2);
}

.article-card > article {
  display: grid;
  gap: 0.5rem;
  padding: 0.95rem 1.15rem;
}

.article-title {
  font-size: 1.2em;
  font-weight: 700;
  line-height: 1.35;
  color: var(--c-text);
}

.article-descr {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  font-size: 0.9em;
  line-height: 1.55;
  color: var(--c-text-2);
}

.article-info {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45em clamp(1em, 3%, 1.45em);
  font-size: 0.8em;
  color: var(--c-text-2);
}

.article-info > span {
  display: inline-flex;
  align-items: center;
  gap: 0.22em;
}

.pinned-tag,
.updated-date {
  color: var(--c-primary);
}

.article-cover {
  position: absolute;
  opacity: 0.82;
  inset-inline-end: 0;
  top: 0;
  width: min(340px, 50%);
  height: 100%;
  margin: 0;
  mask-image: linear-gradient(to var(--end), transparent, #fff 52%);
  transition: all 0.2s;
  object-fit: cover;
}

.article-card:hover .article-cover {
  opacity: 1;
}

.article-cover + article {
  position: relative;
  width: 65%;
  text-shadow: 0 0 0.5rem var(--ld-bg-card), 0 0 1rem var(--ld-bg-card);
}

@media (max-width: 768px) {
  .article-cover {
    position: static;
    width: 100%;
    height: auto;
    max-width: none;
    max-height: 220px;
    aspect-ratio: 2.35;
    margin-bottom: -10%;
    mask-image: linear-gradient(#fff 50%, transparent);
  }

  .article-cover + article {
    width: auto;
  }

  .article-cover + article > .article-title {
    text-shadow: var(--text-shadow-black);
    color: #fff;
  }
}
</style>
