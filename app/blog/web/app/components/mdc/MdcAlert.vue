<script setup lang="ts">
const props = withDefaults(defineProps<{
  type?: 'tip' | 'info' | 'question' | 'warning' | 'error'
  card?: boolean
  flat?: boolean
  icon?: string
  color?: string
  title?: string
  text?: string
}>(), {
  type: 'tip',
  card: true,
  flat: false,
})

const presets = {
  tip: { icon: 'tabler:bulb', color: '#2f9e66', title: '提示' },
  info: { icon: 'tabler:info-circle', color: 'var(--c-primary)', title: '说明' },
  question: { icon: 'tabler:help-circle', color: '#2d8cf0', title: '思考' },
  warning: { icon: 'tabler:alert-triangle', color: '#d9822b', title: '注意' },
  error: { icon: 'tabler:circle-x', color: '#d64545', title: '警告' },
} as const

const preset = computed(() => presets[props.type] ?? presets.info)
const resolvedIcon = computed(() => props.icon || preset.value.icon)
const resolvedColor = computed(() => props.color || preset.value.color)
const resolvedTitle = computed(() => props.title || preset.value.title)
const isCard = computed(() => !props.flat && props.card)
</script>

<template>
  <div class="mdc-alert" :class="{ card: isCard }" :style="{ '--alert-accent': resolvedColor }">
    <div class="mdc-alert-title">
      <BlogIcon :name="resolvedIcon" />
      <slot name="title">
        <span>{{ resolvedTitle }}</span>
      </slot>
    </div>
    <div class="mdc-alert-body">
      <slot>
        <p v-if="text">{{ text }}</p>
      </slot>
    </div>
  </div>
</template>

<style scoped>
.mdc-alert {
  margin: 1em 0;
  padding: 0.55em 0.95em;
  border-inline-start: 3.5px solid var(--alert-accent);
  border-radius: 0.55em;
  background-color: var(--c-bg-2);
  font-size: 0.92em;
}

@supports (color: color-mix(in srgb, transparent, transparent)) {
  .mdc-alert {
    background-color: color-mix(in srgb, var(--alert-accent) 9%, var(--ld-bg-card));
  }
}

.mdc-alert-title {
  display: flex;
  align-items: center;
  gap: 0.45em;
  margin-bottom: 0.3em;
  font-weight: 650;
  color: var(--alert-accent);
}

.mdc-alert-body :deep(p) {
  margin: 0.25em 0;
}
</style>
