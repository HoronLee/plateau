<script setup lang="ts">
const props = defineProps<{
  code?: string
}>()

const slotRef = ref<HTMLElement | null>(null)
const svgHtml = ref('')
const renderError = ref('')
const { resolvedTheme } = useBlogTheme()

const decodedSource = computed(() => {
  if (props.code) {
    try {
      return decodeURIComponent(props.code)
    } catch {
      return props.code
    }
  }
  return slotRef.value?.textContent?.trim() || ''
})

let renderSeq = 0

async function renderDiagram() {
  if (!import.meta.client) return
  const source = decodedSource.value.trim()
  if (!source) {
    svgHtml.value = ''
    renderError.value = ''
    return
  }
  const current = ++renderSeq
  try {
    const mermaidModule = await import('mermaid')
    const mermaid = mermaidModule.default
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      theme: resolvedTheme.value === 'dark' ? 'dark' : 'default',
    })
    const id = `blog-mermaid-${Date.now()}-${current}`
    const { svg } = await mermaid.render(id, source)
    if (current === renderSeq) {
      svgHtml.value = svg
      renderError.value = ''
    }
  } catch (err) {
    if (current === renderSeq) {
      svgHtml.value = ''
      renderError.value = err instanceof Error ? err.message : 'Mermaid 语法解析失败'
    }
  }
}

onMounted(() => {
  renderDiagram()
})

watch([decodedSource, resolvedTheme], () => {
  renderDiagram()
})
</script>

<template>
  <div class="mdc-mermaid card">
    <div v-if="!props.code" ref="slotRef" class="mdc-mermaid-slot" aria-hidden="true">
      <slot />
    </div>
    <!-- Rendered strictly via mermaid.initialize({ securityLevel: 'strict' }) on client -->
    <div v-if="svgHtml" class="mdc-mermaid-svg" v-html="svgHtml" />
    <div v-else-if="renderError" class="mdc-mermaid-fallback">
      <div class="mdc-mermaid-err">{{ renderError }}</div>
      <pre><code>{{ decodedSource }}</code></pre>
    </div>
    <pre v-else class="mdc-mermaid-loading"><code>{{ decodedSource || '正在加载图表…' }}</code></pre>
  </div>
</template>

<style scoped>
.mdc-mermaid {
  margin: 1.2rem 0;
  padding: 1rem;
  overflow-x: auto;
  text-align: center;
}

.mdc-mermaid-slot {
  display: none;
}

.mdc-mermaid-svg :deep(svg) {
  max-width: 100%;
  height: auto;
}

.mdc-mermaid-fallback {
  text-align: left;
  font-size: 0.85rem;
}

.mdc-mermaid-err {
  margin-bottom: 0.5rem;
  color: var(--c-warning);
}

.mdc-mermaid-loading {
  font-size: 0.82rem;
  color: var(--c-text-3);
  text-align: left;
}
</style>
