import type { LogEntry, Revision, WatchRevisionLogsRequest } from "@plateau/api/plateau/cloudrun/v1"
import type { SSEConnectionState } from "@servora/proto-utils/client"
import type { ServerStream } from "@servora/proto-utils/transport"

import { type LogBuffer, type LogFilter, MAX_LOG_LINES } from "./log-buffer.ts"

export type LogConnection = SSEConnectionState

export function revisionLogRequest(
  { name }: Revision,
  filter: LogFilter,
  previous: boolean
): WatchRevisionLogsRequest | undefined {
  if (!previous && filter.endTime) return
  return { name, ...filter, tailLines: previous ? MAX_LOG_LINES : 100, follow: !previous, previous }
}

export function subscribeRevisionLogs(
  stream: ServerStream<LogEntry>,
  buffer: LogBuffer,
  onBatch: () => void,
  onError: (error: Error) => void
) {
  let closed = false
  let timer: ReturnType<typeof setTimeout> | undefined
  function flush() {
    clearTimeout(timer)
    timer = undefined
    if (buffer.hasPending) onBatch()
  }
  const unsubscribe = stream.onEvent((entry) => {
    if (closed) return
    buffer.append(entry)
    if (buffer.batchFull) flush()
    else if (buffer.hasPending) timer ??= setTimeout(flush, 50)
  })
  stream.onError((error) => {
    if (closed) return
    flush()
    onError(error)
  })

  return () => {
    closed = true
    clearTimeout(timer)
    buffer.discardPending()
    unsubscribe()
    stream.close()
  }
}
