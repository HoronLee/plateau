<script setup lang="ts">
const props = defineProps<{
  link?: string
  href?: string
  title?: string
  description?: string
  icon?: string
  banner?: string
}>()

const resolvedHref = computed(() => {
  const raw = (props.link || props.href || '').trim()
  if (/^(?:https?:\/\/|mailto:|\/)/i.test(raw)) return raw
  return '#'
})

const isExternal = computed(() => /^https?:\/\//i.test(resolvedHref.value))

const fallbackDomain = computed(() => {
  if (!isExternal.value) return resolvedHref.value
  try {
    return new URL(resolvedHref.value).hostname
  } catch {
    return resolvedHref.value
  }
})
</script>

<template>
  <a
    :href="resolvedHref"
    :target="isExternal ? '_blank' : undefined"
    :rel="isExternal ? 'noopener noreferrer' : undefined"
    class="mdc-link-card card upraise"
    :class="{ 'has-banner': Boolean(banner) }"
  >
    <img v-if="banner" :src="banner" :alt="title || ''" class="mdc-link-banner" loading="lazy">
    <div class="mdc-link-row">
      <div class="mdc-link-info">
        <div class="mdc-link-title">{{ title || fallbackDomain }}</div>
        <div class="mdc-link-desc">{{ description || fallbackDomain }}</div>
      </div>
      <img v-if="icon && /^(?:https?:\/\/|\/)/.test(icon)" :src="icon" alt="" class="mdc-link-icon" loading="lazy">
      <BlogIcon v-else name="tabler:arrow-up-right" class="mdc-link-arrow" />
    </div>
  </a>
</template>

<style scoped>
.mdc-link-card {
  width: min(26rem, 100%);
  margin: 1.25rem auto;
  overflow: hidden;
  text-decoration: none !important;
  color: var(--c-text-1) !important;
}

.mdc-link-banner {
  display: block;
  width: 100%;
  max-height: 9rem;
  object-fit: cover;
}

.mdc-link-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.7rem 0.95rem;
}

.mdc-link-info {
  flex: 1;
  min-width: 0;
}

.mdc-link-title {
  overflow: hidden;
  font-size: 0.94rem;
  font-weight: 600;
  color: var(--c-text);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.mdc-link-desc {
  overflow: hidden;
  margin-top: 0.15rem;
  font-size: 0.8rem;
  color: var(--c-text-2);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.mdc-link-icon {
  flex-shrink: 0;
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 0.45rem;
  object-fit: cover;
}

.mdc-link-arrow {
  flex-shrink: 0;
  color: var(--c-text-3);
}
</style>
