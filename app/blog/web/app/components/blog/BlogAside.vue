<script setup lang="ts">
import type { GetPublicSiteResponse } from '@plateau/api/plateau/blog/site/v1'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'
import type { TocItem } from '~/utils/markdown'
import { formatDate, formatElapsedDuration, formatNumber, formatRelativeTime } from '~/utils/format'

defineProps<{
  siteBundle?: GetPublicSiteResponse | null
  tags?: Tag[]
}>()

const { activeToc, mobileDrawer, closeMobileDrawer } = useBlogLayoutState()
const route = useRoute()

const hasTocContext = computed(() => activeToc.value.length > 0 || route.path.startsWith('/posts/'))
const activeHeadingId = ref('')

function collectHeadingIds(items: TocItem[]): string[] {
  const out: string[] = []
  for (const item of items) {
    if (item.id) out.push(item.id)
    if (item.children?.length) {
      out.push(...collectHeadingIds(item.children))
    }
  }
  return out
}

function updateActiveHeading() {
  if (!import.meta.client) return
  const ids = collectHeadingIds(activeToc.value)
  if (!ids.length) {
    activeHeadingId.value = ''
    return
  }
  const offset = 110
  let current = ids[0] || ''
  for (const id of ids) {
    const el = document.getElementById(id)
    if (!el) continue
    const top = el.getBoundingClientRect().top
    if (top <= offset) {
      current = id
    } else {
      break
    }
  }
  activeHeadingId.value = current
}

function isGroupActive(item: TocItem): boolean {
  if (item.id === activeHeadingId.value) return true
  return Boolean(item.children?.some(sub => isGroupActive(sub)))
}

onMounted(() => {
  window.addEventListener('scroll', updateActiveHeading, { passive: true })
  updateActiveHeading()
})

onBeforeUnmount(() => {
  window.removeEventListener('scroll', updateActiveHeading)
})

watch(() => activeToc.value, () => {
  nextTick(updateActiveHeading)
})
</script>

<template>
  <Transition name="fade-mask">
    <div
      v-if="mobileDrawer === 'aside'"
      id="blog-aside-bgmask"
      class="hide-above-tablet"
      @click="closeMobileDrawer"
    />
  </Transition>

  <aside id="blog-aside" class="scrollcheck-y" :class="{ show: mobileDrawer === 'aside' }">
    <BlogWidget v-if="siteBundle?.site?.announcement" title="站点公告" icon="tabler:speakerphone">
      <p class="announcement-text">{{ siteBundle.site.announcement }}</p>
    </BlogWidget>

    <BlogWidget v-if="hasTocContext" :card="false">
      <template #title>
        <BlogIcon name="tabler:list-tree" />
        <span>文章目录</span>
      </template>
      <template #extra>
        <a href="#main-content" class="aside-top-link" aria-label="回到顶部" title="回到顶部">
          <BlogIcon name="tabler:arrow-bar-to-up" />
        </a>
      </template>

      <div class="toc-body">
        <ol v-if="activeToc.length" class="toc-root">
          <li v-for="item in activeToc" :key="item.id" :class="{ 'has-active': isGroupActive(item) }">
            <a
              :href="`#${item.id}`"
              :class="{ active: activeHeadingId === item.id }"
              :title="item.text"
              @click="closeMobileDrawer"
            >
              {{ item.text }}
            </a>
            <ol v-if="item.children?.length" class="toc-children">
              <li v-for="sub in item.children" :key="sub.id" :class="{ 'has-active': isGroupActive(sub) }">
                <a
                  :href="`#${sub.id}`"
                  :class="{ active: activeHeadingId === sub.id }"
                  :title="sub.text"
                  @click="closeMobileDrawer"
                >
                  {{ sub.text }}
                </a>
              </li>
            </ol>
          </li>
        </ol>
        <p v-else class="no-toc">暂无目录信息</p>
      </div>
    </BlogWidget>

    <BlogWidget title="站点数据" icon="tabler:chart-dots-2">
      <dl class="blog-stats-dl">
        <div>
          <dt>运营时长</dt>
          <dd :title="siteBundle?.establishedTime ? `上线于 ${formatDate(siteBundle.establishedTime)}` : undefined">
            {{ formatElapsedDuration(siteBundle?.establishedTime) }}
          </dd>
        </div>
        <div>
          <dt>上次更新</dt>
          <dd :title="siteBundle?.lastUpdatedTime ? formatDate(siteBundle.lastUpdatedTime, true) : undefined">
            {{ formatRelativeTime(siteBundle?.lastUpdatedTime) }}
          </dd>
        </div>
        <div>
          <dt>文章篇数</dt>
          <dd>
            <NuxtLink to="/archives" @click="closeMobileDrawer">
              {{ siteBundle?.publishedPostCount ?? '0' }}
            </NuxtLink>
          </dd>
        </div>
        <div>
          <dt>全站字数</dt>
          <dd>{{ formatNumber(siteBundle?.totalWordCount) }}</dd>
        </div>
      </dl>
    </BlogWidget>

    <BlogWidget v-if="tags?.length" title="话题标签" icon="tabler:hash">
      <div class="tag-cloud">
        <NuxtLink
          v-for="tag in tags.slice(0, 18)"
          :key="tag.tagId || tag.slug"
          :to="`/tags/${tag.slug}`"
          class="pill-badge"
          @click="closeMobileDrawer"
        >
          <span>#{{ tag.displayName }}</span>
          <span v-if="tag.postCount && tag.postCount !== '0'" class="tag-count">{{ tag.postCount }}</span>
        </NuxtLink>
      </div>
    </BlogWidget>
  </aside>
