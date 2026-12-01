<script setup lang="ts">
import type { NavPageItem } from '@plateau/api/plateau/blog/page/v1'
import type { Site } from '@plateau/api/plateau/blog/site/v1'
import { resolveSocialIcon } from '~/utils/icons'

const props = defineProps<{
  site?: Site
  navPages?: NavPageItem[]
}>()

const { mobileDrawer, closeMobileDrawer, openSearch } = useBlogLayoutState()

const navGroups = computed(() => {
  const customPages = (props.navPages || [])
    .filter(p => p.slug && p.slug !== 'links')
    .map(p => ({
      to: `/${p.slug}`,
      text: p.title || p.slug,
      icon: p.icon || 'tabler:file-text',
      external: false,
    }))

  return [
    {
      title: '',
      items: [
        { to: '/', text: '文章', icon: 'tabler:article', external: false },
        { to: '/archives', text: '归档', icon: 'tabler:archive', external: false },
        { to: '/links', text: '友链', icon: 'tabler:link', external: false },
        ...customPages,
      ],
    },
    {
      title: '分类与专栏',
      items: [
        { to: '/categories', text: '分类专栏', icon: 'tabler:folders', external: false },
        { to: '/tags', text: '话题标签', icon: 'tabler:tags', external: false },
        { to: '/authors', text: '专栏作者', icon: 'tabler:users', external: false },
      ],
    },
    {
      title: '创作与订阅',
      items: [
        { to: '/studio', text: '创作工作台', icon: 'tabler:sparkles', external: false },
        { to: '/atom.xml', text: 'Atom 订阅', icon: 'tabler:atom-2', external: true },
        { to: '/rss.xml', text: 'RSS 订阅', icon: 'tabler:rss', external: true },
      ],
    },
  ]
})
</script>

<template>
  <Transition name="fade-mask">
    <div
      v-if="mobileDrawer === 'sidebar'"
      id="blog-sidebar-bgmask"
      class="hide-above-mobile"
      @click="closeMobileDrawer"
    />
  </Transition>

  <aside id="blog-sidebar" :class="{ show: mobileDrawer === 'sidebar' }">
    <BlogHeader class="sidebar-header" :site="site" @navigate="closeMobileDrawer" />

    <nav class="sidebar-nav scrollcheck-y" aria-label="主导航">
      <button type="button" class="search-btn sidebar-nav-item gradient-card" @click="openSearch">
        <BlogIcon name="tabler:search" />
        <span class="nav-text">搜索文章…</span>
        <kbd class="keycut">⌘K</kbd>
      </button>

      <template v-for="(group, gIdx) in navGroups" :key="gIdx">
        <h3 v-if="group.title" class="text-creative">{{ group.title }}</h3>
        <menu>
          <li v-for="item in group.items" :key="item.to">
            <a
              v-if="item.external"
              :href="item.to"
              target="_blank"
              rel="noopener noreferrer"
              class="sidebar-nav-item"
            >
              <BlogIcon :name="item.icon" />
              <span class="nav-text">{{ item.text }}</span>
              <BlogIcon name="tabler:arrow-up-right" class="external-tip" />
            </a>
            <NuxtLink
              v-else
              :to="item.to"
              class="sidebar-nav-item"
              @click="closeMobileDrawer"
            >
              <BlogIcon :name="item.icon" />
              <span class="nav-text">{{ item.text }}</span>
            </NuxtLink>
          </li>
        </menu>
      </template>
    </nav>

    <footer class="sidebar-footer">
      <ThemeToggle />

      <nav v-if="site?.socialLinks?.length" class="social-icons" aria-label="社交链接">
        <a
          v-for="(link, idx) in site.socialLinks"
          :key="idx"
          :href="link.uri"
          :title="link.label || link.platform"
          :aria-label="link.label || link.platform"
          target="_blank"
          rel="noopener noreferrer"
        >
          <BlogIcon :name="resolveSocialIcon(link.platform, link.uri)" />
        </a>
      </nav>
    </footer>
  </aside>
</template>

<style scoped>
#blog-sidebar {
  display: flex;
  flex-direction: column;
  color: var(--c-text-2);
}

#blog-sidebar:hover {
  color: currentcolor;
}

@media (max-width: 768px) {
  #blog-sidebar {
    position: fixed;
    inset-inline-start: 0;
    top: 0;
    width: 300px;
    max-width: 88vw;
    height: 100dvh;
    background-color: var(--ld-bg-blur);
    backdrop-filter: blur(1rem);
    color: currentcolor;
    transform: var(--transform-start-far);
    transition: transform 0.2s;
    z-index: var(--z-index-popover);
  }

  #blog-sidebar.show {
    box-shadow: var(--box-shadow-1), var(--box-shadow-3);
    transform: none;
  }
}

#blog-sidebar-bgmask {
  position: fixed;
  inset: 0;
  backdrop-filter: contrast(0.8) brightness(0.9);
  z-index: calc(var(--z-index-popover) - 1);
}

.sidebar-header {
  margin-bottom: 0.4rem;
}

.sidebar-nav {
  flex-grow: 1;
  padding: 0 5%;
  font-size: 0.9em;
}

.sidebar-nav h3 {
  margin: 1.5em 0 0.7em 1em;
  font-size: 0.88em;
  color: var(--c-text-3);
}

.sidebar-nav li {
  margin: 0.4em 0;
}

.sidebar-nav-item {
  display: flex;
  align-items: center;
  gap: 0.55em;
  width: 100%;
  padding: 0.5em 1em;
  border-radius: 0.5em;
  text-align: left;
  transition: all 0.2s;
}

.sidebar-nav-item:hover,
.sidebar-nav-item.router-link-exact-active {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.sidebar-nav-item.router-link-exact-active::after {
  content: "⦁";
  width: 1em;
  text-align: center;
  color: var(--c-text-3);
}

.nav-text {
  flex-grow: 1;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.external-tip {
  opacity: 0.5;
  font-size: 0.95em;
}

.search-btn {
  margin-block: 0.75rem;
  outline: 1px solid var(--c-border);
  outline-offset: -1px;
  cursor: text;
}

.search-btn:hover {
  outline-color: transparent;
  background-color: transparent;
}

.keycut {
  opacity: 0.55;
  padding: 0 0.25em;
  font-size: 0.8em;
}

.sidebar-footer {
  --gap: clamp(0.5rem, 2vh, 0.85rem);

  display: grid;
  gap: var(--gap);
  padding: var(--gap);
  font-size: 0.82em;
  text-align: center;
  color: var(--c-text-2);
}

.social-icons {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  font-size: 1.25rem;
}

.social-icons a {
  padding: 0.35em;
  border-radius: 0.45em;
  opacity: 0.55;
  transition: opacity 0.2s, color 0.2s, background-color 0.2s;
}

.social-icons a:hover {
  opacity: 1;
  background-color: var(--c-bg-soft);
  color: var(--c-primary);
}

.fade-mask-enter-active,
.fade-mask-leave-active {
  transition: opacity 0.2s;
}

.fade-mask-enter-from,
.fade-mask-leave-to {
  opacity: 0;
}
</style>
