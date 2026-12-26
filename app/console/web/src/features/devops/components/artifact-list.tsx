import { Link } from "@tanstack/react-router"
import type {
  Artifact,
  ArtifactBuildRun,
  ArtifactRepoSummary,
} from "@plateau/api/plateau/devops/v1"
import {
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  ExternalLink,
  GitBranch,
  GitCommitHorizontal,
  Package,
} from "lucide-react"
import { useCallback, useState } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import {
  buildImagePullRef,
  buildRegistryTagWebUrl,
  formatBytes,
  formatRelativeTimestamp,
  formatShortDigest,
  formatShortSha,
  toRepoWebUrl,
} from "../model"

function CopyPullButton({
  value,
  label = "复制地址",
  compact = false,
}: {
  value: string
  label?: string
  compact?: boolean
}) {
  const [copied, setCopied] = useState(false)

  const handleCopy = useCallback(async () => {
    if (!value) return
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      toast.success("已复制拉取地址")
      window.setTimeout(() => setCopied(false), 1600)
    } catch {
      toast.error("复制失败，请手动复制")
    }
  }, [value])

  return (
    <Button
      type="button"
      variant="outline"
      size={compact ? "icon-sm" : "sm"}
      aria-label={compact ? label : undefined}
      title={value}
      disabled={!value}
      onClick={() => void handleCopy()}
    >
      {copied ? (
        <Check className="size-3.5 text-status-success" aria-hidden="true" />
      ) : (
        <Copy className="size-3.5" aria-hidden="true" />
      )}
      {!compact && <span>{copied ? "已复制" : label}</span>}
    </Button>
  )
}

function TagChip({ repo, tag }: { repo: string; tag: string }) {
  const pullRef = buildImagePullRef(repo, { tag })
  const handleCopy = useCallback(async () => {
    if (!pullRef) return
    try {
      await navigator.clipboard.writeText(pullRef)
      toast.success(`已复制 ${tag}`)
    } catch {
      toast.error("复制失败，请手动复制")
    }
  }, [pullRef, tag])

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      title={pullRef ? `点击复制 ${pullRef}` : tag}
      className="inline-flex max-w-40 items-center rounded-sm border border-border bg-muted/70 px-1.5 py-0.5 font-mono text-[12px] text-foreground transition-colors hover:border-brand/50 hover:text-brand focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="truncate">{tag}</span>
    </button>
  )
}

function BuildRunLine({
  projectId,
  applicationId,
  run,
  showTime = false,
}: {
  projectId: string
  applicationId?: string
  run: ArtifactBuildRun
  showTime?: boolean
}) {
  const runId = run.pipelineRunUid || run.k8sName
  const title = run.commitTitle || run.pipelineName || run.k8sName || runId
  const commitHref = toRepoWebUrl(run.commitUrl)

  return (
    <div className="min-w-0 space-y-0.5">
      <div className="truncate text-[13px] font-medium text-foreground">
        {runId ? (
          applicationId ? (
            <Link
              to="/projects/$projectId/devops/applications/$applicationId/pipelines/$runId"
              params={{ projectId, applicationId, runId }}
              className="hover:text-brand hover:underline"
            >
              {title}
            </Link>
          ) : (
            <Link
              to="/projects/$projectId/devops/runs/$runId"
              params={{ projectId, runId }}
              search={{ from: "runs" }}
              className="hover:text-brand hover:underline"
            >
              {title}
            </Link>
          )
        ) : (
          title
        )}
      </div>
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 font-mono text-[12px] text-muted-foreground">
        {run.commitTitle && run.pipelineName && <span>{run.pipelineName}</span>}
        {run.targetBranch && (
          <span className="inline-flex items-center gap-1">
            <GitBranch className="size-3 shrink-0" aria-hidden="true" />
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
              className="inline-flex items-center gap-0.5 text-brand hover:underline"
            >
              <GitCommitHorizontal className="size-3.5 shrink-0" aria-hidden="true" />
              {formatShortSha(run.commitSha)}
            </a>
          ) : (
            <span title={run.commitSha} className="inline-flex items-center gap-0.5">
              <GitCommitHorizontal className="size-3.5 shrink-0" aria-hidden="true" />
              {formatShortSha(run.commitSha)}
            </span>
          ))}
        {showTime && run.completeTime && (
          <time dateTime={run.completeTime} title={run.completeTime} className="font-sans">
            {formatRelativeTimestamp(run.completeTime)}
          </time>
        )}
      </div>
    </div>
  )
}

