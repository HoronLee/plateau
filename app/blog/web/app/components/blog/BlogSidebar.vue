<script setup lang="ts">
import type { Site } from '@plateau/api/plateau/blog/site/v1'

defineProps<{
  site?: Site
}>()

const { mobileDrawer, closeMobileDrawer, openSearch } = useBlogLayoutState()
const { preference, cycleTheme } = useBlogTheme()

const navGroups = [
  {
    title: '阅读导航',
    items: [
      { to: '/', text: '文章首页', icon: 'tabler:home' },
      { to: '/archives', text: '时间归档', icon: 'tabler:archive' },
      { to: '/categories', text: '分类专栏', icon: 'tabler:folders' },
      { to: '/tags', text: '话题标签', icon: 'tabler:tags' },
      { to: '/authors', text: '专栏作者', icon: 'tabler:users' },
    ],
  },
  {
    title: '创作与订阅',
    items: [
      { to: '/studio', text: '创作工作台', icon: 'tabler:sparkles' },
      { to: '/rss.xml', text: 'RSS 订阅', icon: 'tabler:rss', external: true },
      { to: '/atom.xml', text: 'Atom 订阅', icon: 'tabler:atom-2', external: true },
    ],
  },
]

const themeLabel = computed(() => {
  if (preference.value === 'light') return '浅色模式'
  if (preference.value === 'dark') return '深色模式'
  return '跟随系统'
})

const themeIcon = computed(() => {
  if (preference.value === 'light') return 'tabler:sun'
  if (preference.value === 'dark') return 'tabler:moon'
  return 'tabler:device-desktop'
})
</script>

<template>
  <div
    v-if="mobileDrawer === 'sidebar'"
    class="sidebar-mask hide-above-mobile"
    @click="closeMobileDrawer"
  />

  <aside id="blog-sidebar" :class="{ show: mobileDrawer === 'sidebar' }">
    <NuxtLink to="/" class="sidebar-brand" @click="closeMobileDrawer">
      <img v-if="site?.logoUri" :src="site.logoUri" :alt="site.title || ''" class="sidebar-logo">
      <div v-else class="sidebar-logo-placeholder">P</div>
      <div class="sidebar-brand-text">
        <div class="sidebar-title text-creative">{{ site?.title || 'Plateau Blog' }}</div>
        <div v-if="site?.subtitle" class="sidebar-subtitle">{{ site.subtitle }}</div>
      </div>
    </NuxtLink>

    <nav class="sidebar-nav scrollcheck-y">
      <button type="button" class="search-btn sidebar-nav-item gradient-card" @click="openSearch">
        <BlogIcon name="tabler:search" />
        <span class="nav-text">搜索文章…</span>
        <kbd class="search-kbd">⌘K</kbd>
      </button>

      <template v-for="(group, gIdx) in navGroups" :key="gIdx">
        <h3>{{ group.title }}</h3>
        <menu>
          <li v-for="item in group.items" :key="item.to">
            <a
              v-if="item.external"
              :href="item.to"
              target="_blank"
              rel="noopener"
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
      <button type="button" class="theme-switch-btn" :title="`当前：${themeLabel}（点击切换）`" @click="cycleTheme">
        <BlogIcon :name="themeIcon" />
        <span>{{ themeLabel }}</span>
      </button>

      <div v-if="site?.socialLinks?.length" class="sidebar-social">
        <a
          v-for="(link, idx) in site.socialLinks"
          :key="idx"
          :href="link.uri"
          :title="link.label || link.platform"
          target="_blank"
          rel="noopener noreferrer"
          class="social-icon-link"
        >
          <BlogIcon name="tabler:link" />
          <span>{{ link.label || link.platform }}</span>
        </a>
      </div>
    </footer>
  </aside>
</template>

<style scoped>
.sidebar-mask {
  position: fixed;
  inset: 0;
  background-color: rgb(0 0 0 / 35%);
  backdrop-filter: blur(3px);
  z-index: 95;
}

#blog-sidebar {
  display: flex;
  flex-direction: column;
  padding: 0.75rem 0;
  color: var(--c-text-2);
}

@media (max-width: 768px) {
  #blog-sidebar {
    position: fixed;
    inset-inline-start: 0;
    top: 0;
    width: 290px;
    max-width: 86vw;
    height: 100dvh;
    background-color: var(--ld-bg-blur);
    backdrop-filter: blur(12px);
    transform: var(--transform-start-far);
    transition: transform 0.22s ease;
    z-index: var(--z-index-popover);
  }

  #blog-sidebar.show {
    box-shadow: var(--box-shadow-3);
    transform: translateX(0);
  }
}

.sidebar-brand {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  margin: 0.5rem 0.9rem 0.25rem;
  padding: 0.55rem 0.65rem;
  border-radius: 0.75rem;
  transition: background-color 0.18s;
}

.sidebar-brand:hover {
  background-color: var(--c-bg-soft);
}

.sidebar-logo,
.sidebar-logo-placeholder {
  flex-shrink: 0;
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 0.65rem;
  object-fit: cover;
}

.sidebar-logo-placeholder {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-weight: 700;
  font-size: 1.15rem;
  color: #fff;
}

.sidebar-brand-text {
  min-width: 0;
}

.sidebar-title {
  overflow: hidden;
  font-size: 1.05rem;
  color: var(--c-text);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.sidebar-subtitle {
  overflow: hidden;
  font-size: 0.76rem;
  color: var(--c-text-3);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.sidebar-nav {
  flex: 1;
  padding: 0 0.9rem;
  font-size: 0.9rem;
}

.sidebar-nav h3 {
  margin: 1.4rem 0 0.5rem 0.75rem;
  font-size: 0.75rem;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: var(--c-text-3);
}

.sidebar-nav li {
  margin: 0.28rem 0;
}

.sidebar-nav-item {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 0.6rem;
  padding: 0.5rem 0.85rem;
  border-radius: 0.55rem;
  text-align: left;
  transition: all 0.18s;
}

.sidebar-nav-item:hover,
.sidebar-nav-item.router-link-exact-active {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.sidebar-nav-item.router-link-exact-active::after {
  content: "⦁";
  color: var(--c-primary);
}

.nav-text {
  flex: 1;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.external-tip {
  opacity: 0.5;
  font-size: 0.95em;
}

.search-btn {
  margin: 0.75rem 0;
  border: 1px solid var(--c-border);
  background-color: var(--ld-bg-card);
  color: var(--c-text-2);
}

.search-kbd {
  padding: 0.1rem 0.38rem;
  border: 1px solid var(--c-border);
  border-radius: 0.35rem;
  background-color: var(--c-bg-2);
  font-family: var(--font-monospace);
  font-size: 0.72rem;
  color: var(--c-text-3);
}

.sidebar-footer {
  display: grid;
  gap: 0.6rem;
  padding: 0.75rem 0.9rem;
  border-top: 1px solid var(--c-border);
  font-size: 0.82rem;
}

.theme-switch-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.45rem;
  padding: 0.45rem 0.75rem;
  border: 1px solid var(--c-border);
  border-radius: 0.55rem;
  background-color: var(--ld-bg-card);
  color: var(--c-text-2);
  transition: all 0.18s;
}

.theme-switch-btn:hover {
  border-color: var(--c-primary-soft);
  color: var(--c-text);
}

.sidebar-social {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 0.45rem;
}

.social-icon-link {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.2rem 0.5rem;
  border-radius: 0.4rem;
  font-size: 0.76rem;
  color: var(--c-text-3);
}

.social-icon-link:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-primary);
}
</style>
