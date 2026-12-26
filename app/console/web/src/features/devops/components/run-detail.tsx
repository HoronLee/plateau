import { Link, useNavigate } from "@tanstack/react-router"
import {
  AlertTriangle,
  Archive,
  ArrowLeft,
  Clock,
  GitBranch,
  GitCommitHorizontal,
  GitPullRequest,
  Package,
  RefreshCw,
  User,
} from "lucide-react"
import { useCallback, useEffect, useMemo, useState } from "react"

import { CopyableCode, StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { usePipelineRun } from "../api"
import {
  buildImagePullRef,
  extractImageRepo,
  formatDurationMs,
  formatRelativeTimestamp,
  formatShortDigest,
  formatShortSha,
  isPipelineRunActive,
  normalizeStepParam,
  pipelineRunStateMeta,
  resolveCanonicalRunApplication,
  resolveSelectedTaskAndStep,
  toRepoWebUrl,
} from "../model"
import { usePipelineRunLogs } from "../use-pipeline-run-logs"
import { RunDag } from "./run-dag"
import { RunStepTerminal } from "./run-step-terminal"

export interface RunDetailViewProps {
  projectId: string
  runId: string
  applicationId?: string
  searchTask?: string
  searchStep?: string
  fromRuns?: boolean
  onUpdateSearch: (next: { task?: string; step?: string; from?: "runs" }) => void
}

export function RunDetailView({
  projectId,
  runId,
  applicationId,
  searchTask,
  searchStep,
  fromRuns,
  onUpdateSearch,
}: RunDetailViewProps) {
  const navigate = useNavigate()
  const query = usePipelineRun(projectId, runId)
  const run = query.data
  const tasks = useMemo(() => run?.tasks ?? [], [run?.tasks])

  const resolved = useMemo(
    () => resolveSelectedTaskAndStep(tasks, searchTask, searchStep),
    [tasks, searchTask, searchStep]
  )
  const selectedTask = resolved.task
  const selectedTaskName = selectedTask?.taskName

  const [expandedSteps, setExpandedSteps] = useState<Set<string>>(() => new Set())
  const [selectionKey, setSelectionKey] = useState("")

  const nextSelectionKey = `${run?.uid ?? ""}|${selectedTaskName ?? ""}|${normalizeStepParam(searchStep) ?? ""}`
  useEffect(() => {
    if (!selectedTaskName || nextSelectionKey === selectionKey) return
    setSelectionKey(nextSelectionKey)
    setExpandedSteps(new Set(resolved.defaultExpandedSteps))
  }, [nextSelectionKey, resolved.defaultExpandedSteps, selectedTaskName, selectionKey])

  // Upgrade Forgejo / external /devops/runs/$runId jumps into full Application menu when one app owns the run,
  // and canonicalize k8s_name URLs to the immutable UID.
  useEffect(() => {
    if (!run?.uid) return
    const normalizedTask = resolved.normalizedTaskName || searchTask
    const normalizedStep = normalizeStepParam(searchStep)

    if (!applicationId && !fromRuns) {
      const canonicalApp = resolveCanonicalRunApplication(run)
      if (canonicalApp) {
        void navigate({
          to: "/projects/$projectId/devops/applications/$applicationId/pipelines/$runId",
          params: { projectId, applicationId: canonicalApp, runId: run.uid },
          search: {
            task: normalizedTask,
            step: normalizedStep,
          },
          replace: true,
        })
        return
      }
    }

    if (runId !== run.uid) {
      if (applicationId) {
        void navigate({
          to: "/projects/$projectId/devops/applications/$applicationId/pipelines/$runId",
          params: { projectId, applicationId, runId: run.uid },
          search: {
            task: normalizedTask,
            step: normalizedStep,
          },
          replace: true,
        })
      } else {
        void navigate({
          to: "/projects/$projectId/devops/runs/$runId",
          params: { projectId, runId: run.uid },
          search: {
            task: normalizedTask,
            step: normalizedStep,
            from: fromRuns ? "runs" : undefined,
          },
          replace: true,
        })
      }
    }
  }, [
    applicationId,
    fromRuns,
    navigate,
    projectId,
    resolved.normalizedTaskName,
    run,
    runId,
    searchStep,
    searchTask,
  ])

  const runActive = isPipelineRunActive(run?.state)
  const logs = usePipelineRunLogs({
    runName: run?.name,
    taskName: selectedTaskName,
    taskState: selectedTask?.state,
    runActive,
  })

  const orderedStepNames = useMemo(() => {
    const names = (selectedTask?.steps ?? [])
      .map((s) => s.stepName ?? "")
      .filter(Boolean)
    const set = new Set(names)
    for (const key of Object.keys(logs.linesByStep)) {
      if (key === "__default__") {
        if (names.length === 0) set.add("output")
      } else {
        set.add(key)
      }
    }
    return [...set]
  }, [logs.linesByStep, selectedTask?.steps])

  const allStepsExpanded =
    orderedStepNames.length > 0 &&
    orderedStepNames.every((name) => expandedSteps.has(name))

  const handleToggleStep = useCallback((stepName: string) => {
    setExpandedSteps((prev) => {
      const next = new Set(prev)
      if (next.has(stepName)) next.delete(stepName)
      else next.add(stepName)
      return next
    })
  }, [])

  const handleToggleAllSteps = useCallback(() => {
    setExpandedSteps(allStepsExpanded ? new Set() : new Set(orderedStepNames))
  }, [allStepsExpanded, orderedStepNames])

  const handleSelectTask = useCallback(
    (taskName: string) => {
      onUpdateSearch({
        task: taskName,
        step: undefined,
        from: fromRuns ? "runs" : undefined,
      })
    },
    [fromRuns, onUpdateSearch]
  )

  if (query.isError) {
    return (
      <div className="space-y-4">
        <BackNavLink projectId={projectId} applicationId={applicationId} />
        <RequestError error={query.error} retry={query.refetch} />
      </div>
    )
  }

  if (query.isPending || !run) {
    return (
      <div className="space-y-4">
        <BackNavLink projectId={projectId} applicationId={applicationId} />
        <p role="status" className="py-10 text-center text-sm text-muted-foreground">
          正在加载执行详情…
        </p>
      </div>
    )
  }

  const pipelineLabel = run.pipelineName || run.k8sName || run.uid
  const title = run.commitTitle || pipelineLabel || "流水线执行"
  const commitHref = toRepoWebUrl(run.commitUrl)
  const prHref = toRepoWebUrl(run.pullRequestUrl)
  const startTime = run.startTime || run.createTime
  const matchedApps = run.matchedApplicationIds?.length
    ? run.matchedApplicationIds
    : run.applicationId
      ? [run.applicationId]
      : []
  const producedDigest =
    run.state === "PIPELINE_RUN_STATE_SUCCEEDED" ? run.imageDigest?.trim() ?? "" : ""
  const producedRepo = extractImageRepo(run.imageUrl)
  const producedPullRef = producedDigest
    ? producedRepo
      ? buildImagePullRef(producedRepo, { digest: producedDigest })
      : producedDigest
    : ""
  const artifactAppId = applicationId || resolveCanonicalRunApplication(run)

  return (
    <div className="min-w-0 space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <BackNavLink projectId={projectId} applicationId={applicationId} />
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          <RefreshCw className={query.isFetching ? "animate-spin" : undefined} aria-hidden="true" />
          刷新
        </Button>
      </div>

      <header className="space-y-2.5 border-b border-border pb-4">
        <div className="flex flex-wrap items-center gap-2.5">
          <StatusIndicator {...pipelineRunStateMeta(run.state)} />
          <h1 className="min-w-0 text-[20px] leading-snug font-semibold tracking-[-0.02em] wrap-anywhere text-foreground">
            {title}
          </h1>
          {run.storageSource === "PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED" && (
            <span className="inline-flex items-center gap-1 rounded-sm bg-muted px-2 py-0.5 text-[12px] text-muted-foreground">
              <Archive className="size-3.5" aria-hidden="true" />
              已归档
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[13px] text-muted-foreground">
          {run.commitTitle && pipelineLabel && (
            <span className="font-mono text-foreground">{pipelineLabel}</span>
          )}
          {run.targetBranch && (
            <span className="inline-flex items-center gap-1 font-mono">
              <GitBranch className="size-3.5 shrink-0" aria-hidden="true" />
              {run.targetBranch}
            </span>
          )}
          {run.commitSha &&
            (commitHref ? (
              <a
                href={commitHref}
                target="_blank"
                rel="noopener noreferrer"
                title={run.commitSha}
                className="inline-flex items-center gap-1 font-mono text-brand hover:underline"
              >
                <GitCommitHorizontal className="size-4 shrink-0" aria-hidden="true" />
                {formatShortSha(run.commitSha)}
              </a>
            ) : (
              <span title={run.commitSha} className="inline-flex items-center gap-1 font-mono">
                <GitCommitHorizontal className="size-4 shrink-0" aria-hidden="true" />
                {formatShortSha(run.commitSha)}
              </span>
            ))}
          {run.eventType && <span>{run.eventType}</span>}
          {run.pullRequestNumber &&
            (prHref ? (
              <a
                href={prHref}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1 font-mono text-brand hover:underline"
              >
                <GitPullRequest className="size-3.5 shrink-0" aria-hidden="true" />#
                {run.pullRequestNumber}
              </a>
            ) : (
              <span className="inline-flex items-center gap-1 font-mono">
                <GitPullRequest className="size-3.5 shrink-0" aria-hidden="true" />#
                {run.pullRequestNumber}
              </span>
            ))}
          {run.actor && (
            <span className="inline-flex items-center gap-1">
              <User className="size-3.5 shrink-0" aria-hidden="true" />
              {run.actor}
            </span>
          )}
          {startTime && (
            <time dateTime={startTime} title={startTime}>
              {formatRelativeTimestamp(startTime)}
            </time>
          )}
          <span className="inline-flex items-center gap-1 font-mono">
            <Clock className="size-3.5 shrink-0" aria-hidden="true" />
            {formatDurationMs(run.durationMs)}
          </span>
          {!applicationId && matchedApps.length > 0 && (
            <span className="inline-flex flex-wrap items-center gap-1.5">
              {matchedApps.map((appId) => (
                <Link
                  key={appId}
                  to="/projects/$projectId/devops/applications/$applicationId/pipelines/$runId"
                  params={{ projectId, applicationId: appId, runId: run.uid || runId }}
                  className="rounded-sm bg-muted px-2 py-0.5 font-mono text-[12px] text-brand hover:underline"
                >
                  {appId}
                </Link>
              ))}
            </span>
          )}
        </div>

        {producedDigest && (
          <div className="flex flex-wrap items-center gap-2 rounded-md border border-border bg-card px-3 py-2 text-[13px]">
            <Package className="size-4 shrink-0 text-brand" aria-hidden="true" />
            <span className="font-medium text-foreground">产出制品</span>
            <CopyableCode
              value={producedPullRef}
              displayValue={formatShortDigest(producedDigest)}
            />
            {artifactAppId && (
              <Link
                to="/projects/$projectId/devops/applications/$applicationId/artifacts"
                params={{ projectId, applicationId: artifactAppId }}
                className="ml-auto text-brand hover:underline"
              >
                查看制品
              </Link>
            )}
          </div>
        )}

        {(run.state === "PIPELINE_RUN_STATE_FAILED" ||
          run.state === "PIPELINE_RUN_STATE_TIMED_OUT") &&
          run.statusMessage && (
            <div
              role="alert"
              className="flex items-start gap-2 rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
            >
              <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <span className="min-w-0 wrap-anywhere">{run.statusMessage}</span>
            </div>
          )}
      </header>

      <RunDag
        tasks={tasks}
        topologyAvailable={Boolean(run.topologyAvailable)}
        selectedTaskName={selectedTaskName}
        onSelectTask={handleSelectTask}
      />

      <RunStepTerminal
        task={selectedTask}
        runActive={runActive}
        logs={logs}
        expandedSteps={expandedSteps}
        onToggleStep={handleToggleStep}
        onToggleAllSteps={handleToggleAllSteps}
        allStepsExpanded={allStepsExpanded}
      />
    </div>
  )
}

function BackNavLink({
  projectId,
  applicationId,
}: {
  projectId: string
  applicationId?: string
}) {
  if (applicationId) {
    return (
      <Link
        to="/projects/$projectId/devops/applications/$applicationId/pipelines"
        params={{ projectId, applicationId }}
        className="inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
      >
        <ArrowLeft className="size-4" aria-hidden="true" />
        返回流水线
      </Link>
    )
  }
  return (
    <Link
      to="/projects/$projectId/devops/runs"
      params={{ projectId }}
      className="inline-flex items-center gap-1.5 text-sm text-muted-foreground hover:text-foreground"
    >
      <ArrowLeft className="size-4" aria-hidden="true" />
      返回流水线
    </Link>
  )
}
