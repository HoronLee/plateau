<script setup lang="ts">
const { resolvedTheme, systemDark } = (() => {
  const theme = useBlogTheme()
  const sysDark = useState<boolean>('blog:system-dark', () => false)
  return { resolvedTheme: theme.resolvedTheme, systemDark: sysDark }
})()

useHead({
  htmlAttrs: {
    class: computed(() => resolvedTheme.value),
  },
})

onMounted(() => {
  const media = window.matchMedia('(prefers-color-scheme: dark)')
  systemDark.value = media.matches
  const listener = (ev: MediaQueryListEvent) => {
    systemDark.value = ev.matches
  }
  media.addEventListener('change', listener)
  onBeforeUnmount(() => {
    media.removeEventListener('change', listener)
  })
})
</script>

<template>
  <NuxtLoadingIndicator color="var(--c-primary)" />
  <NuxtRouteAnnouncer />
  <NuxtLayout>
    <NuxtPage />
  </NuxtLayout>
</template>
