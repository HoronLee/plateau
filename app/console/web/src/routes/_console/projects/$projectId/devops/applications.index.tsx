import { createFileRoute, Link } from "@tanstack/react-router"
import { GitBranch, Layers, Plus, Search } from "lucide-react"
import { useMemo } from "react"

import { resolveConsoleError } from "@/api/errors"
import { PageHeader, StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useApplications, useDevOpsWriter, usePipelineRuns } from "@/features/devops/api"
import {
  applicationModeLabel,
  extractApplicationId,
  filterApplications,
  formatRelativeTimestamp,
  formatShortSha,
  latestRunByApplication,
  pipelineRunStateMeta,
  resourceHealthStatus,
  type ApplicationMode,
} from "@/features/devops/model"

const modeOptions = ["ci-cd", "ci", "cd"] as const

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/")({
  validateSearch: (search): { q?: string; mode?: ApplicationMode } => ({
    q: typeof search.q === "string" && search.q ? search.q : undefined,
    mode: modeOptions.find((value) => value === search.mode),
  }),
  component: DevOpsApplicationsPage,
})

function DevOpsApplicationsPage() {
  const { projectId } = Route.useParams()
  const { q, mode } = Route.useSearch()
  const navigate = Route.useNavigate()
  const applications = useApplications(projectId)
  const runs = usePipelineRuns(projectId, { pageSize: 100 })
  const { writable } = useDevOpsWriter(projectId)
  const latest = useMemo(() => latestRunByApplication(runs.data?.pipelineRuns ?? []), [runs.data])
  const apps = filterApplications(applications.data ?? [], q ?? "", mode ?? "all")
  const filtered = Boolean(q || mode)

  return (
    <div className="space-y-5">
      <PageHeader
        title="应用"
        action={writable && (
          <Button asChild>
            <Link to="/projects/$projectId/devops/applications/new" params={{ projectId }}>
              <Plus aria-hidden="true" />新建应用
            </Link>
          </Button>
        )}
      />
      <div className="flex flex-wrap items-center gap-3">
        <div className="relative w-full sm:w-80">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input
            aria-label="搜索应用"
            className="pl-8"
            placeholder="搜索应用、仓库或环境"
            value={q ?? ""}
            onChange={(event) => void navigate({ search: { mode, q: event.target.value || undefined }, replace: true })}
          />
        </div>
        <Select
          value={mode ?? "all"}
          onValueChange={(value) => void navigate({
            search: { q, mode: modeOptions.find((option) => option === value) },
            replace: true,
          })}
        >
          <SelectTrigger className="w-36" aria-label="接入方式"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部接入方式</SelectItem>
            {modeOptions.map((value) => (
              <SelectItem key={value} value={value}>{applicationModeLabel(value)}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        {applications.isSuccess && <span className="ml-auto text-[13px] text-muted-foreground">共 {apps.length} 个应用</span>}
      </div>
      {runs.data?.resultsDegraded && (
        <p role="status" className="text-[13px] text-status-warning">历史归档暂不可用，最近构建仅包含实时记录。</p>
      )}
      {applications.isError ? (
        <p role="alert" className="text-sm text-status-danger">{resolveConsoleError(applications.error).message}</p>
      ) : applications.isPending ? (
        <p className="py-8 text-center text-sm text-muted-foreground">正在加载应用…</p>
      ) : apps.length === 0 ? (
        <section className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-border py-12 text-center">
          <Layers className="size-7 text-muted-foreground" aria-hidden="true" />
          <h2 className="font-medium">{filtered ? "没有匹配的应用" : "暂无应用"}</h2>
          {filtered ? (
            <Button variant="outline" onClick={() => void navigate({ search: {}, replace: true })}>清除筛选</Button>
          ) : writable && <p className="text-sm text-muted-foreground">新建应用时，可从 Git 仓库导入或部署已有镜像。</p>}
        </section>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border bg-card">
          <Table className="max-lg:block">
            <TableHeader className="bg-muted/60 max-lg:sr-only">
              <TableRow>
                <TableHead className="pl-4">应用</TableHead>
                <TableHead>配置状态</TableHead>
                <TableHead>最近构建</TableHead>
                <TableHead className="pr-4">部署环境</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody className="max-lg:block">
              {apps.map((app) => {
                const id = extractApplicationId(app.name)
                const params = { projectId, applicationId: id }
                const health = resourceHealthStatus(app.conditions, app.reconciling)
                const run = latest.get(id)
                const targets = app.delivery?.targets ?? []
                return (
                  <TableRow key={id} className="max-lg:grid max-lg:grid-cols-[minmax(0,1fr)_auto] max-lg:gap-x-3 max-lg:gap-y-2 max-lg:p-4 max-lg:[&>td]:min-w-0 max-lg:[&>td]:p-0">
                    <TableCell className="py-3 pl-4 whitespace-normal wrap-anywhere">
                      <Link
                        to="/projects/$projectId/devops/applications/$applicationId/overview"
                        params={params}
                        className="font-medium text-brand hover:underline"
                      >
                        {app.displayName || id}
                      </Link>
                      <div className="mt-1 flex max-w-80 flex-wrap items-center gap-x-1.5 gap-y-1 text-[13px] text-muted-foreground">
                        {app.displayName && app.displayName !== id && <span className="font-mono">{id}</span>}
                        {app.source?.connRef ? (
                          <>
                            <GitBranch className="size-3.5 shrink-0" aria-hidden="true" />
                            <span className="min-w-0 wrap-anywhere">{app.source.connRef}{app.source.contextDir && ` · ${app.source.contextDir}`}</span>
                          </>
                        ) : <span>仅部署</span>}
                      </div>
                    </TableCell>
                    <TableCell><StatusIndicator tone={health.tone} label={health.label} /></TableCell>
                    <TableCell className="max-lg:col-span-2 max-lg:flex max-lg:flex-wrap max-lg:items-center max-lg:gap-2">
                      <span className="text-[13px] text-muted-foreground lg:hidden">最近构建</span>
                      {app.source?.connRef ? (
                        run?.uid ? (
                          <Link
                            to="/projects/$projectId/devops/applications/$applicationId/pipelines/$runId"
                            params={{ ...params, runId: run.uid }}
                            className="inline-flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px] text-muted-foreground hover:text-brand lg:flex-col lg:items-start"
                            aria-label={`查看 ${id} 最近一次构建`}
                          >
                            <StatusIndicator {...pipelineRunStateMeta(run.state)} />
                            <span>{run.commitSha && `${formatShortSha(run.commitSha)} · `}{formatRelativeTimestamp(run.startTime || run.createTime)}</span>
                          </Link>
                        ) : (
                          <Link
                            to="/projects/$projectId/devops/applications/$applicationId/pipelines"
                            params={params}
                            className="inline-flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px] text-muted-foreground hover:text-brand lg:flex-col lg:items-start"
                            aria-label={`查看 ${id} 的流水线`}
                          >
                            {runs.isError ? "构建状态不可用" : runs.isPending ? "加载中…" : "查看流水线"}
                          </Link>
                        )
                      ) : "—"}
                    </TableCell>
                    <TableCell className="pr-4 max-lg:col-span-2 max-lg:flex max-lg:flex-wrap max-lg:items-center max-lg:gap-2">
                      <span className="text-[13px] text-muted-foreground lg:hidden">部署环境</span>
                      {targets.length ? (
                        <Link
                          to="/projects/$projectId/devops/applications/$applicationId/deployments"
                          params={params}
                          className="inline-flex max-w-64 flex-wrap gap-1.5 text-brand hover:underline"
                          aria-label={`查看 ${id} 的部署`}
                        >
                          {targets.map((target) => (
                            <span key={target.environment} className="rounded-sm bg-muted px-2 py-0.5 font-mono text-[13px] whitespace-normal wrap-anywhere">{target.environment}</span>
                          ))}
                        </Link>
                      ) : <span className="text-[13px] text-muted-foreground">未配置</span>}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}
