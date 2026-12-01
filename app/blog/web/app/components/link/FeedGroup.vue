<script setup lang="ts">
import type { FriendLink, LinkGroup } from '@plateau/api/plateau/blog/link/v1'

const props = defineProps<{
  group?: LinkGroup
  entries: FriendLink[]
}>()

const route = useRoute()
const displayEntries = ref<FriendLink[]>([...props.entries])

watch(() => props.entries, (next) => {
  displayEntries.value = [...next]
})

function shuffleArray(list: FriendLink[]): FriendLink[] {
  const copy = [...list]
  for (let i = copy.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    const tmp = copy[i]!
    copy[i] = copy[j]!
    copy[j] = tmp
  }
  return copy
}

function getCardDelay(entry: FriendLink): string {
  const seed = entry.siteUri || entry.friendLinkId || ''
  let hash = 0
  for (const ch of seed) {
    hash = (hash * 31 + ch.charCodeAt(0)) % 1000
  }
  return `${(hash / 2500).toFixed(3)}s`
}

function shuffleEntries() {
  displayEntries.value = shuffleArray(displayEntries.value)
}

function restoreEntries() {
  displayEntries.value = [...props.entries]
}

onMounted(() => {
  if (props.group?.randomInGroup && route.query.shuffle !== 'false') {
    shuffleEntries()
  }
})
</script>

<template>
  <section class="feed-group">
    <h2 v-if="group?.title" class="feed-title">
      <button
        v-if="group.randomInGroup"
        type="button"
        title="点击随机洗牌，按住 Alt/Meta 点击恢复原始顺序"
        @click.exact="shuffleEntries"
        @click.alt="restoreEntries"
        @click.meta="restoreEntries"
      >
        {{ group.title }}
      </button>
      <span v-else>{{ group.title }}</span>
    </h2>

    <p v-if="group?.description" class="feed-desc">
      {{ group.description }}
    </p>

    <TransitionGroup tag="menu" class="feed-list" name="float-in">
      <li
        v-for="entry in displayEntries"
        :key="entry.friendLinkId || entry.siteUri"
        :style="{ '--delay': getCardDelay(entry) }"
      >
        <LinkFeedCard :entry="entry" />
      </li>
    </TransitionGroup>
  </section>
</template>

<style scoped>
.feed-group {
  container-type: inline-size;
  margin: 2em 1em;
}

.feed-title {
  contain: layout;
  position: sticky;
  opacity: 0.5;
  top: 0;
  margin-bottom: -0.28em;
  mask-image: linear-gradient(#fff 50%, transparent);
  font-family: var(--font-stroke-free);
  font-size: clamp(2.8rem, 8vw, 4.5rem);
  font-weight: 800;
  line-height: 1;
  text-align: center;
  color: transparent;
  transition: color 0.2s;
  -webkit-text-stroke: 1px var(--c-text-3);
}

.feed-group:hover > .feed-title,
.feed-title::selection {
  color: var(--c-text-3);
}

.feed-desc {
  margin-top: 0.25rem;
  text-align: center;
  color: var(--c-text-2);
}

.feed-list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(12.5em, 1fr));
  gap: 0.35em 0.55em;
  overflow: clip;
  overflow-clip-margin: 0.5rem;
  margin: 1em auto;
}

@container (max-width: 528px) {
  .feed-list {
    grid-template-columns: repeat(auto-fill, minmax(6.2em, 1fr));
    font-size: 0.9em;
  }

  .feed-list :deep(.feed-card) {
    flex-direction: column;
    text-align: center;
  }
}

.float-in-move {
  transition: transform 0.28s ease;
  pointer-events: none;
}
</style>
