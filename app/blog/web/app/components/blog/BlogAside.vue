<script setup lang="ts">
import type { GetPublicSiteResponse } from '@plateau/api/plateau/blog/site/v1'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'

defineProps<{
  siteBundle?: GetPublicSiteResponse | null
  tags?: Tag[]
}>()

const { activeToc } = useBlogLayoutState()
const route = useRoute()

const isPostDetail = computed(() => route.path.startsWith('/posts/'))
</script>

<template>
  <aside id="blog-aside" class="scrollcheck-y">
    <section v-if="siteBundle?.site?.announcement" class="aside-widget">
      <header class="aside-widget-header text-creative">
        <BlogIcon name="tabler:speakerphone" />
        <span>站点公告</span>
      </header>
      <div class="aside-widget-card">
        <p>{{ siteBundle.site.announcement }}</p>
      </div>
    </section>

    <section v-if="isPostDetail" class="aside-widget">
      <header class="aside-widget-header text-creative">
        <BlogIcon name="tabler:list-tree" />
        <span>文章目录</span>
        <a href="#main-content" class="aside-top-link" title="回到顶部">
          <BlogIcon name="tabler:arrow-bar-to-up" />
        </a>
      </header>
      <div class="aside-widget-card">
        <ol v-if="activeToc.length" class="toc-list">
          <li v-for="item in activeToc" :key="item.id">
            <a :href="`#${item.id}`">{{ item.text }}</a>
            <ol v-if="item.children?.length" class="toc-sublist">
              <li v-for="sub in item.children" :key="sub.id">
                <a :href="`#${sub.id}`">{{ sub.text }}</a>
              </li>
            </ol>
          </li>
        </ol>
        <p v-else class="toc-empty">当前文章暂无目录章节</p>
      </div>
    </section>

    <section class="aside-widget">
      <header class="aside-widget-header text-creative">
        <BlogIcon name="tabler:chart-dots-2" />
        <span>内容概览</span>
      </header>
      <div class="aside-widget-card stats-grid">
        <NuxtLink to="/archives" class="stat-cell">
          <span class="stat-num">{{ siteBundle?.publishedPostCount ?? '0' }}</span>
          <span class="stat-label">已发布文章</span>
        </NuxtLink>
        <NuxtLink to="/categories" class="stat-cell">
          <span class="stat-num">{{ siteBundle?.categoryCount ?? '0' }}</span>
          <span class="stat-label">分类专栏</span>
        </NuxtLink>
        <NuxtLink to="/tags" class="stat-cell">
          <span class="stat-num">{{ siteBundle?.tagCount ?? '0' }}</span>
          <span class="stat-label">话题标签</span>
        </NuxtLink>
      </div>
    </section>

    <section v-if="tags?.length" class="aside-widget">
      <header class="aside-widget-header text-creative">
        <BlogIcon name="tabler:hash" />
        <span>热门标签</span>
      </header>
      <div class="aside-widget-card tag-cloud">
        <NuxtLink
          v-for="tag in tags.slice(0, 18)"
          :key="tag.tagId || tag.slug"
          :to="`/tags/${tag.slug}`"
          class="pill-badge"
        >
          <span>#{{ tag.displayName }}</span>
          <span v-if="tag.postCount && tag.postCount !== '0'" class="tag-count">{{ tag.postCount }}</span>
        </NuxtLink>
      </div>
    </section>
  </aside>
</template>

<style scoped>
#blog-aside {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  padding: 1rem 0.5rem 1.5rem 0;
}

.aside-widget {
  font-size: 0.88rem;
}

.aside-widget-header {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  margin-bottom: 0.45rem;
  padding: 0 0.35rem;
  font-size: 0.85rem;
  color: var(--c-text-2);
}

.aside-top-link {
  margin-inline-start: auto;
  color: var(--c-text-3);
}

.aside-top-link:hover {
  color: var(--c-primary);
}

.aside-widget-card {
  padding: 0.75rem 0.85rem;
  border: 1px solid var(--c-border);
  border-radius: 0.75rem;
  background-color: var(--ld-bg-card);
  box-shadow: var(--box-shadow-1);
}

.toc-list {
  display: grid;
  gap: 0.25rem;
  border-inline-start: 2px solid var(--c-border);
  padding-inline-start: 0.65rem;
}

.toc-sublist {
  margin-top: 0.2rem;
  padding-inline-start: 0.75rem;
  display: grid;
  gap: 0.2rem;
}

.toc-list a {
  display: block;
  overflow: hidden;
  padding: 0.2rem 0.4rem;
  border-radius: 0.35rem;
  font-size: 0.84rem;
  color: var(--c-text-2);
  white-space: nowrap;
  text-overflow: ellipsis;
  transition: all 0.16s;
}

.toc-list a:hover {
  background-color: var(--c-primary-soft);
  color: var(--c-primary);
}

.toc-empty {
  font-size: 0.82rem;
  text-align: center;
  color: var(--c-text-3);
}

.stats-grid {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 0.4rem;
  text-align: center;
}

.stat-cell {
  display: grid;
  gap: 0.15rem;
  padding: 0.35rem 0.2rem;
  border-radius: 0.5rem;
  transition: background-color 0.16s;
}

.stat-cell:hover {
  background-color: var(--c-bg-soft);
}

.stat-num {
  font-size: 1.15rem;
  font-weight: 700;
  color: var(--c-text);
}

.stat-label {
  font-size: 0.72rem;
  color: var(--c-text-3);
}

.tag-cloud {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
}

.tag-count {
  opacity: 0.65;
  font-size: 0.72rem;
}
</style>
