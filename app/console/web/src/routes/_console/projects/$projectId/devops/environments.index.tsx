import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { Globe, Pencil, Plus, Search, Trash2 } from "lucide-react"
import { useMemo, useState } from "react"
import type { Deployment, Env } from "@plateau/api/plateau/devops/v1"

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
import {
  useDeployments,
  useDevOpsLocations,
  useDevOpsWriter,
  useEnvs,
} from "@/features/devops/api"
import { DeploymentStatusBadge } from "@/features/devops/components/deployment-detail"
import {
  DeleteEnvDialog,
  EnvFormDialog,
} from "@/features/devops/components/env-dialogs"
import { summarizeEnvDeploymentIssues } from "@/features/devops/deployment-status"
import {
  extractEnvId,
  filterEnvs,
  resourceHealthStatus,
} from "@/features/devops/model"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/environments/"
)({
  component: DevOpsEnvsPage,
})

function DevOpsEnvsPage() {
  const { projectId } = Route.useParams()
  const navigate = useNavigate()
  const envsQuery = useEnvs(projectId)
  const deploymentsQuery = useDeployments(projectId)
  const locationsQuery = useDevOpsLocations(projectId)
  const writer = useDevOpsWriter(projectId)

  const [keyword, setKeyword] = useState("")
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<Env | undefined>()
  const [deleting, setDeleting] = useState<Env | undefined>()

  const locationLabels = useMemo(() => {
    const map = new Map<string, string>()
    for (const loc of locationsQuery.data ?? []) {
      map.set(loc.locationId, loc.displayName || loc.locationId)
    }
    return map
  }, [locationsQuery.data])

  const deploymentsByEnv = useMemo(() => {
    const map = new Map<string, Deployment[]>()
    for (const dep of deploymentsQuery.data ?? []) {
      if (!dep.env) continue
      const list = map.get(dep.env)
      if (list) list.push(dep)
      else map.set(dep.env, [dep])
    }
    return map
  }, [deploymentsQuery.data])

  const rows = useMemo(
    () => filterEnvs(envsQuery.data ?? [], keyword, locationLabels),
    [envsQuery.data, keyword, locationLabels]
  )

  return (
    <div className="space-y-4">
      <PageHeader
        title="环境"
        action={
          writer.writable ? (
            <Button
              type="button"
              className="gap-1.5"
              onClick={() => {
                setEditing(undefined)
                setFormOpen(true)
              }}
            >
              <Plus className="size-4" aria-hidden="true" />
              <span>新建环境</span>
            </Button>
          ) : undefined
        }
      />

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="relative w-full sm:max-w-sm">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            aria-label="筛选环境"
            placeholder="筛选环境 ID、名称或地域"
            className="pl-8"
          />
        </div>
        <p className="text-[13px] text-muted-foreground">共 {rows.length} 项</p>
      </div>

      {envsQuery.isError ? (
        <div className="rounded-lg border border-border bg-card p-6 text-center text-[14px] text-status-danger">
          {resolveConsoleError(envsQuery.error).message}
        </div>
      ) : envsQuery.isPending ? (
        <div className="rounded-lg border border-border bg-card p-8 text-center text-[14px] text-muted-foreground">
          正在加载环境…
        </div>
      ) : rows.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center">
          <Globe
            className="size-8 text-muted-foreground/70"
            aria-hidden="true"
          />
          <h2 className="mt-3 text-[15px] font-medium text-foreground">
            {keyword ? "没有匹配的环境" : "暂无环境"}
          </h2>
          <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
            {keyword
              ? "请调整筛选条件。"
              : "先创建项目环境，应用即可关联部署到独立的目标命名空间。"}
          </p>
          {!keyword && writer.writable && (
            <Button
              type="button"
              className="mt-4 gap-1.5"
              onClick={() => {
                setEditing(undefined)
                setFormOpen(true)
              }}
            >
              <Plus className="size-4" aria-hidden="true" />
              <span>新建环境</span>
            </Button>
          )}
        </div>
      ) : (
        <div className="overflow-x-auto rounded-lg border border-border bg-card">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>环境</TableHead>
                <TableHead>地域</TableHead>
                <TableHead>应用</TableHead>
                <TableHead>状态</TableHead>
                {writer.writable && (
                  <TableHead className="text-right">操作</TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((item) => {
                const id = extractEnvId(item.name)
                const locId = item.location ?? ""
                const locLabel = locationLabels.get(locId) ?? locId
                const appCount = item.referencedBy?.length ?? 0
                const health = resourceHealthStatus(
                  item.conditions,
                  item.reconciling
                )
                const depIssue = summarizeEnvDeploymentIssues(
                  deploymentsByEnv.get(id) ?? []
                )
                return (
                  <TableRow
                    key={item.name ?? id}
                    className="cursor-pointer"
                    onClick={() =>
                      void navigate({
                        to: "/projects/$projectId/devops/environments/$envId",
                        params: { projectId, envId: id },
                      })
                    }
                  >
                    <TableCell>
                      <div className="space-y-1">
                        <Link
                          to="/projects/$projectId/devops/environments/$envId"
                          params={{ projectId, envId: id }}
                          onClick={(e) => e.stopPropagation()}
                          className="font-medium text-foreground hover:text-brand hover:underline"
                        >
                          {item.displayName || id}
                        </Link>
                        <div
                          className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <span className="font-mono">{id}</span>
                          {item.targetNamespace && (
                            <CopyableCode value={item.targetNamespace} />
                          )}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className="space-y-0.5">
                        <div className="text-sm text-foreground">
                          {locLabel || "—"}
                        </div>
                        {locId && locLabel !== locId && (
                          <div className="font-mono text-xs text-muted-foreground">
                            {locId}
                          </div>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <span className="font-mono text-sm tabular-nums text-foreground">
                        {appCount}
                      </span>
                    </TableCell>
                    <TableCell>
                      <div className="space-y-0.5">
                        {health.tone === "danger" ? (
                          <>
                            <StatusIndicator
                              tone={health.tone}
                              label={health.label}
                            />
                            {health.detail && (
                              <p
                                className="max-w-xs truncate text-xs text-status-danger"
                                title={health.detail}
                              >
                                {health.detail}
                              </p>
                            )}
                          </>
                        ) : depIssue ? (
                          <DeploymentStatusBadge badge={depIssue} />
                        ) : (
                          <StatusIndicator
                            tone={health.tone}
                            label={health.label}
                          />
                        )}
                      </div>
                    </TableCell>
                    {writer.writable && (
                      <TableCell
                        className="text-right"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <div className="inline-flex items-center justify-end gap-1">
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`编辑环境 ${id}`}
                            onClick={() => {
                              setEditing(item)
                              setFormOpen(true)
                            }}
                          >
                            <Pencil className="size-4" aria-hidden="true" />
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            className="text-muted-foreground hover:text-status-danger"
                            aria-label={`删除环境 ${id}`}
                            onClick={() => setDeleting(item)}
                          >
                            <Trash2 className="size-4" aria-hidden="true" />
                          </Button>
                        </div>
                      </TableCell>
                    )}
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}

      <EnvFormDialog
        projectId={projectId}
        open={formOpen}
        editing={editing}
        onOpenChange={(open) => {
          setFormOpen(open)
          if (!open) setEditing(undefined)
        }}
      />
      <DeleteEnvDialog
        projectId={projectId}
        env={deleting}
        open={Boolean(deleting)}
        onOpenChange={(open) => {
          if (!open) setDeleting(undefined)
        }}
      />
    </div>
  )
}
