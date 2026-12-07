import type { H3Event } from 'h3'
import { getHeader } from 'h3'
import { createHttpClient, createTransport } from '@horonlee/plateau-utils/client'
import {
  createAttachmentServiceClient,
  createAuthServiceClient,
  createCategoryServiceClient,
  createCommentServiceClient,
  createLinkServiceClient,
  createPageServiceClient,
  createPostServiceClient,
  createProfileServiceClient,
  createSiteServiceClient,
  createTagServiceClient,
} from '@plateau/api/plateau/blog/v1'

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
    attachment: createAttachmentServiceClient(transport),
    page: createPageServiceClient(transport),
    link: createLinkServiceClient(transport),
    comment: createCommentServiceClient(transport),
  }
}
