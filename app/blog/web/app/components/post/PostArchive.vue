<script setup lang="ts">
import type { PostSummary } from '@plateau/api/plateau/blog/post/v1'
import { formatDate, formatMonthDay } from '~/utils/format'
import { resolveCategoryIcon } from '~/utils/icons'

const props = withDefaults(defineProps<{
  post: PostSummary
  useUpdated?: boolean
  showCategory?: boolean
}>(), {
  useUpdated: false,
  showCategory: true,
})

const mainDate = computed(() =>
  props.useUpdated
    ? (props.post.updateTime || props.post.publishTime)
    : (props.post.publishTime || props.post.updateTime),
)

const secondaryPublishDate = computed(() => {
  if (!props.useUpdated || !props.post.publishTime || !props.post.updateTime) return ''
  const pub = formatDate(props.post.publishTime)
  const upd = formatDate(props.post.updateTime)
  if (!pub || pub === upd) return ''
  return pub.slice(0, 4) === upd.slice(0, 4) ? pub.slice(5) : pub
})
</script>

<template>
  <li class="article-item">
    <time class="dim-hover item-date">{{ formatMonthDay(mainDate) }}</time>

    <div class="gradient-card">
      <NuxtLink :to="`/posts/${post.slug}`" :title="post.summary || post.title" class="article-link">
        <span class="article-title">
          <BlogIcon
            v-if="showCategory && post.category?.displayName"
            :name="resolveCategoryIcon(post.category.displayName || post.category.slug)"
            class="cat-icon"
          />
          <span>{{ post.title }}</span>
        </span>

        <time v-if="secondaryPublishDate" class="dim-hover info">
          {{ secondaryPublishDate }}
        </time>

        <ul v-if="post.tags?.length" class="dim-hover info tag-list">
          <li v-for="tag in post.tags" :key="tag.tagId || tag.slug">
            {{ tag.displayName }}
          </li>
        </ul>
      </NuxtLink>
    </div>
  </li>
</template>

<style scoped>
.article-item {
  display: flex;
  align-items: center;
  column-gap: 0.55em;
  min-width: 0;
  margin: var(--archive-item-gap, 0.18em) 0;
  animation: float-in 0.2s var(--delay, 0s) backwards;
}

@media (max-width: 768px) {
  .article-item {
    font-size: 0.92em;
  }
}

.item-date {
  flex-shrink: 0;
  font-variant-numeric: tabular-nums;
  font-size: 0.88em;
}

.dim-hover {
  opacity: 0.42;
  transition: opacity 0.2s;
}

.info {
  font-size: 0.8em;
}

.article-item:hover .article-title,
.article-item:focus-within .article-title {
  color: var(--c-text);
}

.article-item:hover .dim-hover,
.article-item:focus-within .dim-hover {
  opacity: 1;
}

.gradient-card {
  flex-grow: 1;
  min-width: 0;
}

.article-link {
  display: flex;
  align-items: baseline;
  gap: 0.9em;
  overflow-x: auto;
  padding: 0.32em 0.65em;
  white-space: nowrap;
  scrollbar-width: none;
}

.article-link::-webkit-scrollbar {
  display: none;
}

.article-title {
  display: inline-flex;
  align-items: center;
  gap: 0.32em;
  color: var(--c-text-1);
  transition: color 0.16s;
}

.cat-icon {
  opacity: 0.72;
}

.tag-list {
  display: flex;
  flex-wrap: nowrap;
  gap: 0.45em;
  margin-inline-start: auto;
}

.tag-list::before {
  content: "#";
  opacity: 0.5;
}
</style>
