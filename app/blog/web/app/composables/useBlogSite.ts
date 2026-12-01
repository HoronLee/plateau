import type { Category } from '@plateau/api/plateau/blog/category/v1'
import type { NavPageItem } from '@plateau/api/plateau/blog/page/v1'
import type { GetPublicSiteResponse } from '@plateau/api/plateau/blog/site/v1'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'
import type { TocItem } from '~/utils/markdown'

export interface LightboxPayload {
  src: string
  caption?: string
}

export function useBlogLayoutState() {
  const mobileDrawer = useState<'none' | 'sidebar' | 'aside'>('blog:mobile-drawer', () => 'none')
  const searchOpen = useState<boolean>('blog:search-open', () => false)
  const activeToc = useState<TocItem[]>('blog:active-toc', () => [])
  const lightbox = useState<LightboxPayload | null>('blog:lightbox', () => null)

  function toggleMobileDrawer(target: 'sidebar' | 'aside') {
    mobileDrawer.value = mobileDrawer.value === target ? 'none' : target
  }

  function closeMobileDrawer() {
    mobileDrawer.value = 'none'
  }

  function openSearch() {
    mobileDrawer.value = 'none'
    searchOpen.value = true
  }

  function closeSearch() {
    searchOpen.value = false
  }

  function openLightbox(src: string, caption?: string) {
    if (!src) return
    lightbox.value = { src, caption }
  }

  function closeLightbox() {
    lightbox.value = null
  }

  return {
    mobileDrawer,
    searchOpen,
    activeToc,
    lightbox,
    toggleMobileDrawer,
    closeMobileDrawer,
    openSearch,
    closeSearch,
    openLightbox,
    closeLightbox,
  }
}

interface PublicBootstrapPayload {
  siteBundle: GetPublicSiteResponse
  categories: Category[]
  tags: Tag[]
  navPages: NavPageItem[]
}

export function usePublicSiteData() {
  const api = useBlogApi()

  const asyncState = useAsyncData<PublicBootstrapPayload>(
    'blog:public-bootstrap',
    async () => {
      const [siteBundle, catRes, tagRes, navRes] = await Promise.all([
        api.site.GetPublicSite({}).catch((): GetPublicSiteResponse => ({
          site: {
            title: 'Plateau Blog',
            subtitle: 'Engineering & Architecture Insights',
            description: 'Official technical publication powered by Plateau.',
            footerText: '© Plateau Engineering',
          },
          publishedPostCount: '0',
          categoryCount: '0',
          tagCount: '0',
          totalWordCount: '0',
        })),
        api.category.ListPublicCategories({}).catch(() => ({ categories: [] as Category[] })),
        api.tag.ListPublicTags({}).catch(() => ({ tags: [] as Tag[] })),
        api.page.ListPublicNavPages({}).catch(() => ({ items: [] as NavPageItem[] })),
      ])

      return {
        siteBundle,
        categories: catRes.categories ?? [],
        tags: tagRes.tags ?? [],
        navPages: navRes.items ?? [],
      }
    },
    { dedupe: 'defer' },
  )

  const siteBundle = computed(() => asyncState.data.value?.siteBundle)
  const categories = computed(() => asyncState.data.value?.categories ?? [])
  const tags = computed(() => asyncState.data.value?.tags ?? [])
  const navPages = computed(() => asyncState.data.value?.navPages ?? [])

  return {
    siteBundle,
    categories,
    tags,
    navPages,
    suspense: asyncState,
    refresh: asyncState.refresh,
  }
}
