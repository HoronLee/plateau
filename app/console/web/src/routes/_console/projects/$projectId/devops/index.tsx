import { createFileRoute, Link } from "@tanstack/react-router"
import {
  ArrowRight,
  GitBranch,
  Layers,
  Plus,
  Search,
} from "lucide-react"
import { useMemo, useState } from "react"

import { resolveConsoleError } from "@/api/errors"
import {
  CopyableCode,
  PageHeader,
  StatusIndicator,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import {
  useApplications,
  useDevOpsLocations,
  useDevOpsWriter,
  useRepoConnections,
} from "@/features/devops/api"
import { ApplicationFormDialog } from "@/features/devops/components/application-dialogs"
import {
  applicationMode,
  applicationModeLabel,
  extractApplicationId,
  filterApplications,
  resourceHealthStatus,
  type ApplicationMode,
} from "@/features/devops/model"

export const Route = createFileRoute("/_console/projects/$projectId/devops/")({
  component: DevOpsApplicationsPage,
})

function DevOpsApplicationsPage() {
  const { projectId } = Route.useParams()
  const appsQuery = useApplications(projectId)
  const reposQuery = useRepoConnections(projectId)
  const locationsQuery = useDevOpsLocations(projectId)
  const writer = useDevOpsWriter(projectId)

  const [keyword, setKeyword] = useState("")
  const [modeFilter, setModeFilter] = useState<"all" | ApplicationMode>("all")
  const [createOpen, setCreateOpen] = useState(false)

  const rows = useMemo(
    () => filterApplications(appsQuery.data ?? [], keyword, modeFilter),
    [appsQuery.data, keyword, modeFilter]
  )

  return (
    <div className="space-y-4">
      <PageHeader
        title="应用工作台"
        action={
          <div className="flex flex-wrap items-center gap-2">
            <Button asChild variant="outline" className="gap-1.5">
              <Link to="/projects/$projectId/devops/repositories" params={{ projectId }}>
                <GitBranch className="size-4" />
                <span>仓库连接</span>
              </Link>
            </Button>
            {writer.writable && (
              <Button
                type="button"
                className="gap-1.5"
                onClick={() => setCreateOpen(true)}
              >
                <Plus className="size-4" />
                <span>新建应用</span>
              </Button>
            )}
          </div>
        }
      />

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex flex-wrap items-center gap-3">
          <div className="relative w-full sm:w-72">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder="筛选应用 ID、名称、仓库或环境"
              className="pl-8"
            />
          </div>
          <Tabs
            value={modeFilter}
            onValueChange={(value) => setModeFilter(value as "all" | ApplicationMode)}
          >
            <TabsList>
              <TabsTrigger value="all">全部</TabsTrigger>
              <TabsTrigger value="ci-cd">CI + CD</TabsTrigger>
              <TabsTrigger value="ci">仅 CI</TabsTrigger>
              <TabsTrigger value="cd">仅 CD</TabsTrigger>
            </TabsList>
          </Tabs>
        </div>
        <p className="text-[13px] text-muted-foreground">
          共 {rows.length} 项
        </p>
      </div>

      {appsQuery.isError ? (
        <div className="rounded-lg border border-border bg-card p-6 text-center text-[14px] text-status-danger">
          {resolveConsoleError(appsQuery.error).message}
        </div>
      ) : appsQuery.isPending ? (
        <div className="rounded-lg border border-border bg-card p-8 text-center text-[14px] text-muted-foreground">
          正在加载应用…
        </div>
      ) : rows.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center">
          <Layers className="size-8 text-muted-foreground/70" aria-hidden="true" />
          <h2 className="mt-3 text-[15px] font-medium text-foreground">
            {keyword || modeFilter !== "all" ? "没有匹配的应用" : "暂无应用"}
          </h2>
          <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
            {keyword || modeFilter !== "all"
              ? "请调整筛选条件。"
              : "连接代码仓库后即可创建应用。"}
          </p>
          {!keyword && modeFilter === "all" && writer.writable && (
            <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
              {(reposQuery.data?.length ?? 0) === 0 && (
                <Button asChild variant="outline" className="gap-1.5">
                  <Link to="/projects/$projectId/devops/repositories" params={{ projectId }}>
                    <GitBranch className="size-4" />
                    <span>添加仓库连接</span>
                  </Link>
                </Button>
              )}
              <Button type="button" className="gap-1.5" onClick={() => setCreateOpen(true)}>
                <Plus className="size-4" />
                <span>新建应用</span>
              </Button>
            </div>
          )}
        </div>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border bg-card">
          <Table>
            <TableHeader className="bg-muted/60">
              <TableRow>
                <TableHead>状态</TableHead>
                <TableHead>应用</TableHead>
                <TableHead>接入方式</TableHead>
                <TableHead>代码与制品</TableHead>
                <TableHead>部署环境</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((app) => {
                const id = extractApplicationId(app.name)
                const mode = applicationMode(app)
                const health = resourceHealthStatus(app.conditions, app.reconciling)
                const targets = app.delivery?.targets ?? []
                return (
                  <TableRow key={id}>
                    <TableCell>
                      <StatusIndicator tone={health.tone} label={health.label} />
                    </TableCell>
                    <TableCell>
                      <Link
                        to="/projects/$projectId/devops/applications/$applicationId"
                        params={{ projectId, applicationId: id }}
                        className="font-medium text-brand hover:underline"
                      >
                        {app.displayName || id}
                      </Link>
                      {app.displayName && app.displayName !== id && (
                        <div className="font-mono text-[12px] text-muted-foreground">{id}</div>
                      )}
                    </TableCell>
                    <TableCell>
                      <span className="rounded-sm bg-muted px-2 py-0.5 text-[12px] font-medium text-foreground">
                        {applicationModeLabel(mode)}
                      </span>
                    </TableCell>
                    <TableCell className="max-w-[320px] space-y-1">
                      {app.source?.connectionRef ? (
                        <div className="flex items-center gap-1.5 text-[12px] text-muted-foreground">
                          <GitBranch className="size-3.5 shrink-0" />
                          <span className="font-mono text-foreground">{app.source.connectionRef}</span>
                          {app.source.contextDir && (
                            <span className="truncate font-mono">/{app.source.contextDir}</span>
                          )}
                        </div>
                      ) : (
                        <span className="text-[13px] text-muted-foreground">—</span>
                      )}
                      {app.artifact?.repository && (
                        <div>
                          <CopyableCode
                            value={app.artifact.repository}
                            className="max-w-full text-[12px]"
                          />
                        </div>
                      )}
                    </TableCell>
                    <TableCell>
                      {targets.length > 0 ? (
                        <div className="flex flex-wrap gap-1">
                          {targets.map((target) => (
                            <span
                              key={target.environment}
                              className="rounded-sm border border-border bg-muted/60 px-2 py-0.5 font-mono text-[12px] text-foreground"
                            >
                              {target.environment}
                            </span>
                          ))}
                        </div>
                      ) : (
                        <span className="text-[13px] text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button asChild variant="ghost" size="sm" className="gap-1 text-brand">
                        <Link
                          to="/projects/$projectId/devops/applications/$applicationId"
                          params={{ projectId, applicationId: id }}
                        >
                          <span>查看</span>
                          <ArrowRight className="size-3.5" />
                        </Link>
                      </Button>
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}

      {createOpen && (
        <ApplicationFormDialog
          projectId={projectId}
          open={createOpen}
          onOpenChange={setCreateOpen}
          repoConnections={reposQuery.data ?? []}
          locations={locationsQuery.data ?? []}
        />
      )}
    </div>
  )
}
