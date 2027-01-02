import { createFileRoute, Link } from "@tanstack/react-router"
import { ArrowRight, ExternalLink, GitBranch, Package, Settings } from "lucide-react"

import { resolveConsoleError } from "@/api/errors"
import { CopyableCode, PageHeader, StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { useApplication, useDeployments, usePipelineRuns, useRepoConns } from "@/features/devops/api"
import {
  ArtifactSummaryInline,
  DeploymentStatusBadge,
} from "@/features/devops/components/deployment-detail"
import { resolveDeploymentStatusBadge } from "@/features/devops/deployment-status"
import {
  applicationMode,
  applicationModeLabel,
  buildApplicationRegistryWebUrl,
  buildImagePullRef,
  conditionStatusTone,
  extractImageRepo,
  extractRepoConnId,
  formatDurationMs,
  formatRelativeTimestamp,
  formatShortDigest,
  formatShortSha,
  pipelineRunStateMeta,
  resourceHealthStatus,
  toRepoWebUrl,
} from "@/features/devops/model"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/$applicationId/overview")({
  component: DevOpsApplicationOverview,
})

function DevOpsApplicationOverview() {
  const params = Route.useParams()
  const { projectId, applicationId } = params
  const query = useApplication(projectId, applicationId)
  const app = query.data
  const source = app?.source
  const repos = useRepoConns(projectId)
  const runs = usePipelineRuns(projectId, { applicationId, pageSize: 1, enabled: Boolean(source?.connRef) })
  const deployments = useDeployments(projectId, {
    applicationId,
    enabled: Boolean(app?.delivery?.targets?.length),
  })

  if (query.isError) return <p role="alert" className="text-sm text-status-danger">{resolveConsoleError(query.error).message}</p>
  if (!app) return <p className="text-sm text-muted-foreground">正在加载应用…</p>

  const latest = runs.data?.pipelineRuns[0]
  const health = resourceHealthStatus(app.conditions, app.reconciling)
  const repo = source && repos.data?.find((item) => extractRepoConnId(item.name) === source.connRef)
  const sourceUrl = toRepoWebUrl(repo?.repoUrl)
  const registryWebUrl = buildApplicationRegistryWebUrl(app.registryUrl, app.artifact?.repo)
  const targets = app.delivery?.targets ?? []
  const targetStatusByEnv = new Map(app.targetStatuses?.map((s) => [s.env, s]))
  const deploymentByEnv = new Map((deployments.data ?? []).map((d) => [d.env, d]))
  const settings = (
    <Link to="/projects/$projectId/devops/applications/$applicationId/settings" params={params} className="text-sm text-brand hover:underline">
      应用设置
    </Link>
  )

  return (
    <div className="space-y-6">
      <PageHeader
        title={app.displayName || applicationId}
        description={[app.displayName && app.displayName !== applicationId && applicationId, applicationModeLabel(applicationMode(app))].filter(Boolean).join(" · ")}
        action={
          <div className="flex items-center gap-3">
            <StatusIndicator tone={health.tone} label={health.label} />
            <Button asChild variant="outline" size="sm">
              <Link to="/projects/$projectId/devops/applications/$applicationId/settings" params={params}>
                <Settings aria-hidden="true" />应用设置
              </Link>
            </Button>
          </div>
        }
      />
      {source?.connRef && (
        <section className="space-y-3">
          <div className="flex items-center justify-between gap-3">
            <h2 className="text-lg font-semibold">最近构建</h2>
            <Link to="/projects/$projectId/devops/applications/$applicationId/pipelines" params={params} className="inline-flex items-center gap-1 text-sm text-brand hover:underline">
              查看流水线<ArrowRight className="size-4" aria-hidden="true" />
            </Link>
          </div>
          <div className="space-y-3 rounded-lg border border-border bg-card p-4">
            {runs.isError ? (
              <p role="alert" className="text-sm text-status-danger">{resolveConsoleError(runs.error).message}</p>
            ) : runs.isPending ? (
              <p className="text-sm text-muted-foreground">正在加载构建记录…</p>
            ) : (
              <>
                {runs.data.resultsDegraded && <p role="status" className="text-sm text-status-warning">历史归档暂不可用，仅展示实时记录。</p>}
                {latest ? (
                  <div className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusIndicator {...pipelineRunStateMeta(latest.state)} />
                      {latest.uid ? (
                        <Link
                          to="/projects/$projectId/devops/applications/$applicationId/pipelines/$runId"
                          params={{ projectId, applicationId, runId: latest.uid }}
                          className="text-sm font-medium wrap-anywhere text-foreground hover:text-brand hover:underline"
                        >
                          {latest.commitTitle || latest.pipelineName || latest.uid}
                        </Link>
                      ) : (
                        <span className="text-sm font-medium wrap-anywhere">{latest.commitTitle || latest.pipelineName || latest.uid}</span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted-foreground">
                      {latest.commitTitle && <span>{latest.pipelineName}</span>}
                      {latest.targetBranch && <span className="inline-flex items-center gap-1 font-mono wrap-anywhere"><GitBranch className="size-3.5 shrink-0" aria-hidden="true" />{latest.targetBranch}</span>}
                      {latest.commitSha && (latest.commitUrl ? (
                        <a href={latest.commitUrl} target="_blank" rel="noopener noreferrer" className="font-mono text-brand hover:underline">{formatShortSha(latest.commitSha)}</a>
                      ) : <span className="font-mono">{formatShortSha(latest.commitSha)}</span>)}
                      <span>{formatRelativeTimestamp(latest.startTime || latest.createTime)}</span>
                      {latest.durationMs && <span>耗时 {formatDurationMs(latest.durationMs)}</span>}
                    </div>
                    {latest.state === "PIPELINE_RUN_STATE_SUCCEEDED" && latest.imageDigest && (
                      <div className="flex flex-wrap items-center gap-2 pt-1 text-[13px]">
                        <span className="inline-flex items-center gap-1 text-muted-foreground">
                          <Package className="size-3.5 shrink-0" aria-hidden="true" />
                          产出制品
                        </span>
                        <CopyableCode
                          value={
                            extractImageRepo(latest.imageUrl) || app.artifact?.repo
                              ? buildImagePullRef(extractImageRepo(latest.imageUrl) || app.artifact?.repo, {
                                digest: latest.imageDigest,
                              })
                              : latest.imageDigest
                          }
                          displayValue={formatShortDigest(latest.imageDigest)}
                        />
                        <Link
                          to="/projects/$projectId/devops/applications/$applicationId/artifacts"
                          params={params}
                          className="text-brand hover:underline"
                        >
                          查看制品
                        </Link>
                      </div>
                    )}
                  </div>
                ) : <p className="text-sm text-muted-foreground">{runs.data.resultsDegraded ? "暂无实时构建记录" : "暂无构建记录"}</p>}
              </>
            )}
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border pt-3 text-[13px]">
              <span className="text-muted-foreground">源码</span>
              {sourceUrl ? (
                <a href={sourceUrl} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-brand hover:underline">
                  {repo?.displayName || source.connRef}<ExternalLink className="size-3.5" aria-hidden="true" />
                </a>
              ) : <span>{source.connRef}</span>}
              <span className="font-mono wrap-anywhere">{source.contextDir || "/"}</span>
              <Link to="/projects/$projectId/devops/settings/repositories" params={{ projectId }} search={{ repo: source.connRef }} className="ml-auto text-brand hover:underline">仓库连接</Link>
            </div>
          </div>
        </section>
      )}
      {app.artifact?.repo && (
        <section className="flex flex-wrap items-center gap-3 text-sm">
          <h2 className="inline-flex items-center gap-2 font-medium"><Package className="size-4" aria-hidden="true" />镜像仓库</h2>
          <CopyableCode value={app.artifact.repo} className="max-w-full" />
          <Link
            to="/projects/$projectId/devops/applications/$applicationId/artifacts"
            params={params}
            className="text-brand hover:underline"
          >
            制品列表
          </Link>
          {registryWebUrl && <a className="text-brand hover:underline" href={registryWebUrl} target="_blank" rel="noopener noreferrer">打开镜像库</a>}
        </section>
      )}
      <section className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">部署环境</h2>
          {targets.length > 0 && (
            <Link to="/projects/$projectId/devops/applications/$applicationId/deployments" params={params} className="inline-flex items-center gap-1 text-sm text-brand hover:underline">
              查看部署<ArrowRight className="size-4" aria-hidden="true" />
            </Link>
          )}
        </div>
        {targets.length > 0 ? (
          <ul className="divide-y divide-border rounded-lg border border-border bg-card">
            {targets.map((target) => {
              const envId = target.env ?? ""
              if (!envId) return null
              const status = targetStatusByEnv.get(envId)
              const liveDep = deploymentByEnv.get(envId)
              const envTitle = liveDep?.envDisplayName || status?.envDisplayName || envId
              const badge = liveDep
                ? resolveDeploymentStatusBadge({
                    syncState: liveDep.syncState,
                    healthState: liveDep.healthState,
                    clusterUnreachable: liveDep.clusterUnreachable,
                  })
                : undefined
              return (
                <li key={envId} className="flex items-center gap-2 hover:bg-muted/50">
                  <Link
                    to="/projects/$projectId/devops/applications/$applicationId/deployments/$envId"
                    params={{ ...params, envId }}
                    className="flex min-w-0 flex-1 flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-3 text-sm"
                  >
                    <span className="min-w-24 font-medium text-brand">
                      {envTitle}
                      {(liveDep?.envDisplayName || status?.envDisplayName) &&
                        (liveDep?.envDisplayName || status?.envDisplayName) !== envId && (
                          <span className="ml-1.5 font-mono text-xs text-muted-foreground">{envId}</span>
                        )}
                    </span>
                    {badge && <DeploymentStatusBadge badge={badge} />}
                    <span className="text-[13px] text-muted-foreground">{liveDep?.location || status?.location || "—"}</span>
                    <span className="min-w-0 flex-1 truncate font-mono text-[13px] text-muted-foreground">{target.connRef} · {target.path}</span>
                    {liveDep?.artifacts && liveDep.artifacts.length > 0 && (
                      <span onClick={(e) => { e.preventDefault(); e.stopPropagation() }}>
                        <ArtifactSummaryInline artifacts={liveDep.artifacts} />
                      </span>
                    )}
                  </Link>
                  {(liveDep?.argoUrl || status?.argoUrl) && (
                    <a
                      href={liveDep?.argoUrl || status?.argoUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      aria-label={`在 Argo CD 中打开 ${envId}`}
                      title="在 Argo CD 中打开"
                      className="mr-3 inline-flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-brand"
                    >
                      <ExternalLink className="size-3.5" aria-hidden="true" />
                    </a>
                  )}
                </li>
              )
            })}
          </ul>
        ) : <p className="text-sm text-muted-foreground">未配置部署环境，可在{settings}中关联。</p>}
      </section>
      {app.conditions?.length ? (
        <details className="border-t border-border pt-4" open={health.tone === "danger"}>
          <summary className="cursor-pointer text-sm font-medium">配置状态</summary>
          <ul className="mt-2 divide-y divide-border">
            {app.conditions.map((condition) => (
              <li key={condition.type} className="flex flex-wrap items-center gap-2 py-2 text-[13px] wrap-anywhere">
                <span className="font-mono">{condition.type}</span>
                <StatusIndicator {...conditionStatusTone(condition.status)} />
                <span>{condition.reason}</span>
                <span className="text-muted-foreground">{condition.message}</span>
              </li>
            ))}
          </ul>
        </details>
      ) : null}
    </div>
  )
}
