<script setup lang="ts">
const { siteBundle, tags, navPages, suspense } = usePublicSiteData()

useHead(() => ({
  link: siteBundle.value?.site?.faviconUri
    ? [{ rel: 'icon', href: siteBundle.value.site.faviconUri }]
    : [],
}))

await suspense
</script>

<template>
  <div class="clarity-shell">
    <BlogSidebar :site="siteBundle?.site" :nav-pages="navPages" />

    <div id="content" class="clarity-content">
      <main id="main-content" class="clarity-main">
        <BlogHeader class="mobile-header hide-above-mobile" :site="siteBundle?.site" />
        <slot />
        <BlogFooter :site="siteBundle?.site" :nav-pages="navPages" />
      </main>

      <BlogAside :site-bundle="siteBundle" :tags="tags" />
    </div>

    <BlogPanel has-aside />
    <BlogSearchModal />
    <BlogLightbox />
  </div>
</template>

<style scoped>
.clarity-shell {
  --aside-width: 276px;
  --sidebar-width: 264px;

  display: flex;
  justify-content: space-evenly;
  gap: 1rem;
  max-width: 1420px;
  min-height: 100dvh;
  margin-inline: auto;
  padding-inline: 0.5rem;
}

@media (max-width: 768px) {
  .clarity-shell {
    padding-inline: 0;
  }
}

:deep(#blog-sidebar),
:deep(#blog-aside) {
  flex-shrink: 0;
  position: sticky;
  top: 0;
  width: var(--sidebar-width);
  max-height: 100dvh;
}

:deep(#blog-aside) {
  width: var(--aside-width);
}

.clarity-content {
  display: flex;
  gap: 1rem;
  width: min(100%, 1120px);
  min-width: 0;
}

.clarity-main {
  flex-grow: 1;
  min-width: 0;
}

.mobile-header {
  margin: 0.9rem 1rem 0.5rem;
}
</style>
