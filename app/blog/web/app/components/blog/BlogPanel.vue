<script setup lang="ts">
defineProps<{
  hasAside?: boolean
}>()

const { mobileDrawer, toggleMobileDrawer } = useBlogLayoutState()
</script>

<template>
  <div class="panel-anchor">
    <div id="blog-panel" :class="{ 'has-active': mobileDrawer !== 'none' }">
      <button
        v-if="hasAside"
        type="button"
        class="toggle-aside hide-above-tablet"
        :class="{ active: mobileDrawer === 'aside' }"
        aria-label="切换右侧信息栏"
        title="切换右侧信息栏"
        @click="toggleMobileDrawer('aside')"
      >
        <BlogIcon name="tabler:align-right" />
      </button>

      <button
        type="button"
        class="toggle-sidebar hide-above-mobile"
        :class="{ active: mobileDrawer === 'sidebar' }"
        aria-label="切换导航菜单"
        title="切换导航菜单"
        @click="toggleMobileDrawer('sidebar')"
      >
        <BlogIcon :name="mobileDrawer === 'sidebar' ? 'tabler:layout-sidebar-filled' : 'tabler:layout-sidebar'" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.panel-anchor {
  position: fixed;
  inset-inline-end: min(1rem, 5%);
  bottom: min(2rem, 5%);
  pointer-events: none;
  z-index: var(--z-index-popover);
}

#blog-panel {
  contain: paint;
  border: 1px solid var(--c-border);
  border-radius: 0.55rem;
  background-color: var(--c-bg-a50);
  backdrop-filter: blur(0.5rem);
  font-size: 1.35rem;
  pointer-events: auto;
}

#blog-panel:empty {
  display: none;
}

#blog-panel.has-active {
  box-shadow: var(--box-shadow-1), var(--box-shadow-3);
}

#blog-panel button {
  display: block;
  padding: 0.5rem;
  transition: all 0.18s;
}

#blog-panel button:hover {
  background-color: var(--c-bg-a80);
  color: var(--c-primary);
}

#blog-panel button.active {
  background-color: var(--ld-bg-active);
  color: var(--c-primary);
}
</style>
