<script setup lang="ts">
import type { Site } from '@plateau/api/plateau/blog/site/v1'

const props = withDefaults(defineProps<{
  site?: Site
  tag?: string
}>(), {
  tag: 'div',
})

const emit = defineEmits<{
  navigate: []
}>()

const titleChars = computed(() => Array.from(props.site?.title || 'Plateau Blog'))
const initial = computed(() => (props.site?.title || 'P').slice(0, 1).toUpperCase())
</script>

<template>
  <NuxtLink to="/" class="blog-header" @click="emit('navigate')">
    <img
      v-if="site?.logoUri"
      :src="site.logoUri"
      :alt="site.title || ''"
      class="blog-logo round-cobblestone circle"
    >
    <div v-else class="blog-logo blog-logo-fallback round-cobblestone circle">
      {{ initial }}
    </div>

    <div class="blog-text">
      <component :is="tag" class="header-title text-creative">
        <span
          v-for="(char, idx) in titleChars"
          :key="idx"
          class="split-char"
          :style="{ '--delay': `${((idx + 1) * 0.1).toFixed(2)}s` }"
          v-text="char"
        />
      </component>

      <div v-if="site?.subtitle" class="header-subtitle">
        {{ site.subtitle }}
      </div>
    </div>
  </NuxtLink>
</template>

<style scoped>
.blog-header {
  contain: layout;
  position: relative;
  display: flex;
  align-items: center;
  gap: 0.65em;
  margin: clamp(0.85rem, 1.5rem, 4vh) 1rem min(0.85rem, 4vh);
  line-height: 1.35;
  color: var(--c-text);
  user-select: none;
}

.blog-logo {
  flex-shrink: 0;
  width: 2.9rem;
  height: 2.9rem;
  object-fit: cover;
}

.blog-logo.circle {
  box-shadow: var(--box-shadow-1), var(--box-shadow-3);
}

.blog-logo-fallback {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-size: 1.25rem;
  font-weight: 700;
  color: #fff;
}

.blog-text {
  min-width: 0;
}

.header-title {
  overflow: hidden;
  font-size: 1.35em;
  font-synthesis: none;
  font-variation-settings: "wght" 650, "BEVL" 100;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.header-title > .split-char {
  display: inline-block;
  animation: 3.14s infinite alternate vf-weight, 2.72s infinite alternate vf-bevel;
  animation-delay: var(--delay);
  animation-play-state: paused;
}

.blog-header:hover .split-char {
  animation-play-state: running;
}

.header-subtitle {
  overflow: hidden;
  opacity: 0.55;
  font-size: 0.75em;
  white-space: nowrap;
  text-overflow: ellipsis;
}

@keyframes vf-weight {
  0% {
    font-weight: 650;
  }
  38.2% {
    font-weight: 350;
  }
  100% {
    font-weight: 850;
  }
}

@keyframes vf-bevel {
  from {
    font-variation-settings: "BEVL" 100;
  }
  to {
    font-variation-settings: "BEVL" 1;
  }
}
</style>
