<script setup lang="ts">
import type { PostSummary } from '@plateau/api/plateau/blog/post/v1'
import { formatDate } from '~/utils/format'

defineProps<{
  list: PostSummary[]
}>()

const trackEl = ref<HTMLElement | null>(null)

function scrollByStep(dir: -1 | 1) {
  const el = trackEl.value
  if (!el) return
  const step = Math.max(240, Math.round(el.clientWidth * 0.65))
  el.scrollBy({ left: dir * step, behavior: 'smooth' })
}

function handleWheel(ev: WheelEvent) {
  const el = trackEl.value
  if (!el) return
  const delta = ev.deltaX + (ev.shiftKey ? ev.deltaY : 0)
  if (Math.abs(delta) < 12) return
  ev.preventDefault()
  el.scrollLeft += delta
}
</script>

<template>
  <section v-if="list.length" class="z-slide" aria-label="精选文章">
    <div class="z-slide-header">
      <span class="title text-creative">精选文章</span>
      <div class="at-slide-hover">
        <BlogIcon name="tabler:mouse" />
        <span>按住 Shift 横向滚动</span>
      </div>
    </div>

    <div class="z-slide-body" dir="ltr">
      <div ref="trackEl" class="slide-list" @wheel="handleWheel">
        <NuxtLink
          v-for="(post, idx) in list"
          :key="post.postId || post.slug || idx"
          :to="`/posts/${post.slug}`"
          :title="post.summary || post.title"
          class="slide-item"
        >
          <img
            v-if="post.coverUri"
            :src="post.coverUri"
            :alt="post.title || ''"
            class="cover"
            loading="lazy"
          >
          <div v-else class="cover cover-fallback" :style="{ '--fallback-hue': `${(idx * 47 + 205) % 360}deg` }">
            <BlogIcon name="tabler:sparkles" />
          </div>

          <div class="stable-info text-creative">
            {{ post.title }}
          </div>

          <div class="hover-info">
            <div class="title text-creative">
              {{ post.title }}
            </div>
            <time v-if="post.publishTime || post.updateTime" class="desc">
              {{ formatDate(post.publishTime || post.updateTime) }}
            </time>
          </div>
        </NuxtLink>
      </div>

      <button
        v-if="list.length > 2"
        type="button"
        class="carousel-action prev at-slide-hover"
        aria-label="向左滚动"
        @click="scrollByStep(-1)"
      >
        <BlogIcon name="tabler:chevron-left" />
      </button>

      <button
        v-if="list.length > 2"
        type="button"
        class="carousel-action next at-slide-hover"
        aria-label="向右滚动"
        @click="scrollByStep(1)"
      >
        <BlogIcon name="tabler:chevron-right" />
      </button>
    </div>
  </section>
</template>

<style scoped>
.z-slide {
  margin: 0.85rem 1rem 1.25rem;
}

.at-slide-hover {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  opacity: 0;
  font-size: 0.82rem;
  transition: opacity 0.2s;
}

.z-slide:hover .at-slide-hover,
.z-slide:focus-within .at-slide-hover {
  opacity: 1;
}

.z-slide-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  height: 2.9rem;
  margin-bottom: -0.2rem;
  mask-image: linear-gradient(#fff, transparent);
  color: var(--c-text-3);
}

.z-slide-header > .title {
  font-size: 2.75rem;
  font-weight: 800;
  line-height: 1;
}

.z-slide-body {
  --fadeout-width: 1.25rem;

  position: relative;
  overflow: hidden;
  padding: 2px 0;
  mask-image: linear-gradient(
    to right,
    transparent,
    #fff var(--fadeout-width),
    #fff calc(100% - var(--fadeout-width)),
    transparent
  );
  user-select: none;
}

.slide-list {
  display: flex;
  gap: 0.65rem;
  overflow-x: auto;
  padding: 0.15rem 0.5rem;
  scroll-snap-type: x mandatory;
  scrollbar-width: none;
}

.slide-list::-webkit-scrollbar {
  display: none;
}

.carousel-action {
  position: absolute;
  top: 50%;
  display: grid;
  place-items: center;
  width: 2rem;
  height: 2.6rem;
  border: 1px solid var(--c-border);
  border-radius: 0.5rem;
  background-color: var(--ld-bg-blur);
  backdrop-filter: blur(8px);
  font-size: 1.25rem;
  color: var(--c-text-1);
  transform: translateY(-50%);
  transition: all 0.2s;
}

.carousel-action:hover {
  border-color: var(--c-primary);
  color: var(--c-primary);
}

.carousel-action.prev {
  inset-inline-start: 0.65rem;
}

.carousel-action.next {
  inset-inline-end: 0.65rem;
}

.slide-item {
  contain: paint;
  flex-shrink: 0;
  position: relative;
  width: max(13rem, 30%);
  max-width: 82%;
  aspect-ratio: 1.77;
  border: 1px solid var(--c-border);
  border-radius: 0.6rem;
  scroll-snap-align: start;
}

.slide-item > .cover {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.cover-fallback {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, hsl(var(--fallback-hue, 220deg) 65% 38%), hsl(calc(var(--fallback-hue, 220deg) + 42deg) 70% 24%));
  font-size: 2.2rem;
  color: rgb(255 255 255 / 38%);
}

.stable-info,
.hover-info {
  position: absolute;
  text-align: center;
  text-shadow: var(--text-shadow-black);
  color: #fff;
  transition: opacity 0.2s;
}

.stable-info {
  overflow: hidden;
  bottom: 0;
  width: 100%;
  padding: 0.5em 0.7em;
  background-image: linear-gradient(transparent, rgb(0 0 0 / 25%), rgb(0 0 0 / 55%));
  font-size: 0.9rem;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.hover-info {
  display: grid;
  align-content: center;
  gap: 0.3rem;
  opacity: 0;
  inset: 0;
  padding: 0.9em;
  background-color: rgb(0 0 0 / 32%);
  backdrop-filter: brightness(0.8) saturate(6) blur(1.4em);
}

.hover-info > .title {
  font-size: 0.95rem;
  text-wrap: balance;
}

.hover-info > .desc {
  opacity: 0.72;
  font-size: 0.78em;
}

.slide-item:hover .stable-info,
.slide-item:focus-within .stable-info {
  opacity: 0;
}

.slide-item:hover .hover-info,
.slide-item:focus-within .hover-info {
  opacity: 1;
}
</style>
