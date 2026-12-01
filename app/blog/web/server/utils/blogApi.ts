import type { H3Event } from 'h3'
import { getHeader } from 'h3'
import { createHttpClient, createTransport } from '@servora/plateau-utils/client'
import { createAuthServiceClient } from '@plateau/api/plateau/blog/auth/v1'
import { createCategoryServiceClient } from '@plateau/api/plateau/blog/category/v1'
import { createPostServiceClient } from '@plateau/api/plateau/blog/post/v1'
import { createProfileServiceClient } from '@plateau/api/plateau/blog/profile/v1'
import { createSiteServiceClient } from '@plateau/api/plateau/blog/site/v1'
import { createTagServiceClient } from '@plateau/api/plateau/blog/tag/v1'

export function createServerBlogClients(event: H3Event) {
  const config = useRuntimeConfig(event)
  const cookie = getHeader(event, 'cookie')
  const headers: Record<string, string> = {}
  if (cookie) {
    headers.cookie = cookie
  }
  const httpClient = createHttpClient({
    service: 'plateau.blog',
    baseURL: config.internalApiBase,
    headers,
  })
  const transport = createTransport(httpClient)
  return {
    auth: createAuthServiceClient(transport),
    profile: createProfileServiceClient(transport),
    site: createSiteServiceClient(transport),
    category: createCategoryServiceClient(transport),
    tag: createTagServiceClient(transport),
    post: createPostServiceClient(transport),
  }
}
