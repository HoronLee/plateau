<script setup lang="ts">
const { toggleMobileDrawer, openSearch } = useBlogLayoutState()
const { siteBundle, tags, suspense } = usePublicSiteData()

useHead(() => ({
  link: siteBundle.value?.site?.faviconUri
    ? [{ rel: 'icon', href: siteBundle.value.site.faviconUri }]
    : [],
}))

await suspense
</script>

<template>
  <div class="clarity-shell">
    <header class="mobile-topbar hide-above-mobile">
      <button type="button" class="btn btn-ghost btn-sm" aria-label="打开导航菜单" @click="toggleMobileDrawer('sidebar')">
        <BlogIcon name="tabler:menu-2" />
      </button>
      <NuxtLink to="/" class="mobile-brand text-creative">
        {{ siteBundle?.site?.title || 'Plateau Blog' }}
      </NuxtLink>
      <button type="button" class="btn btn-ghost btn-sm" aria-label="搜索文章" @click="openSearch">
        <BlogIcon name="tabler:search" />
      </button>
    </header>

    <BlogSidebar :site="siteBundle?.site" />

    <main id="main-content" class="clarity-main">
      <slot />
    </main>

    <div class="clarity-aside-track hide-through-tablet">
      <BlogAside :site-bundle="siteBundle" :tags="tags" />
    </div>

    <footer class="clarity-footer">
      <span>{{ siteBundle?.site?.footerText || '© Plateau Blog' }}</span>
      <span class="footer-sep">·</span>
      <a href="/rss.xml" target="_blank" rel="noopener">RSS</a>
      <span class="footer-sep">·</span>
      <a href="/atom.xml" target="_blank" rel="noopener">Atom</a>
      <span class="footer-sep">·</span>
      <a href="/sitemap.xml" target="_blank" rel="noopener">Sitemap</a>
    </footer>

    <BlogSearchModal />
  </div>
</template>

<style scoped>
.clarity-shell {
  --aside-width: 276px;
  --sidebar-width: 264px;

  display: grid;
  grid-template-columns: var(--sidebar-width) minmax(0, 1fr) var(--aside-width);
  align-items: start;
  column-gap: 1.15rem;
  width: 100%;
  max-width: 1380px;
  min-height: 100dvh;
  margin-inline: auto;
  padding-inline: 0.75rem;
}

@media (max-width: 1080px) {
  .clarity-shell {
    grid-template-columns: 240px minmax(0, 1fr);
  }
}

@media (max-width: 768px) {
  .clarity-shell {
    grid-template-columns: minmax(0, 1fr);
    padding-inline: 0;
  }
}

.mobile-topbar {
  position: sticky;
  top: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.6rem 0.85rem;
  border-bottom: 1px solid var(--c-border);
  background-color: var(--ld-bg-blur);
  backdrop-filter: blur(10px);
  z-index: 60;
}

.mobile-brand {
  font-size: 1rem;
  color: var(--c-text);
}

:deep(#blog-sidebar),
:deep(#blog-aside) {
  position: sticky;
  top: 0;
  max-height: 100dvh;
}

.clarity-main {
  grid-column: 2;
  min-width: 0;
  min-height: 75vh;
  padding-top: 0.5rem;
}

@media (max-width: 768px) {
  .clarity-main {
    grid-column: 1;
    padding-inline: 0.5rem;
  }
}

.clarity-aside-track {
  grid-column: 3;
  min-width: 0;
}

.clarity-footer {
  grid-column: 2 / -1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  margin-top: 2rem;
  padding: 1.5rem 1rem 2rem;
  border-top: 1px solid var(--c-border);
  font-size: 0.8rem;
  color: var(--c-text-3);
}

.clarity-footer a:hover {
  color: var(--c-primary);
}

@media (max-width: 768px) {
  .clarity-footer {
    grid-column: 1;
  }
}

.footer-sep {
  opacity: 0.5;
}
</style>
