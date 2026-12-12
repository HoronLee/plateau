import type { ListRevisionsResponse, LogEntry, Revision, WatchRevisionLogsRequest } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import type { ServerStream } from "@servora/proto-utils/transport"

import type { LogBuffer } from "./log-buffer.ts"
import { revisionOptions } from "./traffic.ts"

export function revisionLogTarget(serviceName: string, pages?: ListRevisionsResponse[], revisionId?: string) {
  const options = revisionOptions({ name: serviceName }, pages)
  const ids = Array.from(options.keys(), (name) => RevisionName.parse(name).revision)
  const parent = ServiceName.tryParse(serviceName)
  const revision = revisionId ?? ids[0]
  const name = parent && !ServiceName.containsWildcard(parent) && revision &&
    /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$/.test(revision)
    ? RevisionName.format({ ...parent, revision }) : undefined
  return { ids, name, listed: name ? options.get(name) : undefined }
}

export function revisionLogRequest(
  revision: Revision,
  { podName, tailLines = 100, sinceSeconds, previous = false }: Omit<WatchRevisionLogsRequest, "name" | "follow"> = {}
) {
  const { name, conditions, reconciling, desiredReplicas = 0, actualReplicas = 0 } = revision
  if (
    !previous && !reconciling && desiredReplicas === 0 && actualReplicas === 0 &&
    conditions?.some(({ type, status }) => type === "Ready" && status === "CONDITION_STATUS_TRUE") &&
    conditions.some(({ type, status }) => type === "Active" && status === "CONDITION_STATUS_FALSE")
  ) return

  return {
    name, tailLines, follow: !previous, previous,
    ...(podName && { podName }),
    ...(sinceSeconds !== undefined && { sinceSeconds }),
  } satisfies WatchRevisionLogsRequest
}

export function subscribeRevisionLogs(
  stream: ServerStream<LogEntry>,
  buffer: LogBuffer,
  onBatch: () => void,
  onError: (error: Error) => void
) {
  let closed = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const unsubscribe = stream.onEvent((entry) => {
    if (closed) return
    buffer.append(entry)
    timer ??= setTimeout(() => {
      timer = undefined
      if (buffer.hasPending) onBatch()
    }, 50)
  })
  stream.onError((error) => {
    if (!closed) onError(error)
  })

  return () => {
    closed = true
    clearTimeout(timer)
    buffer.discardPending()
    unsubscribe()
    stream.close()
  }
}
