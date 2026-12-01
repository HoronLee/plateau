import { createHttpClient, createTransport } from '@servora/plateau-utils/client'
import { createAttachmentServiceClient } from '@plateau/api/plateau/blog/attachment/v1'
import { createAuthServiceClient } from '@plateau/api/plateau/blog/auth/v1'
import { createCategoryServiceClient } from '@plateau/api/plateau/blog/category/v1'
import { createCommentServiceClient } from '@plateau/api/plateau/blog/comment/v1'
import { createLinkServiceClient } from '@plateau/api/plateau/blog/link/v1'
import { createPageServiceClient } from '@plateau/api/plateau/blog/page/v1'
import { createPostServiceClient } from '@plateau/api/plateau/blog/post/v1'
import { createProfileServiceClient } from '@plateau/api/plateau/blog/profile/v1'
import { createSiteServiceClient } from '@plateau/api/plateau/blog/site/v1'
import { createTagServiceClient } from '@plateau/api/plateau/blog/tag/v1'

export type BlogClients = ReturnType<typeof buildBlogClients>

function buildBlogClients(baseURL: string, headers?: Record<string, string>) {
  const httpClient = createHttpClient({
    service: 'plateau.blog',
    baseURL,
    headers,
    credentials: 'same-origin',
  })
  const transport = createTransport(httpClient)
  return {
    auth: createAuthServiceClient(transport),
    profile: createProfileServiceClient(transport),
    site: createSiteServiceClient(transport),
    category: createCategoryServiceClient(transport),
    tag: createTagServiceClient(transport),
    post: createPostServiceClient(transport),
    attachment: createAttachmentServiceClient(transport),
    page: createPageServiceClient(transport),
    link: createLinkServiceClient(transport),
    comment: createCommentServiceClient(transport),
  }
}

let browserClients: BlogClients | undefined

export function useBlogApi(): BlogClients {
  if (import.meta.server) {
    const config = useRuntimeConfig()
    const reqHeaders = useRequestHeaders(['cookie'])
    const headers: Record<string, string> = {}
    if (reqHeaders.cookie) {
      headers.cookie = reqHeaders.cookie
    }
    return buildBlogClients(config.internalApiBase, headers)
  }
  if (!browserClients) {
    browserClients = buildBlogClients('/')
  }
  return browserClients
}
