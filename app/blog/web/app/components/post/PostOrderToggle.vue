<script setup lang="ts">
import type { Category } from '@plateau/api/plateau/blog/category/v1'
import { PopoverContent, PopoverPortal, PopoverRoot, PopoverTrigger } from 'reka-ui'
import { resolveCategoryIcon } from '~/utils/icons'

export type PostSortField = 'publish_time' | 'update_time'

const props = withDefaults(defineProps<{
  categories?: Category[]
  allowAscending?: boolean
}>(), {
  categories: () => [],
  allowAscending: true,
})

const category = defineModel<string>('category', { default: '' })
const sortBy = defineModel<PostSortField>('sortBy', { default: 'publish_time' })
const ascending = defineModel<boolean>('ascending', { default: false })

const openMenu = ref(false)

const currentCategoryLabel = computed(() => {
  if (!category.value) return '全部分类'
  const hit = props.categories.find(c => c.slug === category.value)
  return hit?.displayName || category.value
})

const sortLabel = computed(() => (sortBy.value === 'update_time' ? '更新日期' : '发布日期'))

function selectCategory(slug: string) {
  category.value = slug
  openMenu.value = false
}

function toggleSortField() {
  sortBy.value = sortBy.value === 'publish_time' ? 'update_time' : 'publish_time'
}

function toggleDirection() {
  if (!props.allowAscending) return
  ascending.value = !ascending.value
}
</script>

<template>
  <div class="order-toggle">
    <div class="order-slot">
      <slot />
    </div>

    <PopoverRoot v-if="categories.length" v-model:open="openMenu">
      <PopoverTrigger as-child>
        <button type="button" class="order-btn">
          <BlogIcon :name="resolveCategoryIcon(currentCategoryLabel === '全部分类' ? '' : currentCategoryLabel)" />
          <span>{{ currentCategoryLabel }}</span>
          <BlogIcon name="tabler:chevron-down" class="chevron" />
        </button>
      </PopoverTrigger>
      <PopoverPortal>
        <PopoverContent class="category-dropdown card" :side-offset="6" align="end">
          <button
            type="button"
            class="dropdown-item"
            :class="{ active: !category }"
            @click="selectCategory('')"
          >
            <BlogIcon :name="resolveCategoryIcon()" />
            <span>全部分类</span>
          </button>
          <button
            v-for="cat in categories"
            :key="cat.categoryId || cat.slug"
            type="button"
            class="dropdown-item"
            :class="{ active: cat.slug === category }"
            @click="selectCategory(cat.slug || '')"
          >
            <BlogIcon :name="resolveCategoryIcon(cat.displayName || cat.slug)" />
            <span>{{ cat.displayName }}</span>
            <span v-if="cat.postCount && cat.postCount !== '0'" class="item-count">{{ cat.postCount }}</span>
          </button>
        </PopoverContent>
      </PopoverPortal>
    </PopoverRoot>

    <span class="sort-controls">
      <button
        v-if="allowAscending"
        type="button"
        class="order-btn"
        :aria-label="ascending ? '当前正序，点击切换倒序' : '当前倒序，点击切换正序'"
        :title="ascending ? '正序排列' : '倒序排列'"
        @click="toggleDirection"
      >
        <BlogIcon name="tabler:sort-descending" class="toggle-direction" :class="{ ascending }" />
      </button>

      <button type="button" class="order-btn" @click="toggleSortField">
        <BlogIcon v-if="!allowAscending" name="tabler:sort-descending" />
        <span>{{ sortLabel }}</span>
      </button>
    </span>
  </div>
</template>

<style scoped>
.order-toggle {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 0.9rem;
  margin: 0.4rem 0.25rem 0.75rem;
  font-size: 0.86rem;
  color: var(--c-text-2);
}

.order-slot {
  margin-inline-end: auto;
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.order-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.25em;
  padding: 0.2em 0.35em;
  border-radius: 0.4em;
  transition: color 0.18s, background-color 0.18s;
}

.order-btn:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-primary);
}

.chevron {
  opacity: 0.55;
  font-size: 0.9em;
}

.sort-controls {
  display: inline-flex;
  align-items: center;
  gap: 0.15rem;
}

.toggle-direction {
  transition: transform 0.2s;
}

.toggle-direction.ascending {
  transform: scaleY(-1);
}

:global(.category-dropdown) {
  display: grid;
  gap: 0.15rem;
  min-width: 10.5rem;
  max-height: 18rem;
  overflow-y: auto;
  padding: 0.35rem;
  z-index: 220;
}

:global(.category-dropdown .dropdown-item) {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  width: 100%;
  padding: 0.4rem 0.65rem;
  border-radius: 0.45rem;
  font-size: 0.84rem;
  color: var(--c-text-2);
  text-align: left;
  transition: background-color 0.15s, color 0.15s;
}

:global(.category-dropdown .dropdown-item:hover),
:global(.category-dropdown .dropdown-item.active) {
  background-color: var(--c-primary-soft);
  color: var(--c-primary);
}

:global(.category-dropdown .item-count) {
  margin-inline-start: auto;
  opacity: 0.65;
  font-size: 0.74rem;
}
</style>
