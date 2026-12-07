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
