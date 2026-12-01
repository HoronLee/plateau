<script setup lang="ts">
defineOptions({ inheritAttrs: false })

const props = defineProps<{
  language?: string
  filename?: string
  code?: string
  class?: string
  style?: string | Record<string, unknown>
}>()

const preRef = ref<HTMLElement | null>(null)
const copied = ref(false)

const displayLang = computed(() => {
  if (props.filename) return props.filename
  if (props.language) return props.language
  const match = props.class?.match(/language-([a-z0-9_+-]+)/i)
  return match?.[1] || ''
})

async function handleCopy() {
  if (!import.meta.client) return
  const text = props.code || preRef.value?.textContent || ''
  if (!text) return
  await navigator.clipboard.writeText(text)
  copied.value = true
  setTimeout(() => {
    copied.value = false
  }, 1600)
}
</script>

<template>
  <div class="mdc-codeblock">
    <div class="mdc-codeblock-bar">
      <span class="mdc-codeblock-lang">{{ displayLang || 'text' }}</span>
      <button type="button" class="mdc-codeblock-copy" @click="handleCopy">
        <BlogIcon :name="copied ? 'tabler:check' : 'tabler:copy'" />
        <span>{{ copied ? '已复制' : '复制' }}</span>
      </button>
    </div>
    <pre ref="preRef" v-bind="$attrs" :class="props.class" :style="props.style as any"><slot /></pre>
  </div>
</template>

<style scoped>
.mdc-codeblock {
  position: relative;
  margin: 1.1rem 0;
  border: 1px solid var(--c-border);
  border-radius: 0.65rem;
  overflow: hidden;
  background-color: var(--c-bg-2);
}

.mdc-codeblock-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.35rem 0.75rem;
  border-bottom: 1px solid var(--c-border);
  background-color: var(--c-bg-1);
  font-size: 0.76rem;
  color: var(--c-text-2);
}

.mdc-codeblock-lang {
  font-family: var(--font-monospace);
  text-transform: lowercase;
}

.mdc-codeblock-copy {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.15rem 0.45rem;
  border-radius: 0.35rem;
  font-size: 0.75rem;
  color: var(--c-text-2);
  transition: all 0.16s;
}

.mdc-codeblock-copy:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.mdc-codeblock :deep(pre) {
  margin: 0;
  border-radius: 0;
}
</style>
