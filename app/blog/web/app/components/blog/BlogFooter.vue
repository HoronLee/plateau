<script setup lang="ts">
import type { NavPageItem } from '@plateau/api/plateau/blog/page/v1'
import type { Site } from '@plateau/api/plateau/blog/site/v1'
import { resolveSocialIcon } from '~/utils/icons'

const props = defineProps<{
  site?: Site
  navPages?: NavPageItem[]
}>()

const footerGroups = computed(() => {
  const exploreItems = [
    { text: '文章首页', to: '/', icon: 'tabler:home', external: false },
    { text: '时间归档', to: '/archives', icon: 'tabler:archive', external: false },
    { text: '友链广场', to: '/links', icon: 'tabler:link', external: false },
    { text: '分类专栏', to: '/categories', icon: 'tabler:folders', external: false },
    { text: '话题标签', to: '/tags', icon: 'tabler:tags', external: false },
    ...(props.navPages || [])
      .filter(p => p.slug && p.slug !== 'links')
      .map(p => ({
        text: p.title || p.slug,
        to: `/${p.slug}`,
        icon: p.icon || 'tabler:file-text',
        external: false,
      })),
  ]

  const feedItems = [
    { text: 'Atom 订阅', to: '/atom.xml', icon: 'tabler:atom-2', external: true },
    { text: 'RSS 订阅', to: '/rss.xml', icon: 'tabler:rss', external: true },
    { text: '站点地图', to: '/sitemap.xml', icon: 'tabler:sitemap', external: true },
    { text: '创作工作台', to: '/studio', icon: 'tabler:sparkles', external: false },
  ]

  const groups = [
    { title: '站点探索', items: exploreItems },
    { title: '协议与工作台', items: feedItems },
  ]

  if (props.site?.socialLinks?.length) {
    groups.push({
      title: '社交连接',
      items: props.site.socialLinks
        .filter(item => Boolean(item.uri))
        .map(item => ({
          text: item.label || item.platform || '链接',
          to: item.uri!,
          icon: resolveSocialIcon(item.platform, item.uri),
          external: true,
        })),
    })
  }

  return groups
})
</script>

<template>
  <footer class="blog-footer">
    <nav class="footer-nav" aria-label="页脚导航">
      <div v-for="group in footerGroups" :key="group.title">
        <hgroup class="text-creative">{{ group.title }}</hgroup>
        <menu>
          <li v-for="item in group.items" :key="item.to">
            <a
              v-if="item.external"
              :href="item.to"
              target="_blank"
              rel="noopener noreferrer"
            >
              <BlogIcon :name="item.icon" />
              <span class="nav-text">{{ item.text }}</span>
            </a>
            <NuxtLink v-else :to="item.to">
              <BlogIcon :name="item.icon" />
              <span class="nav-text">{{ item.text }}</span>
            </NuxtLink>
          </li>
        </menu>
      </div>
    </nav>
    <p class="footer-copy">{{ site?.footerText || `© ${new Date().getFullYear()} ${site?.title || 'Plateau Blog'}` }}</p>
  </footer>
</template>

<style scoped>
.blog-footer {
  margin: 2.5rem 1rem 2rem;
  font-size: 0.9em;
  color: var(--c-text-2);
}

.footer-nav {
  display: flex;
  flex-wrap: wrap;
  gap: 2rem clamp(2.5rem, 6%, 5rem);
  padding-block: 2rem;
  border-top: 1px solid var(--c-border);
}

.footer-nav hgroup {
  margin: 0.45em 0.5em;
  color: var(--c-text);
}

.footer-nav a {
  display: flex;
  align-items: center;
  gap: 0.35em;
  width: fit-content;
  padding: 0.3em 0.55em;
  border-radius: 0.5em;
  font-size: 0.9em;
  transition: background-color 0.2s, color 0.12s;
}

.footer-nav a:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.footer-copy {
  margin: 0.4em 0.5em;
  font-size: 0.84em;
  color: var(--c-text-3);
}
</style>
