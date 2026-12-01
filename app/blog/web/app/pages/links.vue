<script setup lang="ts">
import type { TocItem } from '~/utils/markdown'
import MdcCopy from '~/components/mdc/MdcCopy.vue'
import MdcTab from '~/components/mdc/MdcTab.vue'

const api = useBlogApi()
const config = useRuntimeConfig()
const { siteBundle, suspense: siteSuspense } = usePublicSiteData()
const { activeToc } = useBlogLayoutState()

const linksQuery = useAsyncData('blog:public-links', async () => {
  const [linksResp, guideResp] = await Promise.all([
    api.link.ListPublicLinks({}).catch(() => ({ groups: [], myFeed: undefined })),
    api.page.GetPublicPage({ slug: 'links' }).catch(() => null),
  ])
  return {
    groups: linksResp.groups ?? [],
    myFeed: linksResp.myFeed,
    guidePage: guideResp?.page,
  }
})

const groups = computed(() => linksQuery.data.value?.groups ?? [])
const guidePage = computed(() => linksQuery.data.value?.guidePage)

const resolvedMyFeed = computed(() => {
  const raw = linksQuery.data.value?.myFeed
  const origin = config.public.siteOrigin.replace(/\/+$/, '')
  return {
    title: raw?.title || siteBundle.value?.site?.title || 'Plateau Blog',
    sitenick: raw?.sitenick || siteBundle.value?.site?.title || 'Plateau Blog',
    author: raw?.author || siteBundle.value?.site?.title || 'Plateau',
    description: raw?.description || siteBundle.value?.site?.subtitle || siteBundle.value?.site?.description || '',
    siteUri: raw?.siteUri || origin,
    feedUri: raw?.feedUri || `${origin}/atom.xml`,
    iconUri: raw?.iconUri || siteBundle.value?.site?.faviconUri || siteBundle.value?.site?.logoUri || '',
    avatarUri: raw?.avatarUri || siteBundle.value?.site?.logoUri || '',
    archs: raw?.archs?.length ? raw.archs : ['Nuxt', 'Go', 'Plateau'],
  }
})

const copyItems = computed(() => [
  { prompt: '名称', code: resolvedMyFeed.value.title },
  { prompt: '网址', code: resolvedMyFeed.value.siteUri },
  ...(resolvedMyFeed.value.avatarUri ? [{ prompt: '头像', code: resolvedMyFeed.value.avatarUri }] : []),
  { prompt: '订阅', code: resolvedMyFeed.value.feedUri },
  ...(resolvedMyFeed.value.description ? [{ prompt: '描述', code: resolvedMyFeed.value.description }] : []),
])

onBeforeUnmount(() => {
  activeToc.value = []
})

function handleToc(items: TocItem[]) {
  activeToc.value = items
}

useSeoMeta({
  title: () => `友链 | ${siteBundle.value?.site?.title || 'Plateau Blog'}`,
  description: () => `${siteBundle.value?.site?.title || 'Plateau Blog'} 的友情链接与互换说明。`,
})

await Promise.all([siteSuspense, linksQuery])
</script>

<template>
  <div class="links-page proper-height">
    <template v-if="groups.length">
      <LinkFeedGroup
        v-for="(item, idx) in groups"
        :key="item.group?.linkGroupId || idx"
        :group="item.group"
        :entries="item.entries ?? []"
      />
    </template>
    <div v-else class="empty-links card">
      <BlogIcon name="tabler:Topology-ring-2" class="empty-icon" />
      <p class="text-muted">暂未录入友链分组，站长可在工作台「友链管理」中添加。</p>
    </div>

    <div class="links-tabs-section">
      <MdcTab :tabs="['我的博客信息', '申请友链']" :active="1">
        <template #tab1>
          <div class="my-feed-panel">
            <div class="my-feed-preview">
              <LinkFeedCard :entry="resolvedMyFeed" />
            </div>
            <div class="my-feed-copies">
              <MdcCopy
                v-for="item in copyItems"
                :key="item.prompt"
                :prompt="item.prompt"
                :code="item.code"
              />
            </div>
          </div>
        </template>

        <template #tab2>
          <BlogMarkdown
            v-if="guidePage?.contentMarkdown"
            :content="guidePage.contentMarkdown"
            @toc="handleToc"
          />
          <div v-else class="guide-fallback article md-tech">
            <p>欢迎独立博客与技术创作站点互换友链！添加本站信息后可通过站点社交渠道联系站长收录。</p>
            <ul>
              <li>站点需支持 HTTPS 访问且包含原创内容。</li>
              <li>推荐提供 RSS / Atom 订阅源以便聚合阅读。</li>
              <li>站长可在创作工作台创建短链为 <code>links</code> 的独立页面自定义此处说明文案。</li>
            </ul>
          </div>
        </template>
      </MdcTab>
    </div>

    <PostComment
      v-if="guidePage?.allowComment !== false"
      target-type="COMMENT_TARGET_TYPE_LINKS"
      target-id="links"
    />
  </div>
</template>

<style scoped>
.links-page {
  padding: 0.5rem 0;
}

.empty-links {
  margin: 1.5rem 1rem;
  padding: 2.5rem 1.5rem;
  text-align: center;
}

.empty-icon {
  margin-bottom: 0.4rem;
  font-size: 2rem;
  color: var(--c-primary);
}

.links-tabs-section {
  margin: 2rem 1rem 1rem;
}

.my-feed-panel {
  display: grid;
  gap: 1rem;
  max-width: 36rem;
  margin-top: 0.75rem;
}

.my-feed-preview {
  width: fit-content;
}
</style>
