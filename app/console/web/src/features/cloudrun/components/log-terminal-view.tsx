import { useCallback, useEffect, useLayoutEffect, useState } from "react"
import type { Revision, WatchRevisionLogsRequest } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { classifyApiError } from "@servora/proto-utils/client"
import { Terminal, useTerminal } from "@wterm/react"
import "@wterm/react/css"
import { Download, Eraser, Pause, Play, RefreshCw } from "lucide-react"

import { GATEWAY_LOGOUT_PATH, handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError, type ConsoleErrorFeedback } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { createCloudRunApi, useRevision } from "../api"
import { LogBuffer, MAX_LOG_LINES } from "../log-buffer"
import { revisionLogRequest, subscribeRevisionLogs } from "../revision-log-stream"

const noop = () => {}

function useRevisionLogStream(request: WatchRevisionLogsRequest | undefined, paused: boolean) {
  const { ref, write } = useTerminal()
  const [init, setInit] = useState<"loading" | "ready" | "failed">("loading")
  const [buffer] = useState(() => new LogBuffer())
  const [summary, setSummary] = useState({
    pods: [] as string[], total: 0, matches: 0, receivedAt: undefined as number | undefined,
  })
  const [failure, setFailure] = useState<ConsoleErrorFeedback>()
  const { name, podName, tailLines, sinceSeconds, previous, follow } = request ?? {}

  const paint = useCallback((keyword?: string) => {
    const { reset, output, ...next } = buffer.flush(keyword)
    const terminal = ref.current?.instance
    if (reset && terminal) {
      terminal.setScrollbackLines(0)
      write("\x1b[2J\x1b[H")
      terminal.setScrollbackLines(MAX_LOG_LINES)
    }
    if (output) write(output)
    setSummary(next)
  }, [buffer, ref, write])

  const clear = useCallback(() => {
    buffer.clear()
    paint()
  }, [buffer, paint])

  useLayoutEffect(() => {
    if (init !== "ready" || paused) return
    clear()
    setFailure(undefined)
    if (!name) return

    function report(error: unknown) {
      if (classifyApiError(error).kind === "cancelled") return
      handleIfUnauthenticated(error)
      setFailure(resolveConsoleError(error, "未能读取日志，请查看诊断事件或重新连接。"))
    }

    try {
      const stream = createCloudRunApi().revisionService.WatchRevisionLogs({
        name, podName, tailLines, sinceSeconds, previous, follow,
      })
      return subscribeRevisionLogs(stream, buffer, paint, report)
    } catch (error) {
      report(error)
    }
  }, [buffer, clear, follow, init, name, paint, paused, podName, previous, sinceSeconds, tailLines])

  function download(revisionName: string) {
    const url = URL.createObjectURL(new Blob([buffer.download()], { type: "text/plain;charset=utf-8" }))
    const link = document.createElement("a")
    link.href = url
    link.download = `${RevisionName.parse(revisionName).revision}.log`
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 0)
  }

  return { ref, init, setInit, summary, failure, clear, paint, download }
}

