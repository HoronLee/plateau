import { useCallback, useLayoutEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import type { ListRevisionLogsResponse, Revision } from "@plateau/api/plateau/cloudrun/v1"
import { classifyApiError } from "@servora/proto-utils/errors"
import { useTerminal } from "@wterm/react"

import { handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError, type ConsoleErrorFeedback } from "@/api/errors"
import { createCloudRunApi, refreshRevisionStatus } from "./api"
import { LogBuffer, MAX_LOG_LINES, type LogFilter, type LogSummary, type LogView } from "./log-buffer"
import { revisionLogRequest, subscribeRevisionLogs, type LogConnection } from "./revision-log-stream"

type Page = Omit<ListRevisionLogsResponse, "entries"> & { filter: LogFilter }
type Request = { filter: LogFilter; pageToken?: string }

export function useRevisionLogs({ name }: Revision) {
  const client = useQueryClient()
  const { ref, write } = useTerminal()
  const [init, setInit] = useState<"loading" | "ready" | "failed">("loading")
  const [buffer] = useState(() => new LogBuffer())
  const [summary, setSummary] = useState<LogSummary>({ total: 0, truncated: false, pods: [] })
  const [request, setRequest] = useState<Request>({ filter: {} })
  const { filter } = request
  const [page, setPage] = useState<Page>()
  const pageRequest = useRef<AbortController>(null)
  const [loading, setLoading] = useState(false)
  const [previous, setPrevious] = useState(false)
  const [paused, setPaused] = useState(false)
  const [connection, setConnection] = useState<LogConnection>()
  const [interruption, setInterruption] = useState<{ start: string; end?: string }>()
  const [queryError, setQueryError] = useState<ConsoleErrorFeedback>()
  const [streamError, setStreamError] = useState<ConsoleErrorFeedback>()
  const [retry, setRetry] = useState(0)

  const paint = useCallback((view?: LogView) => {
    const terminal = ref.current?.instance
    if (!terminal) return
    const { reset, output, ...next } = buffer.flush(view)
    if (reset) {
      terminal.setScrollbackLines(0)
      write("\x1b[2J\x1b[H")
      terminal.setScrollbackLines(MAX_LOG_LINES)
    }
    if (output) write(output)
    setSummary((last) => last.total === next.total && last.truncated === next.truncated &&
      last.pods === next.pods ? last : next)
  }, [buffer, ref, write])

  const report = useCallback((error: unknown, stream: boolean) => {
    const { httpStatus, kind } = classifyApiError(error)
    if (kind === "cancelled") return
    handleIfUnauthenticated(error)
    const feedback = resolveConsoleError(error, stream ? "日志连接已中断，请重新连接。" : "日志查询失败，请重试。")
    if (feedback.isForbidden || feedback.isUnauthenticated || httpStatus === 404) {
      pageRequest.current?.abort()
      setLoading(false)
      buffer.reset()
      paint()
      setPage(undefined)
    }
    if (stream && name && feedback.reason === "SERVICE_ERROR_REASON_CONFLICT") {
      refreshRevisionStatus(client, name)
    }
    if (stream) setStreamError(feedback)
    else setQueryError(feedback)
  }, [buffer, client, name, paint])

  // A new query owns its history cursor. Fetching an older page keeps the filter identity
  // and the live subscription intact, even if the page arrives after another live batch.
  useLayoutEffect(() => {
    if (init !== "ready") return
    const { filter, pageToken } = request
    setQueryError(undefined)
    if (!pageToken) {
      buffer.reset(filter)
      paint()
      setStreamError(undefined)
      setInterruption(undefined)
      setConnection(undefined)
    }
    if (previous) return
    const controller = new AbortController()
    pageRequest.current = controller
    const { signal } = controller
    setLoading(true)
    const { revisionService } = createCloudRunApi(signal)
    let scrollFrame: number | undefined
    void revisionService.ListRevisionLogs({ parent: name, ...filter, pageSize: 100, pageToken }).then(
      ({ entries = [], ...info }) => {
        if (signal.aborted) return
        if (pageToken) {
          if (buffer.hasPending) paint()
          buffer.prepend(entries)
        } else {
          for (const entry of entries) {
            buffer.append(entry)
            if (buffer.batchFull) paint()
          }
        }
        paint()
        setPage({ ...info, filter })
        setLoading(false)
        if (pageToken) {
          scrollFrame = requestAnimationFrame(() => {
            const element = ref.current?.instance?.element
            if (element) element.scrollTop = 0
          })
        }
      },
      (error: unknown) => {
        if (signal.aborted) return
        setLoading(false)
        report(error, false)
      }
    )
    return () => {
      controller.abort()
      if (scrollFrame !== undefined) cancelAnimationFrame(scrollFrame)
    }
  }, [buffer, init, name, paint, previous, ref, report, request])

  const hasPage = page?.filter === filter
  useLayoutEffect(() => {
    if (init !== "ready" || !hasPage || (paused && !previous)) return
    const watch = revisionLogRequest({ name }, filter, previous)
    setStreamError(undefined)
    if (!watch) return
    const controller = new AbortController()
    const { signal } = controller
    setConnection(undefined)
    const { revisionService } = createCloudRunApi(signal, {
      reconnectOnClose: Boolean(watch.follow && !previous),
      onStateChange(state) {
        if (signal.aborted) return
        setConnection(state)
        if (state === "complete" && buffer.hasPending) paint()
        const time = new Date().toLocaleTimeString()
        if (state === "disconnected") {
          setInterruption((last) => last && !last.end ? last : { start: time })
        } else if (state === "connected") {
          setInterruption((last) => last && !last.end ? { ...last, end: time } : last)
        }
      },
    })
    const stream = revisionService.WatchRevisionLogs(watch)
    const close = subscribeRevisionLogs(stream, buffer, paint, (error) => report(error, true))
    return () => {
      close()
      controller.abort()
    }
  }, [buffer, filter, hasPage, init, name, paint, paused, previous, report, retry])

  function query(next: LogFilter) {
    setPrevious(false)
    setPage(undefined)
    setRequest({ filter: next })
  }

  return {
    ref, init, setInit, summary, filter, page, loading, paused, previous, connection, interruption,
    queryError, streamError, paint, query,
    loadOlder: () => setRequest({ filter, pageToken: page?.nextPageToken }),
    showPrevious: (checked: boolean) => {
      if (checked) {
        setRequest({ filter })
        setPrevious(true)
        setLoading(false)
      } else query({ ...filter })
    },
    togglePause: () => {
      if (buffer.hasPending) paint()
      setPaused(!paused)
    },
    retry: () => {
      if (!page || queryError?.reason === "SERVICE_ERROR_REASON_INVALID_SPEC") query({ ...filter })
      else if (queryError) setRequest({ ...request })
      else setRetry((value) => value + 1)
    },
    followLatest: () => {
      setPaused(false)
      query({ ...filter, endTime: undefined })
    },
    clear: () => {
      buffer.clear()
      paint()
    },
    text: () => buffer.toPlainText(),
  }
}