</template>

<style scoped>
#blog-aside {
  overflow: auto;
  padding: 0.65rem 0.5rem 1.5rem 0;
}

@media (max-width: 1080px) {
  #blog-aside {
    position: fixed;
    top: 0;
    inset-inline-end: 0;
    width: 310px;
    max-width: 88vw;
    height: 100dvh;
    padding: 0.85rem;
    background-color: var(--ld-bg-blur);
    backdrop-filter: blur(1rem);
    transform: var(--transform-end-far);
    transition: transform 0.2s;
    z-index: var(--z-index-popover);
  }

  #blog-aside.show {
    box-shadow: var(--box-shadow-1), var(--box-shadow-3);
    transform: none;
  }
}

#blog-aside-bgmask {
  position: fixed;
  inset: 0;
  backdrop-filter: contrast(0.8) brightness(0.9);
  z-index: calc(var(--z-index-popover) - 1);
}

.announcement-text {
  line-height: 1.6;
  color: var(--c-text-1);
}

.aside-top-link {
  opacity: 0.55;
  transition: opacity 0.2s, color 0.2s;
}

.aside-top-link:hover {
  opacity: 1;
  color: var(--c-primary);
}

.toc-body {
  position: relative;
  font-size: 0.92em;
}

.toc-body::before {
  content: "";
  position: absolute;
  inset-block: 0.2rem;
  inset-inline-start: 0.3rem;
  width: 3px;
  border-radius: 1rem;
  background-color: var(--c-bg-3);
}

.toc-root,
.toc-children {
  padding-inline-start: 0.85rem;
}

.toc-body li {
  opacity: 0.62;
  transition: opacity 0.2s;
}

.toc-body li:hover,
.toc-body li.has-active {
  opacity: 0.98;
}

.toc-body a {
  position: relative;
  display: block;
  overflow: hidden;
  padding: 0.22em 0.5em;
  border-radius: 0.45em;
  color: var(--c-text-2);
  white-space: nowrap;
  text-overflow: ellipsis;
  transition: background-color 0.18s, color 0.18s;
}

.toc-body a:hover {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.toc-body a.active {
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.toc-body a.active::before {
  content: "";
  position: absolute;
  inset-block: 0.2rem;
  inset-inline-start: -0.55rem;
  width: 3px;
  border-radius: 1rem;
  background-color: var(--c-primary);
}

.no-toc {
  padding: 0.8em;
  text-align: center;
  color: var(--c-text-3);
}

.blog-stats-dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.65rem 0.5rem;
}

.blog-stats-dl > div {
  display: grid;
  gap: 0.12rem;
}

.blog-stats-dl dt {
  font-size: 0.78em;
  color: var(--c-text-3);
}

.blog-stats-dl dd {
  font-variant-numeric: tabular-nums;
  font-weight: 650;
  color: var(--c-text-1);
}

.blog-stats-dl a:hover {
  color: var(--c-primary);
}

.tag-cloud {
  display: flex;
  flex-wrap: wrap;
  gap: 0.38rem;
}

.tag-count {
  opacity: 0.65;
  font-size: 0.72rem;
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
