<script setup lang="ts">
const props = defineProps<{
  src: string
  alt?: string
  caption?: string
  width?: string | number
  height?: string | number
}>()

const safeSrc = computed(() => {
  const value = props.src?.trim() || ''
  if (/^(?:https?:\/\/|\/)/i.test(value)) return value
  return ''
})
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

.mdc-pic figcaption {
  margin-top: 0.45em;
  font-size: 0.82em;
  color: var(--c-text-2);
}
</style>
