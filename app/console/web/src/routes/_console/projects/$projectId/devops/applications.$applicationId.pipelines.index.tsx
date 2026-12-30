import type { ListPipelinesResponse } from "@plateau/api/plateau/devops/v1"
import type { UseQueryResult } from "@tanstack/react-query"
import { createFileRoute, Link, Navigate } from "@tanstack/react-router"

import { resolveConsoleError } from "@/api/errors"
import { PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useApplication, usePipelines } from "@/features/devops/api"
import { PipelineDefinitions } from "@/features/devops/components/pipeline-definitions"
import { RunControls, RunRefresh } from "@/features/devops/components/run-controls"
import { RunHistory, useRunPage } from "@/features/devops/components/run-history"
import { StarterPipelineDialog, StarterPipelinePanel } from "@/features/devops/components/starter-pipeline-panel"
import { summarizePipelineSources } from "@/features/devops/model"
import { applicationPipelineFilters, type ApplicationPipelineFilters } from "@/features/devops/run-filters"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/$applicationId/pipelines/")({
  validateSearch: applicationPipelineFilters,
  component: ApplicationPipelinesPage,
})

function ApplicationPipelinesPage() {
  const { projectId, applicationId } = Route.useParams()
  const { pipeline, ref, state } = Route.useSearch()
  const application = useApplication(projectId, applicationId)
  const repoConnId = application.data?.source?.connRef
  const definitions = usePipelines(projectId, {
    applicationId,
    repoConnId,
    ref,
    enabled: application.isSuccess && Boolean(repoConnId),
  })

  if (application.isError) return <RequestError error={application.error} retry={application.refetch} />
  if (application.isPending) {
    return <p role="status" className="py-8 text-center text-sm text-muted-foreground">正在加载应用…</p>
  }
  if (!repoConnId) {
    return <Navigate to="/projects/$projectId/devops/applications/$applicationId/overview"
      params={{ projectId, applicationId }} replace />
  }

  return (
    <ApplicationPipelines key={JSON.stringify([projectId, applicationId, repoConnId, pipeline, ref, state])}
      projectId={projectId} applicationId={applicationId} repoConnId={repoConnId}
      filters={{ pipeline, ref, state }} definitions={definitions} />
  )
}

function ApplicationPipelines({ projectId, applicationId, repoConnId, filters, definitions }: {
  projectId: string
  applicationId: string
  repoConnId: string
  filters: ApplicationPipelineFilters
  definitions: UseQueryResult<Required<Pick<ListPipelinesResponse, "pipelines" | "repoRefs">>>
}) {
  const navigate = Route.useNavigate()
  const page = useRunPage(projectId, {
    applicationId,
    pipelineName: filters.pipeline,
    targetBranch: filters.ref,
    state: filters.state,
  })
  const pipelines = definitions.isSuccess ? definitions.data.pipelines : []
  const sources = definitions.isSuccess ? definitions.data.repoRefs : []
  const { issues, canRetry, allMissing } = summarizePipelineSources(sources)
  const names = new Map<string, string>()
  const branches = new Set<string>()
  if (filters.ref) branches.add(filters.ref)
  for (const source of sources) {
    if (source.defaultBranch) branches.add(source.defaultBranch)
    if (source.resolvedRef) branches.add(source.resolvedRef)
  }
  for (const item of pipelines) {
    const name = item.pipelineName || item.pipelineId
    if (name) names.set(name, name)
  }
  if (page.query.isSuccess) {
    for (const run of page.query.data.pipelineRuns) {
      if (run.pipelineName) names.set(run.pipelineName, run.pipelineName)
      if (run.targetBranch) branches.add(run.targetBranch)
    }
  }

  function update(patch: ApplicationPipelineFilters) {
    void navigate({ search: { ...filters, ...patch }, replace: true })
  }

  function refresh() {
    void definitions.refetch()
    void page.query.refetch()
  }

  const notice = definitions.isPending ? (
    <p role="status" className="text-sm text-muted-foreground">正在读取流水线定义…</p>
  ) : definitions.isError || issues.length > 0 ? (
    <div role="alert" className="flex flex-wrap items-center gap-2 rounded-md bg-status-warning-bg px-3 py-2 text-sm wrap-anywhere text-status-warning">
      <div className="min-w-0 flex-1 basis-56">
        {definitions.isError && resolveConsoleError(definitions.error).message}
        {issues.map(({ id, message }) => <p key={id}>{message}</p>)}
      </div>
      {(definitions.isError || canRetry) && (
        <Button variant="outline" disabled={definitions.isFetching} onClick={() => void definitions.refetch()}>
          重试读取定义
        </Button>
      )}
      <Button asChild variant="outline">
        <Link to="/projects/$projectId/devops/settings/repositories" params={{ projectId }} search={{ repo: repoConnId }}>
          仓库连接
        </Link>
      </Button>
    </div>
  ) : allMissing ? (
    <p className="text-sm text-muted-foreground">当前引用下未发现 .tekton/ 目录，可使用起步示例添加流水线。</p>
  ) : null
  const showStarter = allMissing && !filters.ref && !filters.pipeline && !filters.state
    && page.query.isSuccess && page.query.data.pipelineRuns.length === 0

  return (
    <div className="min-w-0 space-y-4">
      <PageHeader title="流水线" action={
        <div className="flex flex-wrap gap-2">
          <StarterPipelineDialog projectId={projectId} applicationId={applicationId} />
          <RunRefresh refreshing={page.query.isFetching || definitions.isFetching} onRefresh={refresh} />
        </div>
      } />
      <RunControls label="流水线" options={names} value={filters.pipeline} onSelect={(pipeline) => update({ pipeline })}
        branches={branches} filters={filters} onFilter={update}
        onReset={() => void navigate({ search: {}, replace: true })}>
        <PipelineDefinitions pipelines={pipelines} refName={filters.ref || sources[0]?.resolvedRef}>
          {notice}
        </PipelineDefinitions>
      </RunControls>
      {!showStarter && notice}
      <RunHistory projectId={projectId} applicationId={applicationId} page={page}>
        {showStarter ? (
          <div className="min-w-0 space-y-3 rounded-lg border border-border bg-card p-4">
            <h2 className="text-lg font-semibold">添加第一条流水线</h2>
            <p className="text-sm text-muted-foreground">
              未发现 .tekton/ 目录。请确认源码仓库已配置 Webhook，再提交以下示例。
            </p>
            <StarterPipelinePanel projectId={projectId} applicationId={applicationId} />
          </div>
        ) : null}
      </RunHistory>
    </div>
  )
}
