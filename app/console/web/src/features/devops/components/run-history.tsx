import { Link } from "@tanstack/react-router"
import type { UseQueryResult } from "@tanstack/react-query"
import type { ListPipelineRunsResponse, PipelineRun } from "@plateau/api/plateau/devops/v1"
import {
  applyCursorPage,
  createCursorPagination,
  currentCursorToken,
  hasPrevCursorPage,
  nextCursorPage,
  prevCursorPage,
} from "@servora/proto-utils/crud"
import { Archive, Clock, GitBranch, GitCommitHorizontal, GitPullRequest, User } from "lucide-react"
import { useState, type ReactNode } from "react"

import { StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { usePipelineRuns, type PipelineRunsQueryParams } from "../api"
import {
  formatDurationMs,
  formatRelativeTimestamp,
  formatShortSha,
  pipelineRunStateMeta,
  toRepoWebUrl,
} from "../model"

interface RunPage {
  query: UseQueryResult<Required<ListPipelineRunsResponse>>
  pageNumber: number
  hasPrevious: boolean
  previousPage: () => void
  nextPage: () => void
}

export function useRunPage(projectId: string, params: PipelineRunsQueryParams): RunPage {
  const [cursor, setCursor] = useState(() => createCursorPagination(25))
  const query = usePipelineRuns(projectId, {
    ...params,
    pageSize: cursor.pageSize,
    pageToken: currentCursorToken(cursor),
  })

  function nextPage() {
    if (!query.data?.nextPageToken) return
    const { state } = applyCursorPage(cursor, {
      itemCount: query.data.pipelineRuns.length,
      nextPageToken: query.data.nextPageToken,
    })
    const next = nextCursorPage(state)
    if (next) setCursor(next)
  }

  return {
    query,
    pageNumber: cursor.currentPageIndex + 1,
    hasPrevious: hasPrevCursorPage(cursor),
    previousPage: () => setCursor((current) => prevCursorPage(current) ?? current),
    nextPage,
  }
}

function GitReference({ url, children }: { url?: string; children: ReactNode }) {
  const href = toRepoWebUrl(url)
  return href ? (
    <a href={href} target="_blank" rel="noopener noreferrer"
      className="inline-flex items-center gap-1 text-brand hover:underline">
      {children}
    </a>
  ) : <span className="inline-flex items-center gap-1">{children}</span>
}

function RunRow({
  projectId,
  applicationId,
  applications,
  run,
}: {
  projectId: string
  applicationId?: string
  applications?: ReadonlyMap<string, string>
  run: PipelineRun
}) {
  const start = run.startTime || run.createTime
  const matchedApps = run.matchedApplicationIds?.length
    ? run.matchedApplicationIds
    : run.applicationId ? [run.applicationId] : []
  const pipeline = run.pipelineName || run.k8sName
  const runId = run.uid || run.k8sName
  const title = run.commitTitle || pipeline
  const showAppColumn = !applicationId

  return (
    <TableRow className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 p-3 @3xl:table-row">
      <TableCell className="p-0 @3xl:p-3">
        <div className="flex flex-wrap items-center gap-1.5 @3xl:flex-col @3xl:items-start">
          <StatusIndicator {...pipelineRunStateMeta(run.state)} />
          {run.storageSource === "PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED" && (
            <span className="inline-flex items-center gap-1 text-[13px] text-muted-foreground">
              <Archive className="size-3.5" />已归档
            </span>
          )}
        </div>
      </TableCell>
      {showAppColumn && (
        <TableCell className="col-span-2 min-w-0 p-0 text-[13px] whitespace-normal @3xl:max-w-44 @3xl:p-3">
          {matchedApps.length === 0 ? (
            <span className="text-muted-foreground">未关联</span>
          ) : (
            <div className="flex flex-wrap items-center gap-1.5">
              {matchedApps.map((appId) => (
                <Link
                  key={appId}
                  to="/projects/$projectId/devops/applications/$applicationId/pipelines"
                  params={{ projectId, applicationId: appId }}
                  className="font-medium text-brand hover:underline"
                >
                  {applications?.get(appId) || appId}
                </Link>
              ))}
            </div>
          )}
        </TableCell>
      )}
      <TableCell className="col-span-2 min-w-0 space-y-1 p-0 wrap-anywhere whitespace-normal @3xl:max-w-80 @3xl:p-3">
        <div className="font-medium">
          {runId ? (
            applicationId ? (
              <Link
                to="/projects/$projectId/devops/applications/$applicationId/pipelines/$runId"
                params={{ projectId, applicationId, runId }}
                className="text-foreground hover:text-brand hover:underline"
              >
                {title}
              </Link>
            ) : (
              <Link
                to="/projects/$projectId/devops/runs/$runId"
                params={{ projectId, runId }}
                search={{ from: "runs" }}
                className="text-foreground hover:text-brand hover:underline"
              >
                {title}
              </Link>
            )
          ) : (
            title
          )}
        </div>
        {run.commitTitle && pipeline && (
          <div className="font-mono text-[13px] text-muted-foreground">{pipeline}</div>
        )}
      </TableCell>
      <TableCell className="col-span-2 min-w-0 p-0 font-mono text-[13px] wrap-anywhere whitespace-normal @3xl:max-w-52 @3xl:p-3">
        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5">
          {run.targetBranch && (
            <span className="inline-flex max-w-full items-center gap-1">
              <GitBranch className="size-3.5 shrink-0" />{run.targetBranch}
            </span>
          )}
          {run.commitSha && (
            <GitReference url={run.commitUrl}>
              <GitCommitHorizontal className="size-4" />
              <span title={run.commitSha}>{formatShortSha(run.commitSha)}</span>
            </GitReference>
          )}
        </div>
        {(run.eventType || run.pullRequestNumber) && (
          <div className="mt-1 flex flex-wrap items-center gap-2 text-muted-foreground">
            {run.eventType}
            {run.pullRequestNumber && (
              <GitReference url={run.pullRequestUrl}>
                <GitPullRequest className="size-3.5" />#{run.pullRequestNumber}
              </GitReference>
            )}
          </div>
        )}
      </TableCell>
      <TableCell className="col-span-2 p-0 text-[13px] wrap-anywhere whitespace-normal text-muted-foreground @3xl:max-w-36 @3xl:p-3">
        {run.actor ? (
          <span className="inline-flex items-center gap-1.5"><User className="size-3.5 shrink-0" />{run.actor}</span>
        ) : "—"}
      </TableCell>
      <TableCell className="col-start-2 row-start-1 p-0 text-right text-[13px] @3xl:p-3">
        <time dateTime={start} title={start}>{formatRelativeTimestamp(start)}</time>
        <div className="ml-2 inline-flex items-center gap-1 text-muted-foreground @3xl:mt-1 @3xl:flex @3xl:justify-end">
          <Clock className="size-3.5" />{formatDurationMs(run.durationMs)}
        </div>
      </TableCell>
    </TableRow>
  )
}

export function RunHistory({ projectId, applicationId, applications, page, children }: {
  projectId: string
  applicationId?: string
  applications?: ReadonlyMap<string, string>
  page: RunPage
  children?: ReactNode
}) {
  const { query, pageNumber, hasPrevious, previousPage, nextPage } = page
  const hasNext = query.isSuccess && Boolean(query.data.nextPageToken)
  const showAppColumn = !applicationId

  return (
    <section aria-label="执行记录" className="min-w-0 space-y-3">
      {query.data?.resultsDegraded && (
        <p role="status" className="rounded-md bg-status-warning-bg px-3 py-2 text-sm text-status-warning">
          历史归档暂不可用，当前仅显示实时执行记录。
        </p>
      )}
      {query.isError ? (
        <RequestError error={query.error} retry={query.refetch} />
      ) : query.isPending ? (
        <p role="status" className="py-10 text-center text-sm text-muted-foreground">正在加载执行记录…</p>
      ) : query.data.pipelineRuns.length === 0 ? (
        children ?? (
          <p role="status" className="rounded-lg border border-dashed border-border bg-card px-4 py-12 text-center text-sm text-muted-foreground">
            未发现对应的执行记录
          </p>
        )
      ) : (
        <div className="@container overflow-hidden rounded-lg border border-border bg-card">
          <Table className="block @3xl:table">
            <TableHeader className="sr-only bg-muted/60 @3xl:not-sr-only @3xl:table-header-group">
              <TableRow>
                <TableHead className="px-3">状态</TableHead>
                {showAppColumn && <TableHead className="px-3">应用</TableHead>}
                <TableHead className="px-3">提交</TableHead>
                <TableHead className="px-3">分支</TableHead>
                <TableHead className="px-3">触发人</TableHead>
                <TableHead className="px-3 text-right">时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody className="block @3xl:table-row-group">
              {query.data.pipelineRuns.map((run) => (
                <RunRow
                  key={run.uid || run.name}
                  projectId={projectId}
                  applicationId={applicationId}
                  applications={applications}
                  run={run}
                />
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      {(hasPrevious || hasNext) && (
        <nav aria-label="执行记录分页" className="flex items-center justify-end gap-3">
          <Button variant="outline" disabled={!hasPrevious} onClick={previousPage}>上一页</Button>
          <span className="text-[13px] text-muted-foreground">第 {pageNumber} 页</span>
          <Button variant="outline" disabled={!hasNext || query.isFetching} onClick={nextPage}>下一页</Button>
        </nav>
      )}
    </section>
  )
}
