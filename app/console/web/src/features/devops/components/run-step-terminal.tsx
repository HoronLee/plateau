import type { PipelineStep, PipelineStepState, PipelineTaskRun } from "@plateau/api/plateau/devops/v1"
import {
  AlertTriangle,
  Archive,
  ArrowDownToLine,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Clock,
  Copy,
  Loader2,
  MinusCircle,
  Radio,
  RefreshCw,
  Search,
  WrapText,
  X,
  XCircle,
} from "lucide-react"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import { cn } from "@/lib/utils"
import { parseAnsiSegments, stripAnsi } from "../ansi"
import {
  formatDurationMs,
  formatStepExitBadge,
  isPipelineTaskActive,
  pipelineTaskStateMeta,
} from "../model"
import { MAX_LINES_PER_STEP, type PipelineRunLogState } from "../use-pipeline-run-logs"

interface RunStepTerminalProps {
  task?: PipelineTaskRun
  runActive: boolean
  logs: PipelineRunLogState
  expandedSteps: ReadonlySet<string>
  onToggleStep: (stepName: string) => void
  onToggleAllSteps: () => void
  allStepsExpanded: boolean
}

function StepStateIcon({ state }: { state?: PipelineStepState }) {
  switch (state) {
    case "PIPELINE_STEP_STATE_SUCCEEDED":
      return <CheckCircle2 className="size-3.5 shrink-0 text-[var(--term-success)]" aria-hidden="true" />
    case "PIPELINE_STEP_STATE_FAILED":
      return <XCircle className="size-3.5 shrink-0 text-[var(--term-danger)]" aria-hidden="true" />
    case "PIPELINE_STEP_STATE_RUNNING":
      return <Loader2 className="size-3.5 shrink-0 animate-spin text-[var(--term-warning)]" aria-hidden="true" />
    case "PIPELINE_STEP_STATE_SKIPPED":
      return <MinusCircle className="size-3.5 shrink-0 text-[var(--term-muted)]" aria-hidden="true" />
    default:
      return <Clock className="size-3.5 shrink-0 text-[var(--term-muted)]" aria-hidden="true" />
  }
}

function renderHighlightedText(text: string, query: string) {
  if (!query) return text
  const lowerText = text.toLowerCase()
  const lowerQuery = query.toLowerCase()
  const parts: (string | { hit: string; key: number })[] = []
  let cursor = 0
  let hitIndex = 0
  while (cursor < text.length) {
    const idx = lowerText.indexOf(lowerQuery, cursor)
    if (idx === -1) {
      parts.push(text.slice(cursor))
      break
    }
    if (idx > cursor) parts.push(text.slice(cursor, idx))
    parts.push({ hit: text.slice(idx, idx + query.length), key: hitIndex++ })
    cursor = idx + query.length
  }
  return parts.map((part) =>
    typeof part === "string" ? (
      part
    ) : (
      <mark
        key={part.key}
        className="rounded-xs bg-[var(--term-warning)] px-0.5 text-[var(--term-surface)]"
      >
        {part.hit}
      </mark>
    )
  )
}

function AnsiLogLine({ line, query }: { line: string; query: string }) {
  const segments = useMemo(() => parseAnsiSegments(line), [line])
  return (
    <>
      {segments.map((seg, idx) => (
        <span
          key={idx}
          style={{
            color: seg.colorVar,
            fontWeight: seg.bold ? 600 : undefined,
            opacity: seg.dim ? 0.72 : undefined,
          }}
        >
          {renderHighlightedText(seg.text, query)}
        </span>
      ))}
    </>
  )
}

