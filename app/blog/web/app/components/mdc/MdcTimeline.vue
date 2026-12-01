<script setup lang="ts">
import type { VNode } from 'vue'

const slots = defineSlots<{
  default?: () => VNode[]
}>()

const captionPattern = /^\{(?<caption>.+)\}$/

function extractNodeText(node: VNode): string {
  if (typeof node.children === 'string') return node.children.trim()
  if (Array.isArray(node.children)) {
    return node.children.map(child => (typeof child === 'string' ? child : extractNodeText(child as VNode))).join('').trim()
  }
  if (node.children && typeof node.children === 'object' && 'default' in node.children) {
    const fn = (node.children as { default?: () => VNode[] }).default
    if (typeof fn === 'function') {
      return fn().map(extractNodeText).join('').trim()
    }
  }
  return ''
}

const entries = computed(() => {
  const rawNodes = slots.default?.() ?? []
  return rawNodes.map((node) => {
    const text = extractNodeText(node)
    const match = text.match(captionPattern)
    if (match?.groups?.caption) {
      return { kind: 'caption' as const, caption: match.groups.caption, node }
    }
    return { kind: 'body' as const, caption: '', node }
  })
})
</script>

<template>
  <dl class="mdc-timeline">
    <template v-for="(item, idx) in entries" :key="idx">
      <dt v-if="item.kind === 'caption'" class="mdc-timeline-caption">
        {{ item.caption }}
      </dt>
      <dd v-else class="mdc-timeline-body card">
        <component :is="() => item.node" />
      </dd>
    </template>
  </dl>
</template>

<style scoped>
.mdc-timeline {
  position: relative;
  margin: 1.2em 0;
  padding-inline-start: 1.5em;
  font-size: 0.92em;
}

.mdc-timeline::before {
  content: "";
  position: absolute;
  inset: 0.45em auto 0.45em 0.42em;
  width: 2.5px;
  border-radius: 99px;
  background-color: var(--c-border);
}

.mdc-timeline-caption {
  position: relative;
  margin-top: 0.6em;
  font-size: 0.84em;
  font-weight: 600;
  color: var(--c-text-2);
}

.mdc-timeline-caption::before {
  content: "";
  position: absolute;
  inset-inline-start: -1.35em;
  top: 0.35em;
  width: 0.65em;
  height: 0.65em;
  border-radius: 50%;
  background-color: var(--c-primary);
}

.mdc-timeline-body {
  width: fit-content;
  max-width: 100%;
  margin: 0.35em 0 0.9em;
  padding: 0.45em 0.9em;
}

.mdc-timeline-body :deep(p) {
  margin: 0.2em 0;
}
</style>
