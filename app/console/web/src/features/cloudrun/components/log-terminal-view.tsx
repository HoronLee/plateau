import { useState } from "react"
import type { Revision } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { Terminal } from "@wterm/react"
import "@wterm/react/css"
import { ArrowUp, Copy, Download, Eraser, Pause, Play, RefreshCw, Search } from "lucide-react"
import { toast } from "sonner"

import { GATEWAY_LOGOUT_PATH } from "@/api/client"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { formatDateTime } from "@/lib/resource-names"
import { MAX_LOG_LINES, type LogView } from "../log-buffer"
import { useRevisionLogs } from "../use-revision-logs"

function emptyMessage(revision: Revision) {
  const reason = revision.deployment?.diagnostic?.reason
  if (reason === "DIAGNOSTIC_REASON_IMAGE_PULL_FAILED" || reason === "DIAGNOSTIC_REASON_CONFIGURATION_ERROR" ||
    reason === "DIAGNOSTIC_REASON_SCHEDULING_FAILED") {
    return "应用未能启动，请查看上方诊断或版本事件。"
  }
  if (revision.deployment?.phase === "DEPLOYMENT_PHASE_SCALED_TO_ZERO") {
    return "版本已缩零，所选时段暂无日志。查询日志不会唤醒实例。"
  }
  return "所选时段暂无匹配的日志。新输出可能仍在采集中。"
}

