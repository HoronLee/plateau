<script setup lang="ts">
import { Markdown } from '@comark/vue'
import { Math as ComarkMath } from '@comark/vue/plugins/math'
import type { TocItem } from '~/utils/markdown'
import { createBlogMarkdownPlugins, preprocessMermaidFences } from '~/utils/markdown'
import MdcAlert from './mdc/MdcAlert.vue'
import MdcCodeBlock from './mdc/MdcCodeBlock.vue'
import MdcCopy from './mdc/MdcCopy.vue'
import MdcFolding from './mdc/MdcFolding.vue'
import { MdcBadge, MdcBlur, MdcKey } from './mdc/mdcInline'
import MdcLinkCard from './mdc/MdcLinkCard.vue'
import MdcMermaid from './mdc/MdcMermaid.vue'
import MdcPic from './mdc/MdcPic.vue'
import MdcQuote from './mdc/MdcQuote.vue'
import MdcTab from './mdc/MdcTab.vue'
import MdcTimeline from './mdc/MdcTimeline.vue'
import MdcTip from './mdc/MdcTip.vue'
import MdcVideoEmbed from './mdc/MdcVideoEmbed.vue'

const props = withDefaults(defineProps<{
  content?: string
  streaming?: boolean
}>(), {
  content: '',
  streaming: false,
})

const emit = defineEmits<{
  toc: [items: TocItem[]]
}>()

const preparedContent = computed(() => preprocessMermaidFences(props.content))

const plugins = createBlogMarkdownPlugins((links) => {
  emit('toc', links)
})

const whitelistedComponents = {
  pre: MdcCodeBlock,
  math: ComarkMath,
  alert: MdcAlert,
  callout: MdcAlert,
  tip: MdcTip,
  folding: MdcFolding,
  tab: MdcTab,
  tabs: MdcTab,
  pic: MdcPic,
  'video-embed': MdcVideoEmbed,
  'link-card': MdcLinkCard,
  'link-banner': MdcLinkCard,
  timeline: MdcTimeline,
  quote: MdcQuote,
  badge: MdcBadge,
  key: MdcKey,
  blur: MdcBlur,
  copy: MdcCopy,
  mermaid: MdcMermaid,
}
</script>

<template>
  <article class="article md-tech">
    <Suspense>
      <Markdown
        :value="preparedContent"
        :plugins="plugins"
        :components="whitelistedComponents"
        :streaming="streaming"
      />
      <template #fallback>
        <div class="article-loading text-muted">正在渲染正文…</div>
      </template>
    </Suspense>
  </article>
</template>

<style scoped>
.article-loading {
  padding: 1rem 0;
  font-size: 0.9rem;
}
</style>