export function LogTerminalView({ name, listed }: { name: string; listed?: Revision }) {
  const [refresh, setRefresh] = useState<"initial" | "pending" | "done">("initial")
  const lookup = listed && refresh === "initial" ? undefined : name
  const { data, isFetching, error, refetch } = useRevision(lookup)
  const loading = refresh === "pending" || Boolean(lookup && isFetching)
  const revision = lookup ? data : listed
  const [podName, setPodName] = useState("")
  const [tailLines, setTailLines] = useState(100)
  const [sinceSeconds, setSinceSeconds] = useState<number>()
  const [previous, setPrevious] = useState(false)
  const [paused, setPaused] = useState(false)

  useEffect(() => {
    if (refresh !== "pending" || !lookup) return
    void refetch({ cancelRefetch: false }).then(() => setRefresh("done"))
  }, [lookup, refetch, refresh])

  const available = !loading && !error && revision?.name === name
  const request = available ? revisionLogRequest(revision, { podName, tailLines, sinceSeconds, previous }) : undefined
  const { ref, init, setInit, summary, failure, clear, paint, download } = useRevisionLogStream(request, paused)
  const idle = available && !request

  return (
    <div className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Select value={podName || "@all"} onValueChange={(value) => {
          setPodName(value === "@all" ? "" : value)
          setPaused(false)
        }}>
          <SelectTrigger aria-label="实例" className="min-w-0 max-w-full rounded-md sm:max-w-72">
            <SelectValue />
          </SelectTrigger>
          <SelectContent position="popper" className="max-w-[90vw]">
            <SelectItem value="@all">最多 5 个实例</SelectItem>
            {summary.pods.map((pod) => (
              <SelectItem key={pod} value={pod} className="break-all font-mono text-[13px]">{pod}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={String(tailLines)} onValueChange={(value) => {
          setTailLines(Number(value))
          setPaused(false)
        }}>
          <SelectTrigger aria-label="每个实例的初始行数" className="rounded-md"><SelectValue /></SelectTrigger>
          <SelectContent>
            {[1, 50, 100, 200, 500, 1000, MAX_LOG_LINES].map((count) => (
              <SelectItem key={count} value={String(count)}>{count} 行</SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={String(sinceSeconds ?? 0)} onValueChange={(value) => {
          setSinceSeconds(Number(value) || undefined)
          setPaused(false)
        }}>
          <SelectTrigger aria-label="时间范围" className="rounded-md"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="0">不限时间</SelectItem>
            <SelectItem value="60">最近 1 分钟</SelectItem>
            <SelectItem value="300">最近 5 分钟</SelectItem>
            <SelectItem value="900">最近 15 分钟</SelectItem>
            <SelectItem value="3600">最近 1 小时</SelectItem>
            <SelectItem value="21600">最近 6 小时</SelectItem>
            <SelectItem value="86400">最近 24 小时</SelectItem>
          </SelectContent>
        </Select>
        <label className="inline-flex items-center gap-2 px-1">
          <Switch checked={previous} onCheckedChange={(value) => {
            setPrevious(value)
            setPaused(false)
          }} />
          上次容器日志
        </label>
        <Button variant="outline" disabled={previous || !request || init !== "ready" || !!failure}
          onClick={() => setPaused(!paused)}>
          {paused ? <><Play />恢复追踪</> : <><Pause />暂停追踪</>}
        </Button>
        <Button variant="outline" disabled={loading} onClick={() => {
          setPaused(false)
          setRefresh("pending")
        }}>
          <RefreshCw />{previous ? "重新查询" : "重新连接"}
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          type="search" aria-label="筛选日志" placeholder="筛选日志" autoComplete="off" spellCheck={false}
          className="min-w-32 flex-1 rounded-md sm:max-w-64" onChange={(event) => paint(event.target.value)}
        />
        <Button size="icon" variant="ghost" title="清屏" aria-label="清屏" onClick={clear}><Eraser /></Button>
        <Button size="icon" variant="ghost" title="下载日志" aria-label="下载日志"
          disabled={!request || !summary.matches} onClick={() => download(name)}><Download /></Button>
        <span className="ml-auto text-[13px] text-muted-foreground">
          {summary.total > 0 && `${summary.matches} / ${summary.total} 条 · `}
          {summary.receivedAt && `最近收到 ${new Date(summary.receivedAt).toLocaleTimeString()} · `}
          {paused ? "已暂停" : previous ? "上次容器" : "实时模式"}
        </span>
      </div>
      {loading ? <p role="status">正在读取版本状态…</p> : !available ? (
        <p role="alert" className="text-status-danger">
          {resolveConsoleError(error, "指定版本不可用，请重新选择。").message}
        </p>
      ) : idle ? <p role="status">当前 0 个实例</p> : failure ? (
        <p role="alert" className="text-status-danger">
          {failure.message} {failure.isUnauthenticated && <a className="underline" href={GATEWAY_LOGOUT_PATH}>重新登录</a>}
        </p>
      ) : null}
      {init === "failed" ? (
        <div role="alert" className="flex items-center gap-2 text-status-danger">
          日志终端初始化失败。
          <Button variant="outline" onClick={() => setInit("loading")}><RefreshCw />重试</Button>
        </div>
      ) : (
        <div className="relative min-w-0">
          <Terminal
            ref={ref} autoResize cursorBlink={false} scrollbackLines={MAX_LOG_LINES} onData={noop}
            onReady={() => setInit("ready")} onError={() => setInit("failed")}
            onKeyDownCapture={(event) => {
              if (event.key === "Tab" || ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "f")) {
                event.stopPropagation()
              }
            }}
            aria-label="只读容器日志" className="cloudrun-log-terminal border border-border"
          />
          {!summary.matches && !failure && request && (
            <p className="pointer-events-none absolute inset-0 grid place-items-center text-muted-foreground">
              {init === "loading" ? "正在初始化终端…" : summary.total ? "没有匹配的日志" : "暂无日志"}
            </p>
          )}
        </div>
      )}
    </div>
  )
}
