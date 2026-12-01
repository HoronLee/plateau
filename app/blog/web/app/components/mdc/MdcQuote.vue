<script setup lang="ts">
defineProps<{
  icon?: string
}>()
</script>

<template>
  <div class="mdc-quote">
    <div class="mdc-quote-icon" aria-hidden="true">
      <BlogIcon :name="icon || 'tabler:quote'" />
    </div>
    <div class="mdc-quote-body">
      <slot />
    </div>
  </div>
</template>

<style scoped>
.mdc-quote {
  position: relative;
  margin: 1.4em 0;
  padding: 0.4em 0.8em;
  font-size: 1.08rem;
  line-height: 1.65;
  color: var(--c-text-2);
  isolation: isolate;
}

.mdc-quote-icon {
  opacity: 0.22;
  margin-bottom: -0.55em;
  font-size: 2.8rem;
  color: var(--c-primary);
  z-index: -1;
}

.mdc-quote-body :deep(p) {
  margin: 0.2em 0;
}
</style>
