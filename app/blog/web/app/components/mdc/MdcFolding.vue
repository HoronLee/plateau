<script setup lang="ts">
defineProps<{
  title?: string
  open?: boolean
}>()
</script>

<template>
  <details class="mdc-folding" :open="open">
    <summary>
      <span class="mdc-folding-title">
        <slot name="title">{{ title || '展开详情' }}</slot>
      </span>
      <span class="mdc-folding-hint" aria-hidden="true" />
    </summary>
    <div class="mdc-folding-content">
      <slot />
    </div>
  </details>
</template>

<style scoped>
.mdc-folding {
  margin: 1em 0;
  border: 1px solid var(--c-border);
  border-radius: 0.6em;
  background-color: var(--c-bg-2);
  font-size: 0.92em;
}

.mdc-folding > summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75em;
  padding: 0.6em 0.9em;
  color: var(--c-text-2);
  list-style: none;
  cursor: pointer;
  user-select: none;
  transition: color 0.18s;
}

.mdc-folding > summary::-webkit-details-marker {
  display: none;
}

.mdc-folding > summary:hover {
  color: var(--c-text);
}

.mdc-folding-hint::before {
  content: "展开";
  font-size: 0.82em;
  color: var(--c-text-3);
}

.mdc-folding[open] > summary {
  border-bottom: 1px solid var(--c-border);
  font-weight: 600;
  color: var(--c-text);
}

.mdc-folding[open] .mdc-folding-hint::before {
  content: "收起";
}

.mdc-folding-content {
  padding: 0.65em 0.9em;
}
</style>
