<script setup lang="ts">
withDefaults(defineProps<{
  title?: string
  icon?: string
  card?: boolean
  dim?: boolean
}>(), {
  card: true,
  dim: false,
})
</script>

<template>
  <section class="blog-widget" :class="{ dim }">
    <header v-if="title || $slots.title" class="widget-title text-creative">
      <BlogIcon v-if="icon" :name="icon" />
      <slot name="title">
        <span>{{ title }}</span>
      </slot>
      <div v-if="$slots.extra" class="widget-extra">
        <slot name="extra" />
      </div>
    </header>

    <div class="widget-body" :class="{ 'with-bg': card }">
      <slot />
    </div>
  </section>
</template>

<style scoped>
.blog-widget {
  margin: 0.5rem 0;
  font-size: 0.9em;
}

.blog-widget.dim {
  opacity: 0.45;
  transition: opacity 0.2s;
}

#blog-aside:hover .blog-widget.dim {
  opacity: 1;
}

.widget-title {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  margin: 0.45rem 0.3rem;
  color: var(--c-text-2);
}

.widget-extra {
  margin-inline-start: auto;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
}

.widget-body {
  padding: 0.2rem 0.4rem;
  border-radius: 0.7rem;
}

.widget-body.with-bg {
  padding: 0.65rem 0.85rem;
  border: 1px solid var(--c-border);
  background-color: var(--c-bg-2);
}
</style>
