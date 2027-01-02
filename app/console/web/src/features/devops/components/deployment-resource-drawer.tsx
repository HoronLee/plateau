import type {
  DeploymentResource,
  DeploymentResourceEvent,
} from "@plateau/api/plateau/devops/v1"
import {
  Check,
  Copy,
  Loader2,
  RefreshCw,
  Search,
  X,
} from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"
import { toast } from "sonner"

import { resolveConsoleError } from "@/api/errors"
import { CopyableCode } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Switch } from "@/components/ui/switch"
import { cn } from "@/lib/utils"
import { parseAnsiSegments, stripAnsi } from "../ansi"
import { useDeploymentResourceInspect } from "../api"
import { resolveDeploymentStatusBadge } from "../deployment-status"
import { formatRelativeTimestamp } from "../model"
import {
  MAX_DEPLOYMENT_LOG_LINES,
  useDeploymentLogs,
} from "../use-deployment-logs"
import { DeploymentStatusBadge } from "./deployment-detail"
import { PipelineYaml } from "./pipeline-yaml"

export type ResourceDrawerTab = "logs" | "events" | "manifest"

export function DeploymentResourceDrawer({
  open,
  onOpenChange,
  deploymentName,
  targetNamespace,
  resource,
  ownedPods,
  initialTab,
  onSelectPod,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  deploymentName?: string
  targetNamespace?: string
  resource?: DeploymentResource
  ownedPods: readonly DeploymentResource[]
  initialTab?: ResourceDrawerTab
  onSelectPod: (pod: DeploymentResource) => void
}) {
  const isPod = resource?.kind === "Pod"
  const [activeTab, setActiveTab] = useState<ResourceDrawerTab>("events")
  const [selectedContainer, setSelectedContainer] = useState("")
  const [previousLogs, setPreviousLogs] = useState(false)
  const [keyword, setKeyword] = useState("")
  const [copiedLogs, setCopiedLogs] = useState(false)
  const logViewportRef = useRef<HTMLDivElement | null>(null)

  const inspectQuery = useDeploymentResourceInspect(
    deploymentName,
    resource
      ? {
          group: resource.group,
          kind: resource.kind ?? "",
          resourceName: resource.resourceName ?? "",
        }
      : undefined,
    open && Boolean(resource?.kind && resource?.resourceName)
  )

  const containers = useMemo(() => {
    const fromInspect = inspectQuery.data?.containers ?? []
    if (fromInspect.length > 0) return fromInspect
    return resource?.containers ?? []
  }, [inspectQuery.data?.containers, resource?.containers])

  const hasPreviousLogs = Boolean(
    resource?.hasPreviousLogs || inspectQuery.data?.hasPreviousLogs
  )

  useEffect(() => {
    if (!open || !resource) return
    const nextTab: ResourceDrawerTab =
      initialTab && (initialTab !== "logs" || resource.kind === "Pod")
        ? initialTab
        : resource.kind === "Pod"
          ? "logs"
          : "events"
    setActiveTab(nextTab)
    setSelectedContainer(resource.containers?.[0] ?? "")
    setPreviousLogs(false)
    setKeyword("")
  }, [open, resource, initialTab])

  useEffect(() => {
    if (!isPod || containers.length === 0) return
    if (!selectedContainer || !containers.includes(selectedContainer)) {
      setSelectedContainer(containers[0])
    }
  }, [isPod, containers, selectedContainer])

  const logsState = useDeploymentLogs({
    deploymentName,
    podName: isPod ? resource?.resourceName : undefined,
    containerName: selectedContainer || undefined,
    previous: previousLogs && hasPreviousLogs,
    enabled: open && isPod && activeTab === "logs",
  })

  const filteredLines = useMemo(() => {
    const term = keyword.trim().toLowerCase()
    if (!term) return logsState.lines
    return logsState.lines.filter((line) =>
      stripAnsi(line).toLowerCase().includes(term)
    )
  }, [logsState.lines, keyword])

  useEffect(() => {
    const el = logViewportRef.current
    if (!el || activeTab !== "logs") return
    el.scrollTop = el.scrollHeight
  }, [filteredLines.length, activeTab])

  async function copyVisibleLogs() {
    if (filteredLines.length === 0) return
    try {
      const plain = filteredLines.map((line) => stripAnsi(line)).join("\n")
      await navigator.clipboard.writeText(plain)
      setCopiedLogs(true)
      toast.success("已复制日志")
      window.setTimeout(() => setCopiedLogs(false), 1600)
    } catch {
      toast.error("复制失败，请手动复制。")
    }
  }

  const badge = resource
    ? resolveDeploymentStatusBadge({
        syncState: resource.syncState,
        healthState: resource.healthState,
        kind: resource.kind,
      })
    : undefined

  const tabs: { id: ResourceDrawerTab; label: string }[] = isPod
    ? [
        { id: "logs", label: "日志" },
        { id: "events", label: "事件" },
        { id: "manifest", label: "清单" },
      ]
    : [
        { id: "events", label: "事件" },
        { id: "manifest", label: "清单" },
      ]

  const namespaceLabel = resource?.namespace || targetNamespace || ""

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="w-full gap-0 p-0 sm:max-w-2xl"
      >
        <SheetHeader className="border-b border-border px-5 py-4 pr-12">
          <div className="flex flex-wrap items-center gap-2">
            {resource?.kind && (
              <span className="rounded-sm bg-muted px-2 py-0.5 font-mono text-xs text-muted-foreground">
                {resource.kind}
              </span>
            )}
            <SheetTitle className="font-mono text-base break-all">
              {resource?.resourceName || "资源详情"}
            </SheetTitle>
            {badge && <DeploymentStatusBadge badge={badge} />}
          </div>
          <SheetDescription className="flex flex-wrap items-center gap-2 pt-1 text-xs">
            {namespaceLabel && (
              <>
                <span>命名空间</span>
                <CopyableCode value={namespaceLabel} />
              </>
            )}
            {resource?.summary && (
              <span className="text-muted-foreground">{resource.summary}</span>
            )}
          </SheetDescription>
        </SheetHeader>

        <div
          role="tablist"
          aria-label="资源排障视图"
          className="flex items-center gap-1 border-b border-border bg-muted/30 px-5"
        >
          {tabs.map((tab) => {
            const selected = activeTab === tab.id
            return (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={selected}
                onClick={() => setActiveTab(tab.id)}
                className={cn(
                  "relative px-3 py-2.5 text-[13px] font-medium transition-colors",
                  selected
                    ? "text-foreground after:absolute after:inset-x-0 after:bottom-0 after:h-0.5 after:bg-primary"
                    : "text-muted-foreground hover:text-foreground"
                )}
              >
                {tab.label}
              </button>
            )
          })}
        </div>

        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto p-5">
          {activeTab === "logs" && isPod && (
            <div className="flex min-h-0 flex-1 flex-col gap-3">
              <div className="flex flex-wrap items-center gap-2">
                {ownedPods.length > 1 && (
                  <Select
                    value={resource?.resourceName ?? ""}
                    onValueChange={(nextPodName) => {
                      const matched = ownedPods.find(
                        (item) => item.resourceName === nextPodName
                      )
                      if (matched) onSelectPod(matched)
                    }}
                  >
                    <SelectTrigger
                      aria-label="切换实例"
                      className="h-8 w-auto min-w-44 font-mono text-xs"
                    >
                      <SelectValue placeholder="选择实例" />
                    </SelectTrigger>
                    <SelectContent>
                      {ownedPods.map((pod) => (
                        <SelectItem
                          key={pod.uid || pod.resourceName}
                          value={pod.resourceName ?? ""}
                        >
                          <span className="font-mono text-xs">
                            {pod.resourceName}
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}

                {containers.length > 1 && (
                  <Select
                    value={selectedContainer}
                    onValueChange={setSelectedContainer}
                  >
                    <SelectTrigger
                      aria-label="切换容器"
                      className="h-8 w-auto min-w-32 font-mono text-xs"
                    >
                      <SelectValue placeholder="选择容器" />
                    </SelectTrigger>
                    <SelectContent>
                      {containers.map((name) => (
                        <SelectItem key={name} value={name}>
                          <span className="font-mono text-xs">{name}</span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}

                {hasPreviousLogs && (
                  <Label className="inline-flex h-8 cursor-pointer items-center gap-2 rounded-md border border-border bg-card px-2.5 text-xs">
                    <Switch
                      checked={previousLogs}
                      onCheckedChange={setPreviousLogs}
                      aria-label="上次崩溃输出"
                    />
                    <span>上次崩溃输出</span>
                  </Label>
                )}

                <div className="ml-auto flex items-center gap-1.5">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={logsState.reconnect}
                    aria-label="刷新日志流"
                  >
                    <RefreshCw className="size-3.5" aria-hidden="true" />
                    <span>重连</span>
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={filteredLines.length === 0}
                    onClick={() => void copyVisibleLogs()}
                  >
                    {copiedLogs ? (
                      <Check className="size-3.5" aria-hidden="true" />
                    ) : (
                      <Copy className="size-3.5" aria-hidden="true" />
                    )}
                    <span>{copiedLogs ? "已复制" : "复制"}</span>
                  </Button>
                </div>
              </div>

              <div className="relative">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                <Input
                  value={keyword}
                  onChange={(e) => setKeyword(e.target.value)}
                  aria-label="筛选日志内容"
                  placeholder="筛选日志关键字"
                  className="h-8 pr-8 pl-8 text-xs"
                />
                {keyword && (
                  <button
                    type="button"
                    aria-label="清除筛选"
                    onClick={() => setKeyword("")}
                    className="absolute top-1/2 right-2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                  >
                    <X className="size-3.5" />
                  </button>
                )}
              </div>

              {logsState.error && (
                <p role="alert" className="text-xs text-status-danger">
                  {logsState.error.message}
                </p>
              )}

              {logsState.truncated && (
                <p className="text-xs text-status-warning">
                  输出较长，仅保留最近 {MAX_DEPLOYMENT_LOG_LINES.toLocaleString()} 行。
                </p>
              )}

              <div
                ref={logViewportRef}
                tabIndex={0}
                className="devops-log-terminal min-h-72 flex-1 overflow-auto rounded-md border border-[var(--term-hairline)] bg-[var(--term-surface)] p-3 font-mono text-xs leading-relaxed text-[var(--term-fg)]"
              >
                {filteredLines.length > 0 ? (
                  filteredLines.map((line, index) => (
                    <div
                      key={index}
                      className="whitespace-pre-wrap break-all hover:bg-[var(--term-row-hover)]"
                    >
                      {parseAnsiSegments(line).map((seg, segIdx) => (
                        <span
                          key={segIdx}
                          style={
                            seg.colorVar ? { color: seg.colorVar } : undefined
                          }
                          className={cn(
                            seg.bold && "font-semibold",
                            seg.dim && "opacity-75"
                          )}
                        >
                          {seg.text}
                        </span>
                      ))}
                    </div>
                  ))
                ) : !logsState.eof && !logsState.error ? (
                  <div className="flex items-center gap-2 text-[var(--term-muted)]">
                    <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                    <span>正在连接容器日志流…</span>
                  </div>
                ) : (
                  <p className="text-[var(--term-muted)]">
                    {keyword
                      ? "没有匹配的日志行。"
                      : previousLogs
                        ? "暂无上次崩溃输出。"
                        : "容器尚无标准输出，可切换至「事件」查看拉取或启动进度。"}
                  </p>
                )}
              </div>
            </div>
          )}

          {activeTab === "events" && (
            <ResourceEventsPanel
              isLoading={inspectQuery.isPending}
              error={
                inspectQuery.isError
                  ? resolveConsoleError(inspectQuery.error).message
                  : undefined
              }
              events={inspectQuery.data?.events ?? []}
            />
          )}

          {activeTab === "manifest" && (
            <div className="space-y-3">
              {!resource?.liveExists ? (
                <div className="rounded-md border border-dashed border-border bg-muted/20 p-6 text-center text-[13px] text-muted-foreground">
                  目标集群中尚无该实时对象。
                </div>
              ) : inspectQuery.isPending ? (
                <p className="text-[13px] text-muted-foreground">
                  正在加载实时清单…
                </p>
              ) : inspectQuery.isError ? (
                <p role="alert" className="text-[13px] text-status-danger">
                  {resolveConsoleError(inspectQuery.error).message}
                </p>
              ) : (
                <PipelineYaml
                  content={inspectQuery.data?.liveManifestYaml}
                  linkLabel=""
                />
              )}
            </div>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}

function ResourceEventsPanel({
  isLoading,
  error,
  events,
}: {
  isLoading: boolean
  error?: string
  events: readonly DeploymentResourceEvent[]
}) {
  if (isLoading) {
    return <p className="text-[13px] text-muted-foreground">正在加载事件…</p>
  }
  if (error) {
    return (
      <p role="alert" className="text-[13px] text-status-danger">
        {error}
      </p>
    )
  }
  if (events.length === 0) {
    return (
      <div className="rounded-md border border-dashed border-border bg-muted/20 p-6 text-center text-[13px] text-muted-foreground">
        近期无关联事件。
      </div>
    )
  }

  return (
    <ul className="divide-y divide-border rounded-md border border-border bg-card">
      {events.map((ev, index) => {
        const isWarning = ev.type?.toLowerCase() === "warning"
        return (
          <li key={`${ev.reason}-${index}`} className="space-y-1.5 p-3.5 text-[13px]">
            <div className="flex flex-wrap items-center gap-2">
              <span
                className={cn(
                  "inline-flex items-center rounded-sm px-1.5 py-0.5 text-xs font-medium",
                  isWarning
                    ? "bg-status-warning-bg text-status-warning"
                    : "bg-muted text-muted-foreground"
                )}
              >
                {isWarning ? "告警" : "正常"}
              </span>
              <span className="font-mono font-medium text-foreground">
                {ev.reason || "Event"}
              </span>
              {(ev.count ?? 1) > 1 && (
                <span className="text-xs text-muted-foreground">
                  ×{ev.count}
                </span>
              )}
              {ev.lastTimestamp && (
                <span className="ml-auto text-xs text-muted-foreground">
                  {formatRelativeTimestamp(ev.lastTimestamp)}
                </span>
              )}
            </div>
            <p className="break-words text-muted-foreground">{ev.message}</p>
          </li>
        )
      })}
    </ul>
  )
}
