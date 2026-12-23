import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import {
  ArrowLeft,
  ExternalLink,
  GitBranch,
  Package,
  Pencil,
  Rocket,
  Trash2,
} from "lucide-react"
import { useState } from "react"

import { resolveConsoleError } from "@/api/errors"
import {
  CopyableCode,
  PageHeader,
  StatusIndicator,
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
import {
  useApplication,
  useDevOpsLocations,
  useDevOpsWriter,
  useRepoConnections,
} from "@/features/devops/api"
import {
  ApplicationFormDialog,
  DeleteApplicationDialog,
} from "@/features/devops/components/application-dialogs"
import {
  applicationMode,
  applicationModeLabel,
  conditionStatusTone,
  extractRepoConnectionId,
  resourceHealthStatus,
  toRepoWebUrl,
} from "@/features/devops/model"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/applications/$applicationId"
)({
  component: DevOpsApplicationDetailPage,
})

function DevOpsApplicationDetailPage() {
  const { projectId, applicationId } = Route.useParams()
  const navigate = useNavigate()
  const appQuery = useApplication(projectId, applicationId)
  const reposQuery = useRepoConnections(projectId)
  const locationsQuery = useDevOpsLocations(projectId)
  const writer = useDevOpsWriter(projectId)

  const [editOpen, setEditOpen] = useState(false)
  const [deleteOpen, setDeleteOpen] = useState(false)

  const app = appQuery.data
  const health = resourceHealthStatus(app?.conditions, app?.reconciling)
  const mode = applicationMode(app)
  const targetStatusByEnv = new Map(
    (app?.targetStatuses ?? []).map((item) => [item.environment ?? "", item])
  )
  const repoUrlById = new Map(
    (reposQuery.data ?? []).map((item) => [
      extractRepoConnectionId(item.name),
      toRepoWebUrl(item.repoUrl),
    ])
  )
  const sourceWebUrl = app?.source?.connectionRef
    ? repoUrlById.get(app.source.connectionRef)
    : undefined

  return (
    <div className="space-y-5">
      <div>
        <Link
          to="/projects/$projectId/devops"
          params={{ projectId }}
          className="inline-flex items-center gap-1.5 text-[13px] text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeft className="size-3.5" />
          <span>应用工作台</span>
        </Link>
      </div>

      {appQuery.isError ? (
        <div className="rounded-lg border border-border bg-card p-6 text-center text-[14px] text-status-danger">
          {resolveConsoleError(appQuery.error).message}
        </div>
      ) : appQuery.isPending || !app ? (
        <div className="rounded-lg border border-border bg-card p-8 text-center text-[14px] text-muted-foreground">
          正在加载应用…
        </div>
      ) : (
        <>
          <PageHeader
            title={app.displayName || applicationId}
            description={`${applicationId} · ${applicationModeLabel(mode)}`}
            action={
              <div className="flex flex-wrap items-center gap-2">
                <StatusIndicator tone={health.tone} label={health.label} />
                {writer.writable && (
                  <>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="gap-1.5"
                      onClick={() => setEditOpen(true)}
                    >
                      <Pencil className="size-3.5" />
                      <span>编辑</span>
                    </Button>
                    <Button
                      type="button"
                      variant="destructive"
                      size="sm"
                      className="gap-1.5"
                      onClick={() => setDeleteOpen(true)}
                    >
                      <Trash2 className="size-3.5" />
                      <span>删除</span>
                    </Button>
                  </>
                )}
              </div>
            }
          />

          <div className="grid gap-4 lg:grid-cols-2">
            {/* Source Card */}
            <section className="space-y-3 rounded-lg border border-border bg-card p-5">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <GitBranch className="size-4 text-brand" aria-hidden="true" />
                  <h2 className="text-[15px] font-semibold text-foreground">代码仓库</h2>
                </div>
                {sourceWebUrl && (
                  <a
                    href={sourceWebUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1 text-[13px] text-brand hover:underline"
                  >
                    <span>打开代码库</span>
                    <ExternalLink className="size-3.5" />
                  </a>
                )}
              </div>
              {app.source?.connectionRef ? (
                <dl className="space-y-2.5 text-[13px]">
                  <div className="flex items-center justify-between gap-4">
                    <dt className="text-muted-foreground">仓库连接</dt>
                    <dd className="font-mono text-foreground">{app.source.connectionRef}</dd>
                  </div>
                  <div className="flex items-center justify-between gap-4">
                    <dt className="text-muted-foreground">构建目录</dt>
                    <dd className="font-mono text-foreground">{app.source.contextDir || "/"}</dd>
                  </div>
                </dl>
              ) : (
                <p className="text-[13px] text-muted-foreground">未关联代码仓库</p>
              )}
            </section>

            {/* Artifact Card */}
            <section className="space-y-3 rounded-lg border border-border bg-card p-5">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Package className="size-4 text-brand" aria-hidden="true" />
                  <h2 className="text-[15px] font-semibold text-foreground">镜像仓库</h2>
                </div>
                {app.registryUrl && (
                  <a
                    href={app.registryUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1 text-[13px] text-brand hover:underline"
                  >
                    <span>打开镜像库</span>
                    <ExternalLink className="size-3.5" />
                  </a>
                )}
              </div>
              {app.artifact?.repository ? (
                <CopyableCode value={app.artifact.repository} className="max-w-full" />
              ) : (
                <p className="text-[13px] text-muted-foreground">未配置镜像仓库</p>
              )}
            </section>
          </div>

          {/* CD Targets Section */}
          <section className="space-y-3 rounded-lg border border-border bg-card p-5">
            <div className="flex items-center gap-2">
              <Rocket className="size-4 text-brand" aria-hidden="true" />
              <h2 className="text-[15px] font-semibold text-foreground">部署环境</h2>
            </div>

            {(app.delivery?.targets?.length ?? 0) === 0 ? (
              <p className="text-[13px] text-muted-foreground">未配置部署环境</p>
            ) : (
              <div className="overflow-hidden rounded-md border border-border">
                <Table>
                  <TableHeader className="bg-muted/60">
                    <TableRow>
                      <TableHead>环境</TableHead>
                      <TableHead>区域</TableHead>
                      <TableHead>部署仓库与目录</TableHead>
                      <TableHead>同步方式</TableHead>
                      <TableHead>Argo CD</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(app.delivery?.targets ?? []).map((target) => {
                      const status = targetStatusByEnv.get(target.environment ?? "")
                      return (
                        <TableRow key={target.environment}>
                          <TableCell className="font-mono font-medium text-foreground">
                            {target.environment}
                          </TableCell>
                          <TableCell className="font-mono text-[13px] text-muted-foreground">
                            {target.location || "local"}
                          </TableCell>
                          <TableCell className="text-[13px]">
                            <div className="font-mono text-foreground">{target.connectionRef}</div>
                            <div className="font-mono text-[12px] text-muted-foreground">
                              {target.targetRevision || "HEAD"} · {target.path}
                            </div>
                          </TableCell>
                          <TableCell>
                            <StatusIndicator
                              tone={target.autoSync === false ? "neutral" : "success"}
                              label={target.autoSync === false ? "手动同步" : "自动同步"}
                            />
                          </TableCell>
                          <TableCell>
                            {status?.argoApplication ? (
                              status.argoUrl ? (
                                <a
                                  href={status.argoUrl}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  className="inline-flex items-center gap-1 font-mono text-[13px] text-brand hover:underline"
                                >
                                  <span>{status.argoApplication}</span>
                                  <ExternalLink className="size-3.5" />
                                </a>
                              ) : (
                                <span className="font-mono text-[13px] text-foreground">
                                  {status.argoApplication}
                                </span>
                              )
                            ) : (
                              <span className="text-[13px] text-muted-foreground">同步中…</span>
                            )}
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </section>

          {/* Conditions Section */}
          <section className="space-y-3 rounded-lg border border-border bg-card p-5">
            <h2 className="text-[15px] font-semibold text-foreground">状态详情</h2>
            {(app.conditions?.length ?? 0) === 0 ? (
              <p className="text-[13px] text-muted-foreground">正在同步状态…</p>
            ) : (
              <div className="overflow-hidden rounded-md border border-border">
                <Table>
                  <TableHeader className="bg-muted/60">
                    <TableRow>
                      <TableHead>类型</TableHead>
                      <TableHead>状态</TableHead>
                      <TableHead>原因</TableHead>
                      <TableHead>说明</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {(app.conditions ?? []).map((cond) => {
                      const badge = conditionStatusTone(cond.status)
                      return (
                        <TableRow key={cond.type}>
                          <TableCell className="font-mono text-[13px] font-medium text-foreground">
                            {cond.type}
                          </TableCell>
                          <TableCell>
                            <StatusIndicator tone={badge.tone} label={badge.label} />
                          </TableCell>
                          <TableCell className="font-mono text-[12px] text-muted-foreground">
                            {cond.reason || "—"}
                          </TableCell>
                          <TableCell className="text-[13px] text-muted-foreground">
                            {cond.message || "—"}
                          </TableCell>
                        </TableRow>
                      )
                    })}
                  </TableBody>
                </Table>
              </div>
            )}
          </section>

          {editOpen && (
            <ApplicationFormDialog
              projectId={projectId}
              open={editOpen}
              onOpenChange={setEditOpen}
              editing={app}
              repoConnections={reposQuery.data ?? []}
              locations={locationsQuery.data ?? []}
            />
          )}

          {deleteOpen && (
            <DeleteApplicationDialog
              projectId={projectId}
              application={app}
              open={deleteOpen}
              onOpenChange={setDeleteOpen}
              onDeleted={() => {
                void navigate({ to: "/projects/$projectId/devops", params: { projectId } })
              }}
            />
          )}
        </>
      )}
    </div>
  )
}
