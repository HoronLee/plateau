<script setup lang="ts">
const props = defineProps<{
  text?: string
  tip?: string
  copy?: boolean
}>()

const copied = ref(false)
const contentRef = ref<HTMLElement | null>(null)

async function handleAction() {
  if (!props.copy || !import.meta.client) return
  const value = props.text || contentRef.value?.textContent?.trim() || ''
  if (!value) return
  await navigator.clipboard.writeText(value)
  copied.value = true
  setTimeout(() => {
    copied.value = false
  }, 1600)
}
</script>

<template>
  <span
    ref="contentRef"
    class="mdc-tip"
    :title="copied ? '已复制' : (tip || (copy ? '点击复制' : undefined))"
    :tabindex="copy ? 0 : undefined"
    @click="handleAction"
    @keydown.enter.prevent="handleAction"
  >
    <slot>{{ text }}</slot>
    <BlogIcon v-if="copy" :name="copied ? 'tabler:check' : 'tabler:copy'" class="mdc-tip-icon" />
  </span>
</template>

<style scoped>
.mdc-tip {
  text-decoration: underline dashed var(--c-text-3);
  text-underline-offset: 4px;
  cursor: help;
}

.mdc-tip-icon {
  margin-inline-start: 0.2em;
  font-size: 0.92em;
  color: var(--c-primary);
}
</style>
