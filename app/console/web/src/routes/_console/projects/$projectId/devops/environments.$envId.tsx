import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { ArrowLeft, Layers, Pencil } from "lucide-react"
import { useMemo, useState } from "react"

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
  useDeployments,
  useDevOpsLocations,
  useDevOpsWriter,
  useEnvs,
} from "@/features/devops/api"
import {
  ArtifactSummaryInline,
  DeploymentExternalUrlsInline,
  DeploymentStatusBadge,
} from "@/features/devops/components/deployment-detail"
import { EnvFormDialog } from "@/features/devops/components/env-dialogs"
import { resolveDeploymentStatusBadge } from "@/features/devops/deployment-status"
import { extractEnvId, resourceHealthStatus } from "@/features/devops/model"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/environments/$envId"
)({
  component: DevOpsEnvironmentDetailPage,
})

function DevOpsEnvironmentDetailPage() {
  const { projectId, envId } = Route.useParams()
  const navigate = useNavigate()
  const envsQuery = useEnvs(projectId)
  const deploymentsQuery = useDeployments(projectId, { env: envId })
  const locationsQuery = useDevOpsLocations(projectId)
  const writer = useDevOpsWriter(projectId)

  const [editOpen, setEditOpen] = useState(false)

  const env = useMemo(
    () =>
      (envsQuery.data ?? []).find((item) => extractEnvId(item.name) === envId),
    [envsQuery.data, envId]
  )

  const locationLabel = useMemo(() => {
    const locId = env?.location ?? ""
    if (!locId) return "—"
    const matched = (locationsQuery.data ?? []).find(
      (item) => item.locationId === locId
    )
    return matched?.displayName || locId
  }, [env?.location, locationsQuery.data])

  if (envsQuery.isError) {
    return (
      <p role="alert" className="text-sm text-status-danger">
        {resolveConsoleError(envsQuery.error).message}
      </p>
    )
  }
  if (envsQuery.isPending) {
    return <p className="text-sm text-muted-foreground">正在加载环境…</p>
  }
  if (!env) {
    return (
      <div className="space-y-3">
        <Link
          to="/projects/$projectId/devops/environments"
          params={{ projectId }}
          className="inline-flex items-center gap-1.5 text-[13px] text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="size-3.5" aria-hidden="true" />
          <span>返回环境</span>
        </Link>
        <p role="alert" className="text-sm text-status-danger">
          未找到环境 {envId}
        </p>
      </div>
    )
  }

  const health = resourceHealthStatus(env.conditions, env.reconciling)
  const deployments = deploymentsQuery.data ?? []

  return (
    <div className="space-y-6">
      <div className="space-y-3">
        <Link
          to="/projects/$projectId/devops/environments"
          params={{ projectId }}
          className="inline-flex items-center gap-1.5 text-[13px] text-muted-foreground hover:text-foreground"
        >
          <ArrowLeft className="size-3.5" aria-hidden="true" />
          <span>返回环境</span>
        </Link>

        <PageHeader
          title={env.displayName || envId}
          action={
            <div className="flex flex-wrap items-center gap-2.5">
              <StatusIndicator tone={health.tone} label={health.label} />
              {writer.writable && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setEditOpen(true)}
                >
                  <Pencil className="size-3.5" aria-hidden="true" />
                  <span>编辑环境</span>
                </Button>
              )}
            </div>
          }
        />

        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-[13px] text-muted-foreground">
          <span>
            环境 ID <code className="font-mono text-foreground">{envId}</code>
          </span>
          <span>
            地域 <span className="text-foreground">{locationLabel}</span>
          </span>
          {env.targetNamespace && (
            <span className="inline-flex items-center gap-1.5">
              <span>命名空间</span>
              <CopyableCode value={env.targetNamespace} />
            </span>
          )}
        </div>
      </div>

      <section className="space-y-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">已部署应用</h2>
          <span className="text-[13px] text-muted-foreground">
            共 {deployments.length} 项
          </span>
        </div>

        {deploymentsQuery.isError ? (
          <div className="rounded-lg border border-border bg-card p-6 text-center text-sm text-status-danger">
            {resolveConsoleError(deploymentsQuery.error).message}
          </div>
        ) : deploymentsQuery.isPending ? (
          <div className="rounded-lg border border-border bg-card p-8 text-center text-sm text-muted-foreground">
            正在加载应用部署状态…
          </div>
        ) : deployments.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-10 text-center">
            <Layers
              className="size-7 text-muted-foreground/70"
              aria-hidden="true"
            />
            <h3 className="mt-3 text-[15px] font-medium text-foreground">
              暂无已关联应用
            </h3>
            <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
              在应用设置中关联此环境后，部署状态将汇总展示在此处。
            </p>
          </div>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>应用</TableHead>
                  <TableHead>交付方式</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>制品</TableHead>
                  <TableHead>访问地址</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {deployments.map((dep) => {
                  const appId = dep.applicationId ?? ""
                  const badge = resolveDeploymentStatusBadge({
                    syncState: dep.syncState,
                    healthState: dep.healthState,
                    clusterUnreachable: dep.clusterUnreachable,
                  })
                  return (
                    <TableRow
                      key={dep.name || appId}
                      className="cursor-pointer"
                      onClick={() =>
                        void navigate({
                          to: "/projects/$projectId/devops/applications/$applicationId/deployments/$envId",
                          params: { projectId, applicationId: appId, envId },
                          search: { from: "env" },
                        })
                      }
                    >
                      <TableCell>
                        <div className="space-y-0.5">
                          <Link
                            to="/projects/$projectId/devops/applications/$applicationId/deployments/$envId"
                            params={{ projectId, applicationId: appId, envId }}
                            search={{ from: "env" }}
                            onClick={(e) => e.stopPropagation()}
                            className="font-medium text-foreground hover:text-brand hover:underline"
                          >
                            {dep.applicationDisplayName || appId}
                          </Link>
                          {dep.applicationDisplayName &&
                            dep.applicationDisplayName !== appId && (
                              <div className="font-mono text-xs text-muted-foreground">
                                {appId}
                              </div>
                            )}
                        </div>
                      </TableCell>
                      <TableCell className="text-[13px] text-muted-foreground">
                        Argo CD GitOps
                      </TableCell>
                      <TableCell>
                        <DeploymentStatusBadge badge={badge} />
                      </TableCell>
                      <TableCell onClick={(e) => e.stopPropagation()}>
                        <ArtifactSummaryInline artifacts={dep.artifacts} />
                      </TableCell>
                      <TableCell>
                        <DeploymentExternalUrlsInline urls={dep.externalUrls} />
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </section>

      <EnvFormDialog
        projectId={projectId}
        open={editOpen}
        editing={env}
        onOpenChange={setEditOpen}
      />
    </div>
  )
}
