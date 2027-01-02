import { Link } from "@tanstack/react-router"
import type {
  Deployment,
  DeploymentResource,
} from "@plateau/api/plateau/devops/v1"
import {
  AlertCircle,
  ArrowLeft,
  ExternalLink,
  FileCode2,
  GitBranch,
  Layers,
} from "lucide-react"
import { useMemo, useState } from "react"

import { resolveConsoleError } from "@/api/errors"
import {
  CopyableCode,
  PageHeader,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { cn } from "@/lib/utils"
import { useApplication, useDeployment, useDevOpsLocations } from "../api"
import {
  buildCommitWebUrl,
  formatArtifactDisplay,
  resolveDeploymentStatusBadge,
  type DeploymentBadgeTone,
  type DeploymentStatusBadgeModel,
} from "../deployment-status"
import {
  formatRelativeTimestamp,
  formatShortSha,
  toRepoWebUrl,
} from "../model"
import {
  DeploymentResourceDrawer,
  type ResourceDrawerTab,
} from "./deployment-resource-drawer"
import { ManifestSnippetDialog } from "./manifest-snippet-dialog"

export function DeploymentStatusBadge({
  badge,
}: {
  badge: DeploymentStatusBadgeModel
}) {
  const styles: Record<DeploymentBadgeTone, string> = {
    success: "bg-status-success-bg text-status-success",
    warning: "bg-status-warning-bg text-status-warning",
    danger: "bg-status-danger-bg text-status-danger",
    info: "bg-primary/10 text-brand",
    neutral: "bg-muted text-muted-foreground",
  }
  const dotStyles: Record<DeploymentBadgeTone, string> = {
    success: "bg-status-success",
    warning: "bg-status-warning",
    danger: "bg-status-danger",
    info: "bg-brand",
    neutral: "bg-muted-foreground",
  }

  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <span
        className={cn(
          "inline-flex items-center gap-1.5 rounded-sm px-2 py-0.5 text-[13px] font-medium",
          styles[badge.tone]
        )}
      >
        <span
          aria-hidden="true"
          className={cn("size-1.5 rounded-full", dotStyles[badge.tone])}
        />
        <span>{badge.label}</span>
      </span>
      {badge.secondary && (
        <span className="rounded-sm bg-status-warning-bg px-1.5 py-0.5 text-xs font-medium text-status-warning">
          {badge.secondary}
        </span>
      )}
    </span>
  )
}

export function ArtifactSummaryInline({
  artifacts,
}: {
  artifacts?: readonly string[]
}) {
  const summary = formatArtifactDisplay(artifacts)
  if (!summary) {
    return <span className="text-[13px] text-muted-foreground">—</span>
  }
  return (
    <span className="inline-flex max-w-full flex-wrap items-center gap-1.5">
      <CopyableCode
        value={summary.primaryFull}
        displayValue={summary.primaryShort}
      />
      {summary.extraCount > 0 && (
        <span
          title={summary.all.slice(1).join("\n")}
          className="rounded-sm bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground"
        >
          +{summary.extraCount}
        </span>
      )}
    </span>
  )
}

