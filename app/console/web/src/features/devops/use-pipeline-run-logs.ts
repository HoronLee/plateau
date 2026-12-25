import { useCallback, useEffect, useRef, useState } from "react"
import type {
  PipelineRunStorageSource,
  PipelineTaskState,
  WatchPipelineRunLogsResponse,
} from "@plateau/api/plateau/devops/v1"
import type { SSEConnectionState } from "@servora/proto-utils/client"
import { classifyApiError } from "@servora/proto-utils/errors"

import { handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError, type ConsoleErrorFeedback } from "@/api/errors"
import { createDevOpsApi } from "./api"
import { isPipelineTaskActive } from "./model"

export const MAX_LINES_PER_STEP = 10_000

export interface PipelineRunLogState {
  linesByStep: Record<string, string[]>
  truncatedSteps: Record<string, boolean>
  storageSource?: PipelineRunStorageSource
  connection?: SSEConnectionState
  eof: boolean
  error?: ConsoleErrorFeedback
  reconnect: () => void
}

interface UsePipelineRunLogsOptions {
  runName?: string
  taskName?: string
  taskState?: PipelineTaskState
  runActive: boolean
}

export function usePipelineRunLogs({
  runName,
  taskName,
  taskState,
  runActive,
}: UsePipelineRunLogsOptions): PipelineRunLogState {
  const [linesByStep, setLinesByStep] = useState<Record<string, string[]>>({})
  const [truncatedSteps, setTruncatedSteps] = useState<Record<string, boolean>>({})
  const [storageSource, setStorageSource] = useState<PipelineRunStorageSource>()
  const [connection, setConnection] = useState<SSEConnectionState>()
  const [eof, setEof] = useState(false)
  const [error, setError] = useState<ConsoleErrorFeedback>()
  const [retryCount, setRetryCount] = useState(0)

  const pendingRef = useRef<WatchPipelineRunLogsResponse[]>([])
  const rafRef = useRef<number | null>(null)
  const eofRef = useRef(false)

  const reconnect = useCallback(() => {
    setRetryCount((value) => value + 1)
  }, [])

  const shouldFollow = runActive || isPipelineTaskActive(taskState)
  const skipped = taskState === "PIPELINE_TASK_STATE_SKIPPED"

  useEffect(() => {
    pendingRef.current = []
    eofRef.current = false
    if (rafRef.current !== null) {
      cancelAnimationFrame(rafRef.current)
      rafRef.current = null
    }

    setLinesByStep({})
    setTruncatedSteps({})
    setStorageSource(undefined)
    setError(undefined)

    if (!runName || !taskName || skipped) {
      setConnection(undefined)
      setEof(true)
      return
    }

    setConnection(undefined)
    setEof(false)

    const controller = new AbortController()
    const { signal } = controller

    function flushPending() {
      rafRef.current = null
      if (signal.aborted || pendingRef.current.length === 0) return
      const chunks = pendingRef.current
      pendingRef.current = []

      let nextSource: PipelineRunStorageSource | undefined
      let reachedEof = false
      const lineUpdates = new Map<string, string[]>()
      const truncatedUpdates: Record<string, boolean> = {}

      for (const chunk of chunks) {
        if (chunk.storageSource) {
          nextSource = chunk.storageSource
        }
        const key = chunk.stepName || "__default__"
        if (chunk.lines && chunk.lines.length > 0) {
          const existing = lineUpdates.get(key)
          if (existing) existing.push(...chunk.lines)
          else lineUpdates.set(key, [...chunk.lines])
        }
        if (chunk.truncated) {
          truncatedUpdates[key] = true
        }
        if (chunk.eof) {
          reachedEof = true
        }
      }

      if (lineUpdates.size > 0) {
        setLinesByStep((prev) => {
          const next = { ...prev }
          for (const [stepKey, incoming] of lineUpdates) {
            const merged = next[stepKey] ? [...next[stepKey], ...incoming] : incoming
            if (merged.length > MAX_LINES_PER_STEP) {
              next[stepKey] = merged.slice(merged.length - MAX_LINES_PER_STEP)
              truncatedUpdates[stepKey] = true
            } else {
              next[stepKey] = merged
            }
          }
          return next
        })
      }

      if (Object.keys(truncatedUpdates).length > 0) {
        setTruncatedSteps((prev) => ({ ...prev, ...truncatedUpdates }))
      }
      if (nextSource) {
        setStorageSource(nextSource)
      }
      if (reachedEof) {
        eofRef.current = true
        setEof(true)
      }
    }

    function scheduleFlush() {
      if (rafRef.current !== null) return
      rafRef.current = requestAnimationFrame(flushPending)
    }

    const { pipelineRunService } = createDevOpsApi(signal, {
      reconnectOnClose: false,
      onStateChange(state) {
        if (signal.aborted) return
        setConnection(state)
        if (state === "complete") {
          flushPending()
          eofRef.current = true
          setEof(true)
        }
      },
    })

    const stream = pipelineRunService.WatchPipelineRunLogs({
      name: runName,
      taskName,
      follow: shouldFollow,
    })

    const unsubscribe = stream.onEvent((chunk) => {
      if (signal.aborted) return
      pendingRef.current.push(chunk)
      if (chunk.eof) {
        eofRef.current = true
        flushPending()
      } else {
        scheduleFlush()
      }
    })

    stream.onError((err) => {
      if (signal.aborted || eofRef.current) return
      flushPending()
      const { kind } = classifyApiError(err)
      if (kind === "cancelled") return
      handleIfUnauthenticated(err)
      setError(resolveConsoleError(err, "日志连接已中断，请重试。"))
    })

    return () => {
      unsubscribe()
      stream.close()
      controller.abort()
      if (rafRef.current !== null) {
        cancelAnimationFrame(rafRef.current)
        rafRef.current = null
      }
      pendingRef.current = []
    }
  }, [runName, taskName, skipped, shouldFollow, retryCount])

  return {
    linesByStep,
    truncatedSteps,
    storageSource,
    connection,
    eof,
    error,
    reconnect,
  }
}
