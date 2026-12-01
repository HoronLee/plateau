import { getRequestURL, proxyRequest } from 'h3'

export default defineEventHandler((event) => {
  const config = useRuntimeConfig(event)
  const incoming = getRequestURL(event)
  const target = new URL(`${incoming.pathname}${incoming.search}`, config.internalApiBase)
  return proxyRequest(event, target.href)
})