function ApplicationArtifactRow({
  projectId,
  applicationId,
  repo,
  registryWebUrl,
  artifact,
}: {
  projectId: string
  applicationId: string
  repo: string
  registryWebUrl?: string
  artifact: Artifact
}) {
  const [expanded, setExpanded] = useState(false)
  const effectiveRepo = artifact.repo || repo
  const tags = artifact.tags ?? []
  const runs = artifact.runs ?? []
  const primaryRun = runs[0]
  const extraRuns = runs.slice(1)
  const pullRef = buildImagePullRef(effectiveRepo, { digest: artifact.digest })
  const detailWebUrl =
    artifact.inRegistry !== false && tags[0]
      ? buildRegistryTagWebUrl(registryWebUrl, tags[0])
      : undefined

  return (
    <TableRow className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-2 p-3 @3xl:table-row">
      <TableCell className="min-w-0 space-y-1.5 p-0 whitespace-normal @3xl:max-w-72 @3xl:p-3">
        <div className="flex flex-wrap items-center gap-1.5">
          {tags.map((tag) => (
            <TagChip key={tag} repo={effectiveRepo} tag={tag} />
          ))}
          {artifact.inRegistry === false && (
            <span className="rounded-sm bg-muted px-1.5 py-0.5 text-[12px] text-muted-foreground">
              仅记录
            </span>
          )}
        </div>
        <div
          title={artifact.digest}
          className="font-mono text-[12px] text-muted-foreground"
        >
          {formatShortDigest(artifact.digest)}
        </div>
      </TableCell>
      <TableCell className="col-span-2 p-0 font-mono text-[13px] text-muted-foreground @3xl:p-3">
        {artifact.platform || "—"}
      </TableCell>
      <TableCell className="col-span-2 p-0 font-mono text-[13px] text-muted-foreground @3xl:p-3">
        {formatBytes(artifact.sizeBytes)}
      </TableCell>
      <TableCell className="col-span-2 min-w-0 space-y-2 p-0 whitespace-normal @3xl:max-w-80 @3xl:p-3">
        {primaryRun ? (
          <>
            <BuildRunLine
              projectId={projectId}
              applicationId={applicationId}
              run={primaryRun}
            />
            {extraRuns.length > 0 && (
              <div className="space-y-1.5">
                <button
                  type="button"
                  onClick={() => setExpanded((prev) => !prev)}
                  className="inline-flex items-center gap-1 text-[12px] text-brand hover:underline"
                >
                  {expanded ? (
                    <ChevronUp className="size-3.5" aria-hidden="true" />
                  ) : (
                    <ChevronDown className="size-3.5" aria-hidden="true" />
                  )}
                  <span>{expanded ? "收起其余构建" : `另 ${extraRuns.length} 次构建`}</span>
                </button>
                {expanded && (
                  <div className="space-y-2 border-l-2 border-border pl-2.5">
                    {extraRuns.map((run) => (
                      <BuildRunLine
                        key={run.pipelineRunUid || run.k8sName}
                        projectId={projectId}
                        applicationId={applicationId}
                        run={run}
                        showTime
                      />
                    ))}
                  </div>
                )}
              </div>
            )}
          </>
        ) : (
          <span className="text-[13px] text-muted-foreground">外部推送</span>
        )}
      </TableCell>
      <TableCell className="col-span-2 p-0 text-[13px] text-muted-foreground @3xl:p-3">
        {artifact.pushTime ? (
          <time dateTime={artifact.pushTime} title={artifact.pushTime}>
            {formatRelativeTimestamp(artifact.pushTime)}
          </time>
        ) : (
          "—"
        )}
      </TableCell>
      <TableCell className="col-start-2 row-start-1 p-0 text-right @3xl:p-3">
        <div className="inline-flex items-center justify-end gap-1.5">
          <CopyPullButton value={pullRef} />
          {detailWebUrl && (
            <Button asChild variant="ghost" size="icon-sm">
              <a
                href={detailWebUrl}
                target="_blank"
                rel="noopener noreferrer"
                aria-label={`在镜像库查看 ${tags[0] || formatShortDigest(artifact.digest)} 详情`}
                title="查看镜像详情"
              >
                <ExternalLink className="size-3.5" aria-hidden="true" />
              </a>
            </Button>
          )}
        </div>
      </TableCell>
    </TableRow>
  )
}

