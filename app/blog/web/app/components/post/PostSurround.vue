<script setup lang="ts">
import type { AdjacentPost } from '@plateau/api/plateau/blog/post/v1'

defineProps<{
  previousPost?: AdjacentPost
  nextPost?: AdjacentPost
}>()
</script>

<template>
  <nav v-if="previousPost || nextPost" class="surround-post" dir="ltr" aria-label="相邻文章导航">
    <NuxtLink
      v-if="nextPost?.slug"
      :to="`/posts/${nextPost.slug}`"
      class="surround-link"
    >
      <BlogIcon name="tabler:chevrons-left" class="surround-icon" />
      <div class="surround-text">
        <strong class="title text-creative">{{ nextPost.title }}</strong>
        <span class="hint">更新一篇</span>
      </div>
    </NuxtLink>
    <div v-else class="surround-link is-empty">
      <BlogIcon name="tabler:sparkles" class="surround-icon" />
      <div class="surround-text">
        <strong class="title text-creative">新故事即将发生</strong>
      </div>
    </div>

    <NuxtLink
      v-if="previousPost?.slug"
      :to="`/posts/${previousPost.slug}`"
      class="surround-link align-end"
    >
      <BlogIcon name="tabler:chevrons-right" class="surround-icon" />
      <div class="surround-text">
        <strong class="title text-creative">{{ previousPost.title }}</strong>
        <span class="hint">更早一篇</span>
      </div>
    </NuxtLink>
    <div v-else class="surround-link align-end is-empty">
      <BlogIcon name="tabler:flag-3" class="surround-icon" />
      <div class="surround-text">
        <strong class="title text-creative">已抵达博客尽头</strong>
      </div>
    </div>
  </nav>
</template>

<style scoped>
.surround-post {
  contain: layout;
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 1.25rem;
  margin: 2.5rem 1rem;
}

.surround-link {
  display: flex;
  align-items: center;
  gap: 0.55em;
  max-width: min(100%, 24rem);
  transition: color 0.2s;
}

.surround-link.is-empty {
  opacity: 0.4;
  user-select: none;
}

.surround-link.align-end {
  flex-direction: row-reverse;
  margin-inline-start: auto;
  text-align: end;
}

.surround-text {
  min-width: 0;
  text-wrap: balance;
  transition: transform 0.2s;
}

.surround-text .title {
  display: block;
}

.surround-text .hint {
  display: block;
  opacity: 0.6;
  font-size: 0.78rem;
}

.surround-icon {
  flex-shrink: 0;
  opacity: 0.5;
  font-size: 1.9rem;
  transition: transform 0.2s, opacity 0.2s;
}

a.surround-link:hover {
  color: var(--c-primary);
}

a.surround-link:hover .surround-text {
  transform: translateX(-0.75em);
}

a.surround-link.align-end:hover .surround-text {
  transform: translateX(0.75em);
}

a.surround-link:hover .surround-icon {
  opacity: 0.22;
  transform: scale(1.85);
}
</style>