export function LogTerminalView({ revision }: { revision: Revision }) {
  const logs = useRevisionLogs(revision)
  const { summary, page, filter, previous, paused, connection, interruption, queryError, streamError } = logs
  const [view, setView] = useState<LogView>("readable")
  const [keyword, setKeyword] = useState("")
  const [range, setRange] = useState("all")
  const [start, setStart] = useState("")
  const [end, setEnd] = useState("")
  const [invalid, setInvalid] = useState(false)
  const retention = page?.retentionStartTime
  const expired = retention && filter.endTime && Date.parse(filter.endTime) <= Date.parse(retention)
  const live = !previous && !filter.endTime
  const failure = queryError ?? streamError
  const status = !page && failure ? "读取失败" : previous ? "上次容器" :
    !live ? "历史日志" : paused ? "已暂停" : streamError ? "追踪已停止" :
      connection === "disconnected" ? "正在重连…" : connection === "connected" ? "追踪中" : "正在读取…"

  function search(podUid: string | undefined, selection = range) {
    const custom = selection === "custom"
    const startTime = custom ? (start ? new Date(start).toISOString() : undefined) :
      selection === "all" ? undefined : new Date(Date.now() - Number(selection) * 60_000).toISOString()
    const endTime = custom && end ? new Date(end).toISOString() : undefined
    if (startTime && endTime && startTime >= endTime) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    logs.query({ keyword: keyword || undefined, podUid, startTime, endTime })
  }

  function changeView(next: LogView) {
    setView(next)
    logs.paint(next)
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(logs.text())
      toast.success("已复制应用原文")
    } catch {
      toast.error("无法复制，请允许访问剪贴板或下载原文。")
    }
  }

  function download() {
    const url = URL.createObjectURL(new Blob([logs.text()], { type: "text/plain;charset=utf-8" }))
    const link = document.createElement("a")
    link.href = url
    link.download = `${RevisionName.parse(revision.name!).revision}.log`
    link.click()
    setTimeout(() => URL.revokeObjectURL(url), 0)
  }

  return (
    <section aria-label="版本日志" className="min-w-0 space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <Select value={filter.podUid ?? "@all"} onValueChange={(uid) => search(uid === "@all" ? undefined : uid)}>
          <SelectTrigger aria-label="实例" className="min-w-0 max-w-full rounded-md sm:max-w-72">
            <SelectValue />
          </SelectTrigger>
          <SelectContent position="popper" className="max-w-[90vw]">
            <SelectItem value="@all">全部实例</SelectItem>
            {summary.pods.map(({ uid, label, name }) => (
              <SelectItem key={uid} value={uid} className="break-all font-mono text-[13px]">
                {label} · {name || uid}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={range} onValueChange={(value) => {
          setRange(value)
          if (value !== "custom") search(filter.podUid, value)
        }}>
          <SelectTrigger aria-label="时间范围" className="rounded-md"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">保留期内</SelectItem>
            <SelectItem value="1">最近 1 分钟</SelectItem>
            <SelectItem value="5">最近 5 分钟</SelectItem>
            <SelectItem value="15">最近 15 分钟</SelectItem>
            <SelectItem value="60">最近 1 小时</SelectItem>
            <SelectItem value="360">最近 6 小时</SelectItem>
            <SelectItem value="1440">最近 24 小时</SelectItem>
            <SelectItem value="custom">自定义时间</SelectItem>
          </SelectContent>
        </Select>
        {page?.hasPrevious && (
          <label className="inline-flex items-center gap-2 px-1">
            <Switch checked={previous} onCheckedChange={logs.showPrevious} />上次容器日志
          </label>
        )}
        {!previous && filter.endTime && (
          <Button variant="outline" onClick={() => {
            setEnd("")
            setInvalid(false)
            logs.followLatest()
          }}><Play />追踪最新</Button>
        )}
        {live && (
          <Button variant="outline" disabled={!page || !!streamError} onClick={logs.togglePause}>
            {paused ? <><Play />恢复追踪</> : <><Pause />暂停追踪</>}
          </Button>
        )}
        <span className="ml-auto text-[13px] text-muted-foreground" role="status">{status}</span>
      </div>
      <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => {
        event.preventDefault()
        search(filter.podUid)
      }}>
        {range === "custom" && (
          <div className="flex w-full min-w-0 flex-wrap items-center gap-2">
            <label className="flex min-w-0 items-center gap-2 whitespace-nowrap">
              开始<Input type="datetime-local" step="1" className="rounded-md" value={start}
                onChange={(event) => setStart(event.target.value)} />
            </label>
            <label className="flex min-w-0 items-center gap-2 whitespace-nowrap">
              结束<Input type="datetime-local" step="1" className="rounded-md" value={end} aria-invalid={invalid}
                onChange={(event) => setEnd(event.target.value)} />
            </label>
            {invalid ? <span role="alert" className="text-status-danger">结束时间须晚于开始时间。</span> : (
              <span className="text-[13px] text-muted-foreground">本地时间，不含结束时刻。留空结束时间可继续追踪。</span>
            )}
          </div>
        )}
        <Input type="search" aria-label="筛选日志" placeholder="正文关键词，区分大小写" autoComplete="off"
          spellCheck={false} value={keyword} onChange={(event) => setKeyword(event.target.value)}
          className="min-w-40 flex-1 rounded-md sm:max-w-64" />
        <Button type="submit" variant="outline"><Search />查询</Button>
        <div role="group" aria-label="日志视图" className="inline-flex rounded-md bg-muted p-0.5">
          <Button type="button" size="sm" variant={view === "raw" ? "ghost" : "outline"}
            aria-pressed={view !== "raw"} onClick={() => changeView("readable")}>易读</Button>
          <Button type="button" size="sm" variant={view === "raw" ? "outline" : "ghost"}
            aria-pressed={view === "raw"} onClick={() => changeView("raw")}>原始输出</Button>
        </div>
        {view !== "raw" && (
          <label className="inline-flex items-center gap-2 px-1">
            <Switch checked={view === "full"} onCheckedChange={(full) => changeView(full ? "full" : "readable")} />
            完整来源
          </label>
        )}
        <div className="ml-auto flex items-center gap-1">
          <Button type="button" size="icon" variant="ghost" title="清屏" aria-label="清屏" disabled={logs.loading} onClick={logs.clear}>
            <Eraser />
          </Button>
          <Button type="button" size="icon" variant="ghost" title="复制原文" aria-label="复制原文"
            disabled={!summary.total} onClick={() => void copy()}><Copy /></Button>
          <Button type="button" size="icon" variant="ghost" title="下载原文" aria-label="下载原文"
            disabled={!summary.total} onClick={download}><Download /></Button>
        </div>
      </form>
      {failure && (
        <div role="alert" className="flex flex-wrap items-center gap-2 text-status-danger">
          {failure.message}
          {failure.isUnauthenticated ? <a className="underline" href={GATEWAY_LOGOUT_PATH}>重新登录</a> :
            !failure.isForbidden && (
              <Button variant="outline" onClick={logs.retry}>
                <RefreshCw />{queryError || !page ? "重新查询" : "重新连接"}
              </Button>
            )}
        </div>
      )}
      {interruption && !streamError && (live && !paused || previous) && (
        <p role="status" className="text-status-warning">
          {interruption.end ? `连接已恢复，可重新查询 ${interruption.start} 至 ${interruption.end} 的日志。` :
            `${interruption.start} 连接中断，正在重连。可按时间回查日志。`}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2 text-[13px] text-muted-foreground">
        {!previous && page?.nextPageToken && (
          <Button variant="ghost" size="sm" onClick={logs.loadOlder} disabled={logs.loading}>
            <ArrowUp />{logs.loading ? "正在读取…" : "加载更早日志"}
          </Button>
        )}
        {retention && <span title={retention}>可查起点 {formatDateTime(retention)}（本地时间）</span>}
        {summary.truncated && <span>缓存上限为 2,000 行或 8 MiB，请缩小时间范围回查。</span>}
        <span className="ml-auto">已加载 {summary.total} 条{view !== "raw" && " · UTC"}</span>
      </div>
      {logs.init === "failed" ? (
        <div role="alert" className="flex items-center gap-2 text-status-danger">
          日志终端初始化失败。
          <Button variant="outline" onClick={() => logs.setInit("loading")}><RefreshCw />重试</Button>
        </div>
      ) : (
        <div className="relative min-w-0">
          <Terminal
            ref={logs.ref} autoResize cursorBlink={false} scrollbackLines={MAX_LOG_LINES}
            onData={() => undefined}
            onReady={() => logs.setInit("ready")} onError={() => logs.setInit("failed")}
            onKeyDownCapture={(event) => {
              if (event.key === "Tab" || ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "f")) {
                event.stopPropagation()
              }
            }}
            aria-label="只读容器日志" className="cloudrun-log-terminal border border-border"
          />
          {!summary.total && !summary.truncated && !failure && (
            <p className="pointer-events-none absolute inset-0 grid place-items-center p-4 text-center text-muted-foreground">
              {logs.init === "loading" || logs.loading ? "正在读取日志…" : expired ? "所选时段的日志已过期。" :
                previous ? connection === "complete" ? "上次容器没有匹配的日志。" : "正在读取上次容器日志…" :
                  emptyMessage(revision)}
            </p>
          )}
        </div>
      )}
    </section>
  )
}
