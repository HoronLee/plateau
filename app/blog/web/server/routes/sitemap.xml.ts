import { setHeader } from 'h3'
import { buildSitemapXml } from '../../app/utils/feeds'
import { createServerBlogClients } from '../utils/blogApi'

export default defineEventHandler(async (event) => {
  const config = useRuntimeConfig(event)
  const clients = createServerBlogClients(event)
  const [postsRes, catsRes, tagsRes, authorsRes, navRes] = await Promise.all([
    clients.post.ListPublicPosts({ page: 1, pageSize: 100, pinnedFirst: false }).catch(() => ({ posts: [] })),
    clients.category.ListPublicCategories({}).catch(() => ({ categories: [] })),
    clients.tag.ListPublicTags({}).catch(() => ({ tags: [] })),
    clients.profile.ListPublicAuthors({}).catch(() => ({ authors: [] })),
    clients.page.ListPublicNavPages({}).catch(() => ({ items: [] })),
  ])
  setHeader(event, 'Content-Type', 'application/xml; charset=utf-8')
  setHeader(event, 'Cache-Control', 'public, max-age=600')
  return buildSitemapXml({
    origin: config.public.siteOrigin,
    posts: postsRes.posts ?? [],
    categories: catsRes.categories ?? [],
    tags: tagsRes.tags ?? [],
    authors: authorsRes.authors ?? [],
    pages: navRes.items ?? [],
  })
})
