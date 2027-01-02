import { useCallback, useEffect, useRef, useState } from "react"
import type { WatchDeploymentLogsResponse } from "@plateau/api/plateau/devops/v1"
import type { SSEConnectionState } from "@servora/proto-utils/client"
import { classifyApiError } from "@servora/proto-utils/errors"

import { handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError, type ConsoleErrorFeedback } from "@/api/errors"
import { createDevOpsApi } from "./api"

export const MAX_DEPLOYMENT_LOG_LINES = 5_000

export interface DeploymentLogState {
  lines: string[]
  truncated: boolean
  connection?: SSEConnectionState
  eof: boolean
  error?: ConsoleErrorFeedback
  reconnect: () => void
}

interface UseDeploymentLogsOptions {
  deploymentName?: string
  podName?: string
  containerName?: string
  previous?: boolean
  enabled?: boolean
}

export function useDeploymentLogs({
  deploymentName,
  podName,
  containerName,
  previous = false,
  enabled = true,
}: UseDeploymentLogsOptions): DeploymentLogState {
  const [lines, setLines] = useState<string[]>([])
  const [truncated, setTruncated] = useState(false)
  const [connection, setConnection] = useState<SSEConnectionState>()
  const [eof, setEof] = useState(false)
  const [error, setError] = useState<ConsoleErrorFeedback>()
  const [retryCount, setRetryCount] = useState(0)

  const pendingRef = useRef<WatchDeploymentLogsResponse[]>([])
  const rafRef = useRef<number | null>(null)
  const eofRef = useRef(false)

  const reconnect = useCallback(() => {
    setRetryCount((value) => value + 1)
  }, [])

  useEffect(() => {
    pendingRef.current = []
    eofRef.current = false
    if (rafRef.current !== null) {
      cancelAnimationFrame(rafRef.current)
      rafRef.current = null
    }

    setLines([])
    setTruncated(false)
    setError(undefined)

    if (!enabled || !deploymentName || !podName) {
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

      const incoming: string[] = []
      let hitTruncated = false
      let hitEof = false

      for (const chunk of chunks) {
        if (chunk.lines && chunk.lines.length > 0) {
          incoming.push(...chunk.lines)
        }
        if (chunk.truncated) {
          hitTruncated = true
        }
        if (chunk.eof) {
          hitEof = true
        }
      }

      if (incoming.length > 0) {
        setLines((prev) => {
          const merged = prev.length > 0 ? [...prev, ...incoming] : incoming
          if (merged.length > MAX_DEPLOYMENT_LOG_LINES) {
            hitTruncated = true
            return merged.slice(merged.length - MAX_DEPLOYMENT_LOG_LINES)
          }
          return merged
        })
      }
      if (hitTruncated) {
        setTruncated(true)
      }
      if (hitEof) {
        eofRef.current = true
        setEof(true)
      }
    }

    function scheduleFlush() {
      if (rafRef.current !== null) return
      rafRef.current = requestAnimationFrame(flushPending)
    }

    const { deploymentService } = createDevOpsApi(signal, {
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

    const stream = deploymentService.WatchDeploymentLogs({
      name: deploymentName,
      podName,
      containerName: containerName?.trim() || undefined,
      previous,
      follow: !previous,
      tailLines: 500,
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
      setError(resolveConsoleError(err, "日志流已断开，请重试。"))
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
  }, [deploymentName, podName, containerName, previous, enabled, retryCount])

  return {
    lines,
    truncated,
    connection,
    eof,
    error,
    reconnect,
  }
}
