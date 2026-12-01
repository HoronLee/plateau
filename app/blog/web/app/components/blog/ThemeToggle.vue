<script setup lang="ts">
const { preference, setPreference } = useBlogTheme()

const themes = [
  { key: 'light' as const, icon: 'tabler:sun', tip: '浅色模式' },
  { key: 'system' as const, icon: 'tabler:device-desktop', tip: '跟随系统' },
  { key: 'dark' as const, icon: 'tabler:moon', tip: '深色模式' },
]
</script>

<template>
  <div class="theme-toggle" role="group" aria-label="切换主题配色">
    <button
      v-for="item in themes"
      :key="item.key"
      type="button"
      :title="item.tip"
      :aria-label="item.tip"
      :class="{ active: preference === item.key }"
      @click="setPreference(item.key)"
    >
      <BlogIcon :name="item.icon" />
    </button>
  </div>
</template>

<style scoped>
.theme-toggle {
  display: flex;
  gap: 3px;
  width: fit-content;
  margin: 0 auto;
  padding: 2px;
  border: 1px solid var(--c-border);
  border-radius: 1rem;
  background-color: var(--c-bg-2);
}

.theme-toggle > button {
  display: grid;
  place-items: center;
  padding: 4px 0.95rem;
  border-radius: 1rem;
  color: var(--c-text-2);
  transition: all 0.12s;
}

.theme-toggle > button:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-text-1);
}

.theme-toggle > button.active {
  box-shadow: var(--box-shadow-2);
  background-color: var(--ld-bg-card);
  color: var(--c-text-1);
  cursor: default;
}
</style>
