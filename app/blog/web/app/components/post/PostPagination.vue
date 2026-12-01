<script setup lang="ts">
const props = defineProps<{
  page: number
  pageSize: number
  totalSize?: string | number
}>()

const emit = defineEmits<{
  change: [page: number]
}>()

const totalPages = computed(() => {
  const total = Number(props.totalSize || 0)
  if (!total || props.pageSize <= 0) return 1
  return Math.max(1, Math.ceil(total / props.pageSize))
})
</script>

<template>
  <nav v-if="totalPages > 1" class="pagination-bar" aria-label="分页导航">
    <button
      type="button"
      class="btn btn-sm"
      :disabled="page <= 1"
      @click="emit('change', page - 1)"
    >
      <BlogIcon name="tabler:chevron-left" />
      <span>上一页</span>
    </button>

    <span class="pagination-status">
      第 <strong>{{ page }}</strong> / {{ totalPages }} 页
    </span>

    <button
      type="button"
      class="btn btn-sm"
      :disabled="page >= totalPages"
      @click="emit('change', page + 1)"
    >
      <span>下一页</span>
      <BlogIcon name="tabler:chevron-right" />
    </button>
  </nav>
</template>

<style scoped>
.pagination-bar {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 1rem;
  margin: 1.75rem 0 0.75rem;
}

.pagination-status {
  font-size: 0.85rem;
  color: var(--c-text-2);
}
</style>
