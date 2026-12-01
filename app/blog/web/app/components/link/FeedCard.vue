<script setup lang="ts">
import type { FriendLink } from '@plateau/api/plateau/blog/link/v1'
import { HoverCardContent, HoverCardPortal, HoverCardRoot, HoverCardTrigger } from 'reka-ui'
import { extractDomain, resolveArchIcon } from '~/utils/icons'

const props = defineProps<{
  entry: FriendLink
}>()

const displayTitle = computed(() => props.entry.title || props.entry.sitenick || props.entry.author || '友链')
const primaryLabel = computed(() => props.entry.author || props.entry.title || '博主')
const secondaryLabel = computed(() => {
  if (props.entry.sitenick && props.entry.sitenick !== primaryLabel.value) {
    return props.entry.sitenick
  }
  return props.entry.author ? (props.entry.title || '') : ''
})
const domain = computed(() => extractDomain(props.entry.siteUri))
const initial = computed(() => primaryLabel.value.slice(0, 1).toUpperCase())
</script>

<template>
  <HoverCardRoot :open-delay="180" :close-delay="120">
    <HoverCardTrigger as-child>
      <component
        :is="entry.errorNote ? 'div' : 'a'"
        :href="entry.errorNote ? undefined : entry.siteUri"
        :target="entry.errorNote ? undefined : '_blank'"
        :rel="entry.errorNote ? undefined : 'noopener noreferrer'"
        class="feed-card gradient-card"
        :data-error="entry.errorNote || undefined"
      >
        <div class="avatar" :title="entry.feedUri ? undefined : '暂无订阅源'">
          <img
            v-if="entry.avatarUri || entry.iconUri"
            class="round-cobblestone"
            :src="entry.avatarUri || entry.iconUri"
            :alt="primaryLabel"
            loading="lazy"
          >
          <div v-else class="avatar-fallback round-cobblestone">
            {{ initial }}
          </div>
          <BlogIcon v-if="!entry.feedUri" class="no-feed" name="tabler:bell-off" />
        </div>

        <div class="feed-meta">
          <span class="author">{{ primaryLabel }}</span>
          <span v-if="secondaryLabel" class="sitenick">{{ secondaryLabel }}</span>
        </div>
      </component>
    </HoverCardTrigger>

    <HoverCardPortal>
      <HoverCardContent class="feed-hover-card card" :side-offset="8" side="top" align="center">
        <div class="site-content">
          <img
            v-if="entry.iconUri || entry.avatarUri"
            class="site-icon"
            :src="entry.iconUri || entry.avatarUri"
            :alt="displayTitle"
            loading="lazy"
          >
          <div class="site-info">
            <h4 class="text-creative">{{ displayTitle }}</h4>
            <code v-if="domain" class="domain">{{ domain }}</code>
          </div>
          <div v-if="entry.archs?.length" class="arch-list">
            <span
              v-for="arch in entry.archs"
              :key="arch"
              class="arch-chip"
              :title="arch"
            >
              <BlogIcon :name="resolveArchIcon(arch)" />
            </span>
          </div>
        </div>

        <div class="desc-content">
          <div v-if="entry.establishedDate" class="watermark-date">
            {{ entry.establishedDate }}
          </div>
          <p>{{ entry.errorNote || entry.description || '这个站点还没有留下简介。' }}</p>
          <p v-if="entry.comment" class="comment-line">
            <BlogIcon name="tabler:message-dots" />
            <span>{{ entry.comment }}</span>
          </p>
        </div>
      </HoverCardContent>
    </HoverCardPortal>
  </HoverCardRoot>
</template>

<style scoped>
.feed-card {
  display: flex;
  align-items: center;
  gap: 0.55em;
  padding: 0.5em 0.65em;
  line-height: 1.35;
  transition: transform 0.2s;
  animation: float-in 0.2s var(--delay, 0s) backwards;
}

.feed-card:hover {
  transform: translateY(-2px);
}

.feed-card[data-error] {
  opacity: 0.5;
  cursor: not-allowed;
}

.avatar {
  position: relative;
  flex-shrink: 0;
}

.avatar img,
.avatar-fallback {
  display: block;
  width: 2.5rem;
  height: 2.5rem;
  box-shadow: var(--box-shadow-2);
  background-color: var(--ld-bg-card);
  object-fit: cover;
}

.avatar-fallback {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-weight: 700;
  color: #fff;
}

.no-feed {
  position: absolute;
  inset-inline-end: -0.35em;
  bottom: -0.1em;
  opacity: 0.65;
  font-size: 0.82em;
}

.feed-meta {
  display: grid;
  min-width: 0;
}

.author {
  overflow: hidden;
  font-weight: 500;
  color: var(--c-text-1);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.sitenick {
  overflow: hidden;
  opacity: 0.48;
  font-size: 0.8em;
  white-space: nowrap;
  text-overflow: ellipsis;
}

:global(.feed-hover-card) {
  overflow: hidden;
  width: min(20rem, 88vw);
  padding: 0;
  box-shadow: var(--box-shadow-3);
  z-index: 260;
}

:global(.feed-hover-card .site-content) {
  display: flex;
  align-items: center;
  gap: 0.55em;
  padding: 0.65em 0.95em;
}

:global(.feed-hover-card .site-icon) {
  flex-shrink: 0;
  width: 1.6rem;
  height: 1.6rem;
  border-radius: 4px;
  object-fit: contain;
}

:global(.feed-hover-card .site-info) {
  flex: 1;
  min-width: 0;
}

:global(.feed-hover-card .site-info h4) {
  overflow: hidden;
  font-size: 0.95rem;
  color: var(--c-text);
  white-space: nowrap;
  text-overflow: ellipsis;
}

:global(.feed-hover-card .domain) {
  font-size: 0.78rem;
  color: var(--c-text-3);
}

:global(.feed-hover-card .arch-list) {
  display: flex;
  gap: 0.35rem;
  font-size: 1rem;
  color: var(--c-text-2);
}

:global(.feed-hover-card .desc-content) {
  position: relative;
  overflow: hidden;
  padding: 0.65em 0.95em;
  border-top: 1px solid var(--c-border);
  background-color: var(--c-bg-1);
  font-size: 0.84rem;
  line-height: 1.55;
  color: var(--c-text-2);
}

:global(.feed-hover-card .comment-line) {
  display: flex;
  align-items: center;
  gap: 0.3rem;
  margin-top: 0.45em;
  font-size: 0.8rem;
  color: var(--c-text-3);
}

:global(.feed-hover-card .watermark-date) {
  position: absolute;
  opacity: 0.08;
  inset-inline-end: -0.05em;
  bottom: -0.25em;
  font-size: 2.6em;
  font-weight: 800;
  white-space: nowrap;
  pointer-events: none;
}
</style>
