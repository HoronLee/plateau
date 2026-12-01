import { setHeader } from 'h3'
import { buildAtomXml } from '../../app/utils/feeds'
import { createServerBlogClients } from '../utils/blogApi'

export default defineEventHandler(async (event) => {
  const config = useRuntimeConfig(event)
  const clients = createServerBlogClients(event)
  const [siteRes, postsRes] = await Promise.all([
    clients.site.GetPublicSite({}).catch(() => ({ site: undefined })),
    clients.post.ListPublicPosts({ page: 1, pageSize: 30, pinnedFirst: false }).catch(() => ({ posts: [] })),
  ])
  setHeader(event, 'Content-Type', 'application/atom+xml; charset=utf-8')
  setHeader(event, 'Cache-Control', 'public, max-age=300')
  return buildAtomXml(siteRes.site, postsRes.posts ?? [], config.public.siteOrigin)
})
