<script setup lang="ts">
const props = withDefaults(defineProps<{
  src: string
  alt?: string
  caption?: string
  width?: string | number
  height?: string | number
  zoom?: boolean
}>(), {
  zoom: true,
})

const { openLightbox } = useBlogLayoutState()

const safeSrc = computed(() => {
  const value = props.src?.trim() || ''
  if (/^(?:https?:\/\/|\/)/i.test(value)) return value
  return ''
})

function handleZoom() {
  if (!props.zoom || !safeSrc.value) return
  openLightbox(safeSrc.value, props.caption || props.alt)
}
</script>

<template>
  <figure v-if="safeSrc" class="mdc-pic">
    <img
      :src="safeSrc"
      :alt="alt || caption || ''"
      :width="width"
      :height="height"
      loading="lazy"
      class="image"
      :class="{ zoomable: zoom }"
      @click="handleZoom"
    >
    <figcaption v-if="caption || $slots.caption">
      <slot name="caption">{{ caption }}</slot>
    </figcaption>
  </figure>
</template>

<style scoped>
.mdc-pic {
  margin: 1.25rem auto;
  text-align: center;
}

.mdc-pic .image.zoomable {
  cursor: zoom-in;
  transition: transform 0.2s ease;
}

.mdc-pic figcaption {
  margin-top: 0.45em;
  font-size: 0.82em;
  color: var(--c-text-2);
}
</style>
