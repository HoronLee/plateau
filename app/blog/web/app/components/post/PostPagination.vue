<script setup lang="ts">
import { getPaginationIndicator } from '~/utils/icons'

const props = withDefaults(defineProps<{
  page: number
  pageSize: number
  totalSize?: string | number
  sticky?: boolean
}>(), {
  sticky: true,
})

const emit = defineEmits<{
  change: [page: number]
}>()

const totalPages = computed(() => {
  const total = Number(props.totalSize || 0)
  if (!total || props.pageSize <= 0) return 1
  return Math.max(1, Math.ceil(total / props.pageSize))
})

const pageArr = computed(() => getPaginationIndicator(props.page, totalPages.value, 2))
const anchorEl = ref<HTMLElement | null>(null)
const expand = ref(false)

let observer: IntersectionObserver | null = null

onMounted(() => {
  if (!anchorEl.value || typeof IntersectionObserver === 'undefined') return
  observer = new IntersectionObserver(
    (entries) => {
      expand.value = Boolean(entries[0]?.isIntersecting)
    },
    { threshold: 0.05 },
  )
  observer.observe(anchorEl.value)
})

onBeforeUnmount(() => {
  observer?.disconnect()
})
</script>

<template>
  <template v-if="totalPages > 1">
    <nav
      class="pagination"
      :class="{ sticky, expand }"
      :aria-label="`第 ${page} 页，共 ${totalPages} 页`"
      :style="{ '--collapsed-width': `${pageArr.length * 2.4 + 6}em` }"
    >
      <button
        type="button"
        class="pagination-button"
        :disabled="page <= 1"
        aria-label="上一页"
        @click="emit('change', page - 1)"
      >
        <BlogIcon name="tabler:arrow-left" />
      </button>

      <template v-for="(item, idx) in pageArr" :key="idx">
        <button
          v-if="Number.isFinite(item)"
          type="button"
          class="pagination-num"
          :class="{ active: item === page }"
          :aria-label="`第 ${item} 页`"
          @click="emit('change', item)"
        >
          {{ item }}
        </button>
        <button v-else type="button" disabled class="pagination-num">
          …
        </button>
      </template>

      <button
        type="button"
        class="pagination-button"
        :disabled="page >= totalPages"
        aria-label="下一页"
        @click="emit('change', page + 1)"
      >
        <BlogIcon name="tabler:arrow-right" />
      </button>
    </nav>
    <div ref="anchorEl" class="pagination-anchor" />
  </template>
</template>

<style scoped>
.pagination {
  display: flex;
  align-items: stretch;
  max-width: 100%;
  margin: 1.25rem auto 0.5rem;
  border: 1px solid var(--c-border);
  border-radius: 0.55rem;
  box-shadow: var(--box-shadow-1);
  background-color: var(--ld-bg-card);
  font-variant-numeric: tabular-nums;
  transition: max-width 0.22s var(--max-bezier-to-full);
  z-index: 20;
}

.pagination.sticky {
  position: sticky;
  bottom: min(1.8em, 4%);
}

.pagination.sticky:not(.expand) {
  max-width: var(--collapsed-width);
  transition-timing-function: var(--max-bezier-to-collapse);
}

.pagination-button {
  display: grid;
  place-items: center;
  width: 2.8em;
  height: 2.4em;
  transition: background-color 0.18s, color 0.18s;
}

.pagination-button:first-child {
  margin-inline-end: auto;
  border-radius: 0.5rem 0 0 0.5rem;
}

.pagination-button:last-child {
  margin-inline-start: auto;
  border-radius: 0 0.5rem 0.5rem 0;
}

.pagination-button:hover:not(:disabled) {
  background-color: var(--c-bg-soft);
  color: var(--c-primary);
}

.pagination-num {
  width: 2.8em;
  height: 2.4em;
  transition: background-color 0.18s, color 0.18s;
}

.pagination-num:hover:not(:disabled) {
  background-color: var(--c-border);
}

.pagination-num.active {
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.pagination-anchor {
  height: 1px;
}
</style>
