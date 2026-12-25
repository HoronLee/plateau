import type { PipelineTaskRun, PipelineTaskState } from "@plateau/api/plateau/devops/v1"
import { CheckCircle2, Clock, Loader2, MinusCircle, XCircle } from "lucide-react"
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react"

import { cn } from "@/lib/utils"
import { computeDagColumns, formatDurationMs, pipelineTaskStateMeta } from "../model"

interface RunDagProps {
  tasks: readonly PipelineTaskRun[]
  topologyAvailable: boolean
  selectedTaskName?: string
  onSelectTask: (taskName: string) => void
}

interface MeasuredEdge {
  id: string
  d: string
  active: boolean
}

function TaskStateIcon({ state }: { state?: PipelineTaskState }) {
  switch (state) {
    case "PIPELINE_TASK_STATE_SUCCEEDED":
      return <CheckCircle2 className="size-4 shrink-0 text-status-success" aria-hidden="true" />
    case "PIPELINE_TASK_STATE_FAILED":
    case "PIPELINE_TASK_STATE_TIMED_OUT":
      return <XCircle className="size-4 shrink-0 text-status-danger" aria-hidden="true" />
    case "PIPELINE_TASK_STATE_RUNNING":
      return <Loader2 className="size-4 shrink-0 animate-spin text-status-warning" aria-hidden="true" />
    case "PIPELINE_TASK_STATE_SKIPPED":
      return <MinusCircle className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    default:
      return <Clock className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
  }
}

function taskSubline(task: PipelineTaskRun): string {
  if (task.state === "PIPELINE_TASK_STATE_SKIPPED") {
    return task.statusReason === "WhenExpressions"
      ? "条件未满足"
      : task.statusReason === "UpstreamFailed"
        ? "前置未通过"
        : "已跳过"
  }
  const steps = task.steps ?? []
  if (steps.length === 0) {
    return pipelineTaskStateMeta(task.state).label
  }
  const finished = steps.filter(
    (step) => step.state === "PIPELINE_STEP_STATE_SUCCEEDED"
  ).length
  if (task.state === "PIPELINE_TASK_STATE_FAILED") {
    const failedStep = steps.find((step) => step.state === "PIPELINE_STEP_STATE_FAILED")
    if (failedStep?.terminationReason === "OOMKilled") return "内存超限"
    if (failedStep?.exitCode !== undefined && failedStep.exitCode !== 0) {
      return `退出码 ${failedStep.exitCode}`
    }
    if (task.statusReason && task.statusReason !== "Failed") {
      return task.statusReason
    }
  }
  return `${finished}/${steps.length} 步骤`
}

function TaskNodeButton({
  task,
  selected,
  onSelect,
}: {
  task: PipelineTaskRun
  selected: boolean
  onSelect: () => void
}) {
  const name = task.taskName ?? ""
  const skipped = task.state === "PIPELINE_TASK_STATE_SKIPPED"
  const failed =
    task.state === "PIPELINE_TASK_STATE_FAILED" ||
    task.state === "PIPELINE_TASK_STATE_TIMED_OUT"

  return (
    <button
      type="button"
      data-task-node={name}
      aria-pressed={selected}
      onClick={onSelect}
      className={cn(
        "group relative z-10 flex w-44 flex-col gap-1 rounded-md border px-3 py-2 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        skipped ? "border-dashed bg-muted/40 opacity-80 hover:opacity-100" : "bg-card hover:bg-muted/40",
        failed && !selected && "border-status-danger/50 bg-status-danger-bg/35",
        selected
          ? "border-brand bg-card ring-2 ring-brand/25"
          : "border-border"
      )}
    >
      <div className="flex items-center gap-2">
        <TaskStateIcon state={task.state} />
        <span className="min-w-0 flex-1 truncate text-[13px] font-medium text-foreground">
          {task.displayName || name}
        </span>
      </div>
      <div className="flex items-center justify-between gap-2 pl-6 text-[12px] text-muted-foreground">
        <span className={cn("truncate", failed && "text-status-danger")}>
          {taskSubline(task)}
        </span>
        {!skipped && (
          <span className="shrink-0 font-mono">
            {formatDurationMs(
              task.durationMs,
              task.state === "PIPELINE_TASK_STATE_SUCCEEDED" || failed
            )}
          </span>
        )}
      </div>
    </button>
  )
}