export function RunStepTerminal({
  task,
  runActive,
  logs,
  expandedSteps,
  onToggleStep,
  onToggleAllSteps,
  allStepsExpanded,
}: RunStepTerminalProps) {
  const [search, setSearch] = useState("")
  const [wrapLines, setWrapLines] = useState(true)
  const [autoFollow, setAutoFollow] = useState(true)
  const [copied, setCopied] = useState(false)
  const scrollRef = useRef<HTMLDivElement>(null)

  const trimmedQuery = search.trim()
  const taskActive = runActive || isPipelineTaskActive(task?.state)

  // Merge declared/observed TaskRun steps with any extra step keys emitted by the log stream.
  const orderedSteps = useMemo<PipelineStep[]>(() => {
    const declared = task?.steps ?? []
    const known = new Set(declared.map((s) => s.stepName).filter(Boolean))
    const extras: PipelineStep[] = []
    for (const key of Object.keys(logs.linesByStep)) {
      if (key === "__default__") {
        if (declared.length === 0) {
          extras.push({ stepName: "output", state: "PIPELINE_STEP_STATE_SUCCEEDED" })
        }
        continue
      }
      if (!known.has(key)) {
        extras.push({ stepName: key, state: "PIPELINE_STEP_STATE_SUCCEEDED" })
      }
    }
    return [...declared, ...extras]
  }, [logs.linesByStep, task?.steps])

  const resolveStepLines = useCallback(
    (stepName: string): string[] => {
      const direct = logs.linesByStep[stepName]
      if (direct) return direct
      if (orderedSteps.length === 1 && logs.linesByStep.__default__) {
        return logs.linesByStep.__default__
      }
      return []
    },
    [logs.linesByStep, orderedSteps.length]
  )

  const matchCount = useMemo(() => {
    if (!trimmedQuery) return 0
    const needle = trimmedQuery.toLowerCase()
    let total = 0
    for (const step of orderedSteps) {
      const name = step.stepName ?? ""
      for (const raw of resolveStepLines(name)) {
        const plain = stripAnsi(raw).toLowerCase()
        let pos = 0
        while (pos < plain.length) {
          const found = plain.indexOf(needle, pos)
          if (found === -1) break
          total++
          pos = found + needle.length
        }
      }
    }
    return total
  }, [orderedSteps, resolveStepLines, trimmedQuery])

  const totalLineCount = useMemo(() => {
    let total = 0
    for (const step of orderedSteps) {
      total += resolveStepLines(step.stepName ?? "").length
    }
    return total
  }, [orderedSteps, resolveStepLines])

  useEffect(() => {
    if (!autoFollow || !taskActive) return
    const el = scrollRef.current
    if (!el) return
    el.scrollTop = el.scrollHeight
  }, [autoFollow, taskActive, totalLineCount])

  const handleScroll = useCallback(() => {
    const el = scrollRef.current
    if (!el || !taskActive) return
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight
    if (distanceFromBottom > 36 && autoFollow) {
      setAutoFollow(false)
    } else if (distanceFromBottom <= 16 && !autoFollow) {
      setAutoFollow(true)
    }
  }, [autoFollow, taskActive])

  const handleCopy = useCallback(async () => {
    const sections: string[] = []
    for (const step of orderedSteps) {
      const name = step.stepName ?? ""
      const lines = resolveStepLines(name)
      if (lines.length === 0) continue
      sections.push(`# ${name}\n${lines.map(stripAnsi).join("\n")}`)
    }
    const payload = sections.join("\n\n")
    if (!payload) return
    try {
      await navigator.clipboard.writeText(payload)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      // Ignore clipboard write errors in restricted contexts.
    }
  }, [orderedSteps, resolveStepLines])

  if (!task) {
    return (
      <section className="devops-log-terminal rounded-lg border border-[var(--term-hairline)] bg-[var(--term-surface)] px-4 py-12 text-center text-sm text-[var(--term-muted)]">
        选择一个任务查看步骤日志。
      </section>
    )
  }

  const taskMeta = pipelineTaskStateMeta(task.state)
  const isSkipped = task.state === "PIPELINE_TASK_STATE_SKIPPED"
  const hasDiagnosticBanner =
    !isSkipped &&
    Boolean(task.statusMessage) &&
    (task.state === "PIPELINE_TASK_STATE_FAILED" ||
      task.state === "PIPELINE_TASK_STATE_TIMED_OUT" ||
      task.statusReason === "ImagePullBackOff" ||
      task.statusReason === "ErrImagePull" ||
      task.statusReason === "CreateContainerConfigError" ||
      task.statusReason === "Unschedulable")

  return (
    <section
      aria-label="步骤日志终端"
      className="devops-log-terminal overflow-hidden rounded-lg border border-[var(--term-hairline)] bg-[var(--term-surface)] text-[var(--term-fg)]"
    >
      <div className="flex flex-wrap items-center gap-2 border-b border-[var(--term-hairline)] bg-[var(--term-chrome)] px-3.5 py-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <span
            aria-hidden="true"
            className={cn(
              "size-2 shrink-0 rounded-full",
              taskMeta.tone === "success" && "bg-[var(--term-success)]",
              taskMeta.tone === "warning" && "bg-[var(--term-warning)]",
              taskMeta.tone === "danger" && "bg-[var(--term-danger)]",
              taskMeta.tone === "neutral" && "bg-[var(--term-muted)]"
            )}
          />
          <span className="truncate font-mono text-[13px] font-medium">
            {task.displayName || task.taskName}
          </span>
          <span className="rounded-sm border border-[var(--term-hairline-strong)] px-1.5 py-0.5 text-[11px] text-[var(--term-muted)]">
            {taskMeta.label}
          </span>
          {!isSkipped && logs.storageSource === "PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED" && (
            <span className="inline-flex items-center gap-1 rounded-sm border border-[var(--term-hairline-strong)] px-1.5 py-0.5 text-[11px] text-[var(--term-muted)]">
              <Archive className="size-3" aria-hidden="true" />
              已归档日志
            </span>
          )}
          {!isSkipped && logs.storageSource !== "PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED" && taskActive && !logs.eof && (
            <span className="inline-flex items-center gap-1 rounded-sm bg-[var(--term-success-bg)] px-1.5 py-0.5 text-[11px] text-[var(--term-success)]">
              <Radio className="size-3 animate-pulse" aria-hidden="true" />
              实时流
            </span>
          )}
        </div>

        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          <div className="relative flex items-center">
            <Search
              className="pointer-events-none absolute left-2 size-3.5 text-[var(--term-muted)]"
              aria-hidden="true"
            />
            <input
              type="text"
              aria-label="搜索日志关键字"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="搜索日志…"
              className="h-7 w-40 rounded-sm border border-[var(--term-hairline-strong)] bg-[var(--term-surface)] pr-6 pl-7 text-[12px] text-[var(--term-fg)] placeholder:text-[var(--term-muted)] focus:border-[var(--term-accent)] focus:outline-none sm:w-48"
            />
            {search && (
              <button
                type="button"
                aria-label="清除搜索"
                onClick={() => setSearch("")}
                className="absolute right-1.5 text-[var(--term-muted)] hover:text-[var(--term-fg)]"
              >
                <X className="size-3.5" aria-hidden="true" />
              </button>
            )}
          </div>
          {trimmedQuery && (
            <span className="px-1 font-mono text-[11px] text-[var(--term-warning)]">
              {matchCount} 处匹配
            </span>
          )}

          {orderedSteps.length > 0 && (
            <button
              type="button"
              onClick={onToggleAllSteps}
              className="inline-flex h-7 items-center gap-1 rounded-sm border border-[var(--term-hairline-strong)] bg-[var(--term-surface)] px-2 text-[12px] text-[var(--term-fg)] transition-colors hover:bg-[var(--term-row-hover)]"
            >
              {allStepsExpanded ? (
                <>
                  <ChevronsDownUp className="size-3.5" aria-hidden="true" />
                  收起全部
                </>
              ) : (
                <>
                  <ChevronsUpDown className="size-3.5" aria-hidden="true" />
                  展开全部
                </>
              )}
            </button>
          )}

          <button
            type="button"
            aria-pressed={wrapLines}
            onClick={() => setWrapLines((prev) => !prev)}
            className={cn(
              "inline-flex h-7 items-center gap-1 rounded-sm border px-2 text-[12px] transition-colors",
              wrapLines
                ? "border-[var(--term-accent)] bg-[var(--term-row-hover)] text-[var(--term-accent)]"
                : "border-[var(--term-hairline-strong)] bg-[var(--term-surface)] text-[var(--term-muted)] hover:text-[var(--term-fg)]"
            )}
          >
            <WrapText className="size-3.5" aria-hidden="true" />
            换行
          </button>

          {taskActive && !logs.eof && (
            <button
              type="button"
              aria-pressed={autoFollow}
              onClick={() => {
                const next = !autoFollow
                setAutoFollow(next)
                if (next && scrollRef.current) {
                  scrollRef.current.scrollTop = scrollRef.current.scrollHeight
                }
              }}
              className={cn(
                "inline-flex h-7 items-center gap-1 rounded-sm border px-2 text-[12px] transition-colors",
                autoFollow
                  ? "border-[var(--term-accent)] bg-[var(--term-row-hover)] text-[var(--term-accent)]"
                  : "border-[var(--term-warning)] bg-[var(--term-warning-bg)] text-[var(--term-warning)]"
              )}
            >
              <ArrowDownToLine className="size-3.5" aria-hidden="true" />
              {autoFollow ? "跟随最新" : "继续跟随"}
            </button>
          )}

          <button
            type="button"
            disabled={totalLineCount === 0}
            onClick={() => void handleCopy()}
            className="inline-flex h-7 items-center gap-1 rounded-sm border border-[var(--term-hairline-strong)] bg-[var(--term-surface)] px-2 text-[12px] text-[var(--term-fg)] transition-colors hover:bg-[var(--term-row-hover)] disabled:opacity-40"
          >
            {copied ? (
              <>
                <Check className="size-3.5 text-[var(--term-success)]" aria-hidden="true" />
                已复制
              </>
            ) : (
              <>
                <Copy className="size-3.5" aria-hidden="true" />
                复制日志
              </>
            )}
          </button>
        </div>
      </div>

      {hasDiagnosticBanner && (
        <div
          role="alert"
          className="flex items-start gap-2 border-b border-[var(--term-hairline)] bg-[var(--term-danger-bg)] px-4 py-2.5 text-[13px] text-[var(--term-danger)]"
        >
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <div className="min-w-0 space-y-0.5">
            {task.statusReason && (
              <div className="font-mono text-[12px] font-medium">{task.statusReason}</div>
            )}
            <p className="wrap-anywhere text-[var(--term-fg)]">{task.statusMessage}</p>
          </div>
        </div>
      )}

      {logs.error && (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--term-hairline)] bg-[var(--term-danger-bg)] px-4 py-2 text-[13px] text-[var(--term-danger)]"
        >
          <span>{logs.error.message}</span>
          <button
            type="button"
            onClick={logs.reconnect}
            className="inline-flex items-center gap-1 rounded-sm border border-[var(--term-danger)] px-2 py-0.5 text-[12px] text-[var(--term-fg)] hover:bg-[var(--term-row-hover)]"
          >
            <RefreshCw className="size-3" aria-hidden="true" />
            重新连接
          </button>
        </div>
      )}

      <div
        ref={scrollRef}
        onScroll={handleScroll}
        className="max-h-[min(64dvh,680px)] overflow-y-auto"
      >
        {isSkipped ? (
          <div className="px-4 py-12 text-center text-[13px] text-[var(--term-muted)]">
            {task.statusMessage || "该任务已跳过，未执行任何步骤。"}
          </div>
        ) : orderedSteps.length === 0 ? (
          <div className="px-4 py-12 text-center text-[13px] text-[var(--term-muted)]">
            {taskActive && !logs.eof ? "正在等待任务步骤启动…" : "暂无步骤输出记录。"}
          </div>
        ) : (
          <div className="divide-y divide-[var(--term-hairline)]">
            {orderedSteps.map((step) => {
              const stepName = step.stepName ?? ""
              const lines = resolveStepLines(stepName)
              const hasSearchMatch =
                trimmedQuery.length > 0 &&
                lines.some((line) =>
                  stripAnsi(line).toLowerCase().includes(trimmedQuery.toLowerCase())
                )
              const expanded = expandedSteps.has(stepName) || hasSearchMatch
              const failed = step.state === "PIPELINE_STEP_STATE_FAILED"
              const completed =
                failed || step.state === "PIPELINE_STEP_STATE_SUCCEEDED"
              const exitBadge = formatStepExitBadge(step)
              const truncated = Boolean(
                logs.truncatedSteps[stepName] || logs.truncatedSteps.__default__
              )

              return (
                <div key={stepName} className="min-w-0">
                  <button
                    type="button"
                    aria-expanded={expanded}
                    onClick={() => onToggleStep(stepName)}
                    className={cn(
                      "flex w-full items-center gap-2 px-3.5 py-2 text-left transition-colors hover:bg-[var(--term-row-hover)] focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-[var(--term-accent)]",
                      failed ? "bg-[var(--term-danger-bg)]/60" : "bg-[var(--term-chrome)]/60"
                    )}
                  >
                    {expanded ? (
                      <ChevronDown className="size-3.5 shrink-0 text-[var(--term-muted)]" aria-hidden="true" />
                    ) : (
                      <ChevronRight className="size-3.5 shrink-0 text-[var(--term-muted)]" aria-hidden="true" />
                    )}
                    <StepStateIcon state={step.state} />
                    <span className="min-w-0 truncate font-mono text-[13px] font-medium text-[var(--term-fg)]">
                      {stepName}
                    </span>
                    {exitBadge && (
                      <span className="rounded-sm bg-[var(--term-danger-bg)] px-1.5 py-0.5 font-mono text-[11px] font-medium text-[var(--term-danger)]">
                        {exitBadge}
                      </span>
                    )}
                    <span className="ml-auto flex shrink-0 items-center gap-3 font-mono text-[12px] text-[var(--term-muted)]">
                      {lines.length > 0 && <span>{lines.length} 行</span>}
                      <span>{formatDurationMs(step.durationMs, completed)}</span>
                    </span>
                  </button>

                  {expanded && (
                    <div className="border-t border-[var(--term-hairline)] bg-[var(--term-surface)] py-2 font-mono text-[12.5px] leading-[1.55]">
                      {step.statusMessage && failed && (
                        <div className="mx-4 mb-2 rounded-sm bg-[var(--term-danger-bg)] px-3 py-1.5 text-[12px] text-[var(--term-danger)]">
                          {step.statusMessage}
                        </div>
                      )}
                      {truncated && (
                        <div className="mx-4 mb-2 rounded-sm bg-[var(--term-warning-bg)] px-3 py-1.5 text-[12px] text-[var(--term-warning)]">
                          单步日志超出展示上限，已保留最新 {MAX_LINES_PER_STEP.toLocaleString()} 行。
                        </div>
                      )}
                      {lines.length === 0 ? (
                        <div className="px-4 py-3 text-[12px] text-[var(--term-muted)]">
                          {step.state === "PIPELINE_STEP_STATE_SKIPPED"
                            ? "前置步骤未通过，该步骤已跳过。"
                            : taskActive && !logs.eof
                              ? "等待步骤输出…"
                              : "该步骤无标准输出。"}
                        </div>
                      ) : (
                        <div className={cn(!wrapLines && "overflow-x-auto")}>
                          {lines.map((line, index) => (
                            <div
                              key={index}
                              className="flex gap-3 px-4 py-0.5 hover:bg-[var(--term-row-hover)]/65"
                            >
                              <span className="w-10 shrink-0 select-none text-right text-[11.5px] text-[var(--term-muted)]">
                                {index + 1}
                              </span>
                              <span
                                className={cn(
                                  "min-w-0 flex-1",
                                  wrapLines
                                    ? "whitespace-pre-wrap break-all"
                                    : "whitespace-pre"
                                )}
                              >
                                <AnsiLogLine line={line} query={trimmedQuery} />
                              </span>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </div>
    </section>
  )
}