export function ApplicationArtifactTable({
  projectId,
  applicationId,
  repo,
  registryWebUrl,
  artifacts,
}: {
  projectId: string
  applicationId: string
  repo: string
  registryWebUrl?: string
  artifacts: readonly Artifact[]
}) {
  return (
    <div className="@container overflow-hidden rounded-lg border border-border bg-card">
      <Table className="block @3xl:table">
        <TableHeader className="sr-only bg-muted/60 @3xl:not-sr-only @3xl:table-header-group">
          <TableRow>
            <TableHead className="px-3">版本</TableHead>
            <TableHead className="px-3">架构</TableHead>
            <TableHead className="px-3">大小</TableHead>
            <TableHead className="px-3">构建</TableHead>
            <TableHead className="px-3">推送时间</TableHead>
            <TableHead className="px-3 text-right">
              <span className="sr-only">操作</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody className="block @3xl:table-row-group">
          {artifacts.map((artifact) => (
            <ApplicationArtifactRow
              key={artifact.digest || artifact.name}
              projectId={projectId}
              applicationId={applicationId}
              repo={repo}
              registryWebUrl={registryWebUrl}
              artifact={artifact}
            />
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

export function ProjectArtifactRepoTable({
  projectId,
  repos,
}: {
  projectId: string
  repos: readonly ArtifactRepoSummary[]
}) {
  return (
    <div className="@container overflow-hidden rounded-lg border border-border bg-card">
      <Table className="block @3xl:table">
        <TableHeader className="sr-only bg-muted/60 @3xl:not-sr-only @3xl:table-header-group">
          <TableRow>
            <TableHead className="px-3">应用</TableHead>
            <TableHead className="px-3">最新版本</TableHead>
            <TableHead className="px-3">大小</TableHead>
            <TableHead className="px-3">最近构建</TableHead>
            <TableHead className="px-3">推送时间</TableHead>
            <TableHead className="px-3 text-right">
              <span className="sr-only">操作</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody className="block @3xl:table-row-group">
          {repos.map((item) => {
            const latest = item.latestArtifact
            const latestRun = latest?.runs?.[0]
            const tags = (latest?.tags ?? []).slice(0, 2)
            const extraTagCount = Math.max(0, (latest?.tags?.length ?? 0) - 2)
            const pullRef = latest?.digest
              ? buildImagePullRef(item.repo, { digest: latest.digest })
              : ""
            const webUrl = toRepoWebUrl(item.registryWebUrl)
            const appLabel = item.applicationDisplayName || item.applicationId
            const repoLabel = item.repoPath || item.repo
            const countLabel =
              item.artifactCount && item.artifactCount > 0
                ? `${item.artifactCount} 个版本`
                : "暂无版本"

            return (
              <TableRow
                key={item.repo || item.repoPath}
                className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 p-3 @3xl:table-row"
              >
                <TableCell className="min-w-0 space-y-1 p-0 whitespace-normal @3xl:max-w-64 @3xl:p-3">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Package className="size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
                    {item.applicationId ? (
                      <Link
                        to="/projects/$projectId/devops/applications/$applicationId/artifacts"
                        params={{ projectId, applicationId: item.applicationId }}
                        className="truncate text-[13px] font-medium text-brand hover:underline"
                      >
                        {appLabel}
                      </Link>
                    ) : (
                      <>
                        <span className="truncate font-mono text-[13px] font-medium text-foreground">
                          {repoLabel}
                        </span>
                        <span className="rounded-sm bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">
                          未关联
                        </span>
                      </>
                    )}
                    {item.registryExternal && (
                      <span className="rounded-sm bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground">
                        外部库
                      </span>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px] text-muted-foreground">
                    {item.applicationId && repoLabel && repoLabel !== appLabel && (
                      <span className="truncate font-mono">{repoLabel}</span>
                    )}
                    <span>{countLabel}</span>
                  </div>
                </TableCell>
                <TableCell className="col-span-2 min-w-0 space-y-1 p-0 whitespace-normal @3xl:max-w-64 @3xl:p-3">
                  {latest ? (
                    <>
                      <div className="flex flex-wrap items-center gap-1">
                        {tags.map((tag) => (
                          <TagChip key={tag} repo={item.repo ?? ""} tag={tag} />
                        ))}
                        {extraTagCount > 0 && (
                          <span className="text-[12px] text-muted-foreground">
                            +{extraTagCount}
                          </span>
                        )}
                      </div>
                      <div
                        title={latest.digest}
                        className="font-mono text-[12px] text-muted-foreground"
                      >
                        {formatShortDigest(latest.digest)}
                      </div>
                    </>
                  ) : (
                    <span className="text-[13px] text-muted-foreground">暂无版本</span>
                  )}
                </TableCell>
                <TableCell className="col-span-2 p-0 font-mono text-[13px] text-muted-foreground @3xl:p-3">
                  <div>{formatBytes(latest?.sizeBytes)}</div>
                  {latest?.platform && (
                    <div className="text-[12px]">{latest.platform}</div>
                  )}
                </TableCell>
                <TableCell className="col-span-2 min-w-0 p-0 whitespace-normal @3xl:max-w-72 @3xl:p-3">
                  {latestRun ? (
                    <BuildRunLine
                      projectId={projectId}
                      applicationId={item.applicationId || undefined}
                      run={latestRun}
                    />
                  ) : latest ? (
                    <span className="text-[13px] text-muted-foreground">外部推送</span>
                  ) : (
                    <span className="text-[13px] text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell className="col-span-2 p-0 text-[13px] text-muted-foreground @3xl:p-3">
                  {latest?.pushTime ? (
                    <time dateTime={latest.pushTime} title={latest.pushTime}>
                      {formatRelativeTimestamp(latest.pushTime)}
                    </time>
                  ) : (
                    "—"
                  )}
                </TableCell>
                <TableCell className="col-start-2 row-start-1 p-0 text-right @3xl:p-3">
                  <div className="inline-flex items-center justify-end gap-1.5">
                    {pullRef && (
                      <CopyPullButton value={pullRef} label="复制最新地址" compact />
                    )}
                    {webUrl && (
                      <Button asChild variant="ghost" size="icon-sm">
                        <a
                          href={webUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          aria-label={`在镜像库打开 ${repoLabel}`}
                          title="打开镜像库"
                        >
                          <ExternalLink className="size-3.5" aria-hidden="true" />
                        </a>
                      </Button>
                    )}
                  </div>
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </div>
  )
}