export function RunDag({
  tasks,
  topologyAvailable,
  selectedTaskName,
  onSelectTask,
}: RunDagProps) {
  const layout = useMemo(() => computeDagColumns(tasks), [tasks])
  const canvasRef = useRef<HTMLDivElement>(null)
  const [measuredEdges, setMeasuredEdges] = useState<MeasuredEdge[]>([])
  const [canvasSize, setCanvasSize] = useState({ width: 0, height: 0 })

  const measureEdges = useCallback(() => {
    const container = canvasRef.current
    if (!container || !topologyAvailable || layout.edges.length === 0) {
      setMeasuredEdges([])
      return
    }

    const containerRect = container.getBoundingClientRect()
    const rects = new Map<string, DOMRect>()
    for (const el of container.querySelectorAll<HTMLElement>("[data-task-node]")) {
      const id = el.dataset.taskNode
      if (id) rects.set(id, el.getBoundingClientRect())
    }

    const next: MeasuredEdge[] = []
    for (const edge of layout.edges) {
      const fromRect = rects.get(edge.from)
      const toRect = rects.get(edge.to)
      if (!fromRect || !toRect) continue
      const x1 = fromRect.right - containerRect.left
      const y1 = fromRect.top + fromRect.height / 2 - containerRect.top
      const x2 = toRect.left - containerRect.left
      const y2 = toRect.top + toRect.height / 2 - containerRect.top
      const bend = Math.max(20, (x2 - x1) * 0.5)
      const d = `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2} ${y2}`
      next.push({
        id: `${edge.from}->${edge.to}`,
        d,
        active: edge.from === selectedTaskName || edge.to === selectedTaskName,
      })
    }

    setCanvasSize({ width: container.scrollWidth, height: container.scrollHeight })
    setMeasuredEdges(next)
  }, [layout.edges, selectedTaskName, topologyAvailable])

  useLayoutEffect(() => {
    measureEdges()
  }, [measureEdges, tasks])

  useEffect(() => {
    const container = canvasRef.current
    if (!container || typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(() => measureEdges())
    observer.observe(container)
    return () => observer.disconnect()
  }, [measureEdges])

  if (tasks.length === 0) {
    return (
      <section aria-label="执行阶段" className="rounded-lg border border-border bg-card px-4 py-6 text-center text-sm text-muted-foreground">
        暂无任务记录，等待流水线调度执行。
      </section>
    )
  }

  if (!topologyAvailable) {
    return (
      <section aria-label="执行任务列表" className="rounded-lg border border-border bg-card">
        <div className="flex items-center justify-between border-b border-border px-4 py-2 text-[12px] text-muted-foreground">
          <span>任务列表</span>
          <span>无阶段依赖拓扑，按开始顺序展示</span>
        </div>
        <div className="flex flex-wrap items-center gap-2.5 px-4 py-3.5">
          {tasks.map((task) => {
            const name = task.taskName ?? ""
            return (
              <TaskNodeButton
                key={task.taskRunUid || name}
                task={task}
                selected={name === selectedTaskName}
                onSelect={() => name && onSelectTask(name)}
              />
            )
          })}
        </div>
      </section>
    )
  }

  return (
    <section aria-label="执行阶段图" className="overflow-hidden rounded-lg border border-border bg-card">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-4 py-2 text-[12px] text-muted-foreground">
        <span className="font-medium text-foreground">执行阶段</span>
        <span>共 {tasks.length} 个任务 · 点击任务切换下方日志</span>
      </div>
      <div className="overflow-x-auto px-4 py-3.5">
        <div ref={canvasRef} className="relative inline-flex min-w-full items-start gap-8">
          {measuredEdges.length > 0 && (
            <svg
              aria-hidden="true"
              width={canvasSize.width}
              height={canvasSize.height}
              className="pointer-events-none absolute top-0 left-0 z-0 overflow-visible"
            >
              {measuredEdges.map((edge) => (
                <path
                  key={edge.id}
                  d={edge.d}
                  fill="none"
                  stroke={edge.active ? "var(--brand)" : "var(--border-strong)"}
                  strokeWidth={edge.active ? 2 : 1.5}
                  strokeLinecap="round"
                />
              ))}
            </svg>
          )}
          {layout.regularColumns.map((colTasks, index) => (
            <div key={index} className="flex shrink-0 flex-col gap-2.5">
              <span className="px-0.5 text-[12px] font-medium text-muted-foreground">
                阶段 {index + 1}
                {colTasks.length > 1 ? " · 并行" : ""}
              </span>
              {colTasks.map((task) => {
                const name = task.taskName ?? ""
                return (
                  <TaskNodeButton
                    key={task.taskRunUid || name}
                    task={task}
                    selected={name === selectedTaskName}
                    onSelect={() => name && onSelectTask(name)}
                  />
                )
              })}
            </div>
          ))}
          {layout.finallyTasks.length > 0 && (
            <div className="flex shrink-0 flex-col gap-2.5 border-l border-dashed border-border pl-6">
              <span className="px-0.5 text-[12px] font-medium text-muted-foreground">
                收尾
              </span>
              {layout.finallyTasks.map((task) => {
                const name = task.taskName ?? ""
                return (
                  <TaskNodeButton
                    key={task.taskRunUid || name}
                    task={task}
                    selected={name === selectedTaskName}
                    onSelect={() => name && onSelectTask(name)}
                  />
                )
              })}
            </div>
          )}
        </div>
      </div>
    </section>
  )
}
