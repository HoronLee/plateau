<script setup lang="ts">
const props = defineProps<{
  tabs?: string[] | string
  center?: boolean
  active?: string | number
}>()

const normalizedTabs = computed<string[]>(() => {
  if (Array.isArray(props.tabs)) return props.tabs.map(String)
  if (typeof props.tabs === 'string') {
    try {
      const parsed = JSON.parse(props.tabs)
      if (Array.isArray(parsed)) return parsed.map(String)
    } catch {
      return props.tabs.split(',').map(s => s.trim()).filter(Boolean)
    }
  }
  return []
})

const activeTab = ref(Number(props.active) || 1)
</script>

<template>
  <div class="mdc-tabs-wrap" :class="{ center }">
    <div v-if="normalizedTabs.length" class="mdc-tabs-bar" role="tablist">
      <button
        v-for="(label, idx) in normalizedTabs"
        :key="idx"
        type="button"
        role="tab"
        :aria-selected="activeTab === idx + 1"
        :class="{ active: activeTab === idx + 1 }"
        @click="activeTab = idx + 1"
      >
        {{ label }}
      </button>
    </div>
    <template v-if="normalizedTabs.length">
      <div
        v-for="idx in normalizedTabs.length"
        v-show="activeTab === idx"
        :key="idx"
        class="mdc-tab-panel"
      >
        <slot :name="`tab${idx}`" />
      </div>
    </template>
    <div v-else class="mdc-tab-panel">
      <slot />
    </div>
  </div>
</template>

<style scoped>
.mdc-tabs-wrap {
  margin: 1.1em 0;
}

.mdc-tabs-wrap.center {
  width: fit-content;
  max-width: 100%;
  margin-inline: auto;
}

.mdc-tabs-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4em;
  padding-bottom: 0.45em;
  border-bottom: 1px solid var(--c-border);
  font-size: 0.88em;
}

.mdc-tabs-bar button {
  padding: 0.32em 0.72em;
  border-radius: 0.45em;
  color: var(--c-text-2);
  transition: all 0.16s;
}

.mdc-tabs-bar button:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.mdc-tabs-bar button.active {
  box-shadow: var(--box-shadow-1);
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.mdc-tab-panel {
  margin-top: 0.75em;
}
</style>