export function DeploymentExternalUrlsInline({
  urls,
}: {
  urls?: readonly string[]
}) {
  const valid = (urls ?? []).filter(Boolean)
  if (valid.length === 0) {
    return <span className="text-[13px] text-muted-foreground">—</span>
  }
  return (
    <div className="flex flex-wrap items-center gap-2">
      {valid.map((url) => (
        <a
          key={url}
          href={url}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(e) => e.stopPropagation()}
          className="inline-flex items-center gap-1 font-mono text-[13px] text-brand hover:underline"
        >
          <span className="max-w-56 truncate">
            {url.replace(/^https?:\/\//i, "")}
          </span>
          <ExternalLink className="size-3.5 shrink-0" aria-hidden="true" />
        </a>
      ))}
    </div>
  )
}

export function DeploymentDetailView({
  projectId,
  applicationId,
  envId,
  fromEnv = false,
}: {
  projectId: string
  applicationId: string
  envId: string
  fromEnv?: boolean
}) {
  const depQuery = useDeployment(projectId, applicationId, envId)
  const appQuery = useApplication(projectId, applicationId)
  const locationsQuery = useDevOpsLocations(projectId)

  const [snippetOpen, setSnippetOpen] = useState(false)
  const [selectedResource, setSelectedResource] =
    useState<DeploymentResource>()
  const [drawerTab, setDrawerTab] = useState<ResourceDrawerTab>("events")

  const locationLabels = useMemo(() => {
    const map = new Map<string, string>()
    for (const loc of locationsQuery.data ?? []) {
      map.set(loc.locationId, loc.displayName || loc.locationId)
    }
    return map
  }, [locationsQuery.data])

  if (depQuery.isError) {
    return (
      <p role="alert" className="text-sm text-status-danger">
        {resolveConsoleError(depQuery.error).message}
      </p>
    )
  }

  if (!depQuery.data) {
    return (
      <p className="text-sm text-muted-foreground">正在加载部署详情…</p>
    )
  }

  const dep: Deployment = depQuery.data
  const appTitle =
    dep.applicationDisplayName ||
    appQuery.data?.displayName ||
    dep.applicationId ||
    applicationId
  const envTitle = dep.envDisplayName || dep.env || envId
  const mainBadge = resolveDeploymentStatusBadge({
    syncState: dep.syncState,
    healthState: dep.healthState,
    clusterUnreachable: dep.clusterUnreachable,
  })
  const locLabel = dep.location
    ? (locationLabels.get(dep.location) ?? dep.location)
    : "—"
  const repoWebUrl = toRepoWebUrl(dep.repoUrl)
  const commitUrl = buildCommitWebUrl(dep.repoUrl, dep.syncedRevision)
  const resources = dep.resources ?? []
  const ownedPods = resources.filter(
    (item) => item.kind === "Pod" && item.liveExists
  )
  const history = dep.history ?? []
  const externalUrls = dep.externalUrls ?? []
  const internalUrls = dep.internalUrls ?? []
  const errorNotice = dep.clusterUnreachable
    ? dep.clusterMessage || "目标集群暂不可达"
    : dep.syncError

  function openResource(
    item: DeploymentResource,
    tab: ResourceDrawerTab
  ) {
    setSelectedResource(item)
    setDrawerTab(tab)
  }

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        {fromEnv ? (
          <Link
            to="/projects/$projectId/devops/environments/$envId"
            params={{ projectId, envId }}
            className="inline-flex items-center gap-1.5 text-[13px] text-muted-foreground hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" aria-hidden="true" />
            <span>返回环境 {envTitle}</span>
          </Link>
        ) : (
          <Link
            to="/projects/$projectId/devops/applications/$applicationId/deployments"
            params={{ projectId, applicationId }}
            className="inline-flex items-center gap-1.5 text-[13px] text-muted-foreground hover:text-foreground"
          >
            <ArrowLeft className="size-3.5" aria-hidden="true" />
            <span>返回部署列表</span>
          </Link>
        )}

        <PageHeader
          title={`${appTitle} · ${envTitle}`}
          action={
            <div className="flex flex-wrap items-center gap-2.5">
              <DeploymentStatusBadge badge={mainBadge} />
              {dep.argoUrl && (
                <Button asChild variant="outline" size="sm">
                  <a
                    href={dep.argoUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    <span>Argo CD</span>
                    <ExternalLink className="size-3.5" aria-hidden="true" />
                  </a>
                </Button>
              )}
            </div>
          }
        />
      </div>

      <section className="rounded-lg border border-border bg-card">
        <dl className="grid gap-4 p-4 text-sm sm:grid-cols-2 lg:grid-cols-3 [&_dt]:mb-1 [&_dt]:text-[13px] [&_dt]:text-muted-foreground">
          <div>
            <dt>交付方式</dt>
            <dd className="font-medium text-foreground">Argo CD GitOps</dd>
          </div>

          <div className="min-w-0">
            <dt>配置源</dt>
            <dd className="flex flex-wrap items-center gap-x-2 gap-y-1">
              {repoWebUrl ? (
                <a
                  href={repoWebUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 text-brand hover:underline"
                >
                  <span>{dep.connRef}</span>
                  <ExternalLink className="size-3.5" aria-hidden="true" />
                </a>
              ) : (
                <span>{dep.connRef || "—"}</span>
              )}
              {dep.path && (
                <span className="font-mono text-xs text-muted-foreground">
                  {dep.path}
                </span>
              )}
              {dep.targetRevision && (
                <span className="inline-flex items-center gap-1 font-mono text-xs text-muted-foreground">
                  <GitBranch className="size-3" aria-hidden="true" />
                  {dep.targetRevision}
                </span>
              )}
              {dep.syncedRevision &&
                (commitUrl ? (
                  <a
                    href={commitUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="font-mono text-xs text-brand hover:underline"
                  >
                    {formatShortSha(dep.syncedRevision)}
                  </a>
                ) : (
                  <span className="font-mono text-xs text-muted-foreground">
                    {formatShortSha(dep.syncedRevision)}
                  </span>
                ))}
            </dd>
          </div>

          <div>
            <dt>目标环境</dt>
            <dd className="flex flex-wrap items-center gap-2">
              <span>{locLabel}</span>
              {dep.targetNamespace && (
                <CopyableCode value={dep.targetNamespace} />
              )}
            </dd>
          </div>

          <div>
            <dt>同步策略</dt>
            <dd>{dep.autoSync ? "自动同步" : "手动同步"}</dd>
          </div>

          <div className="min-w-0">
            <dt>制品</dt>
            <dd>
              <ArtifactSummaryInline artifacts={dep.artifacts} />
            </dd>
          </div>

          <div className="min-w-0">
            <dt>访问地址</dt>
            <dd>
              {externalUrls.length > 0 ? (
                <DeploymentExternalUrlsInline urls={externalUrls} />
              ) : internalUrls.length > 0 ? (
                <div className="flex flex-wrap items-center gap-1.5">
                  <CopyableCode value={internalUrls[0]} />
                  <span className="text-xs text-muted-foreground">
                    集群内访问
                  </span>
                </div>
              ) : (
                <span className="text-[13px] text-muted-foreground">
                  无网络入口
                </span>
              )}
            </dd>
          </div>
        </dl>

        {errorNotice && (
          <div className="flex items-start gap-2 border-t border-border bg-status-danger-bg/40 px-4 py-2.5 text-[13px] text-status-danger">
            <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <span className="break-words">{errorNotice}</span>
          </div>
        )}
      </section>

      <section className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">资源</h2>
          {resources.length > 0 && (
            <span className="text-[13px] text-muted-foreground">
              共 {resources.length} 项
            </span>
          )}
        </div>

        {resources.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-10 text-center">
            <Layers
              className="size-7 text-muted-foreground/70"
              aria-hidden="true"
            />
            <h3 className="mt-3 text-[15px] font-medium text-foreground">
              尚未同步出资源
            </h3>
            <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
              向部署仓库目录提交 Kubernetes 清单后，Argo CD 将自动在此同步并展示资源层级。
            </p>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="mt-4 gap-1.5"
              onClick={() => setSnippetOpen(true)}
            >
              <FileCode2 className="size-4" aria-hidden="true" />
              <span>清单示例</span>
            </Button>
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>资源</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>摘要</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {resources.map((res, index) => {
                  const depth = Math.min(res.depth ?? 0, 3)
                  const badge = resolveDeploymentStatusBadge({
                    syncState: res.syncState,
                    healthState: res.healthState,
                    kind: res.kind,
                  })
                  const isPod = res.kind === "Pod" && res.liveExists
                  return (
                    <TableRow
                      key={
                        res.uid ||
                        `${res.group}-${res.kind}-${res.resourceName}-${index}`
                      }
                    >
                      <TableCell>
                        <div
                          className="flex items-center gap-2"
                          style={
                            depth > 0
                              ? { paddingLeft: `${depth * 1.25}rem` }
                              : undefined
                          }
                        >
                          {depth > 0 && (
                            <span
                              aria-hidden="true"
                              className="font-mono text-xs text-muted-foreground/70"
                            >
                              └
                            </span>
                          )}
                          <span className="rounded-sm bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">
                            {res.kind}
                          </span>
                          <span className="font-mono text-[13px] font-medium text-foreground">
                            {res.resourceName}
                          </span>
                        </div>
                      </TableCell>
                      <TableCell>
                        <DeploymentStatusBadge badge={badge} />
                      </TableCell>
                      <TableCell className="max-w-md truncate text-[13px] text-muted-foreground">
                        {res.summary || "—"}
                      </TableCell>
                      <TableCell className="text-right">
                        <div className="inline-flex items-center justify-end gap-1">
                          {isPod && (
                            <Button
                              type="button"
                              variant="ghost"
                              size="sm"
                              onClick={() => openResource(res, "logs")}
                            >
                              日志
                            </Button>
                          )}
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={() =>
                              openResource(
                                res,
                                res.liveExists ? "manifest" : "events"
                              )
                            }
                          >
                            详情
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </section>

      <section className="space-y-3">
        <h2 className="text-lg font-semibold">同步记录</h2>
        {history.length === 0 ? (
          <div className="rounded-lg border border-border bg-card p-6 text-center text-[13px] text-muted-foreground">
            暂无同步记录
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>提交</TableHead>
                  <TableHead>制品</TableHead>
                  <TableHead>结果</TableHead>
                  <TableHead>时间</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {history.map((entry) => {
                  const entryCommitUrl = buildCommitWebUrl(
                    dep.repoUrl,
                    entry.revision
                  )
                  const entryBadge = resolveDeploymentStatusBadge({
                    syncState: entry.resultState,
                    healthState:
                      entry.resultState === "DEPLOYMENT_SYNC_STATE_SYNCED"
                        ? "DEPLOYMENT_HEALTH_STATE_HEALTHY"
                        : undefined,
                  })
                  const resultLabel =
                    entry.resultState === "DEPLOYMENT_SYNC_STATE_SYNCED"
                      ? { tone: "success" as const, label: "已同步" }
                      : entryBadge
                  return (
                    <TableRow key={`${entry.id}-${entry.revision}`}>
                      <TableCell className="font-mono text-[13px]">
                        {entry.revision ? (
                          entryCommitUrl ? (
                            <a
                              href={entryCommitUrl}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="text-brand hover:underline"
                            >
                              {formatShortSha(entry.revision)}
                            </a>
                          ) : (
                            formatShortSha(entry.revision)
                          )
                        ) : (
                          "—"
                        )}
                      </TableCell>
                      <TableCell>
                        <ArtifactSummaryInline artifacts={entry.artifacts} />
                      </TableCell>
                      <TableCell>
                        <div className="space-y-0.5">
                          <DeploymentStatusBadge badge={resultLabel} />
                          {entry.message && (
                            <p className="max-w-md truncate text-xs text-status-danger">
                              {entry.message}
                            </p>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className="text-[13px] text-muted-foreground">
                        {formatRelativeTimestamp(entry.deployTime)}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </section>

      <ManifestSnippetDialog
        open={snippetOpen}
        onOpenChange={setSnippetOpen}
        applicationId={applicationId}
        artifactRepo={appQuery.data?.artifact?.repo}
      />

      <DeploymentResourceDrawer
        open={Boolean(selectedResource)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setSelectedResource(undefined)
        }}
        deploymentName={dep.name}
        targetNamespace={dep.targetNamespace}
        resource={selectedResource}
        ownedPods={ownedPods}
        initialTab={drawerTab}
        onSelectPod={(nextPod) => {
          setSelectedResource(nextPod)
          setDrawerTab("logs")
        }}
      />
    </div>
  )
}
