import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { FolderPlus, RotateCcw, Search } from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"

import { createResourceManagerApi } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useOrganizationQuery,
  useProjectsQuery,
} from "@/api/queries"
import {
  CopyableCode,
  PageHeader,
  StatusIndicator,
} from "@/components/brand/console-brand-mark"
import { CreateProjectDialog } from "@/components/shell/create-dialogs"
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
import { formatDateTime } from "@/lib/resource-names"

export const Route = createFileRoute("/_console/orgs/$orgId/projects")({
  component: OrganizationProjectsPage,
})

function OrganizationProjectsPage() {
  const { orgId } = Route.useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()

  const [viewMode, setViewMode] = useState<"active" | "deleted">("active")
  const [keyword, setKeyword] = useState("")
  const [createOpen, setCreateOpen] = useState(false)
  const [restoringId, setRestoringId] = useState<string | null>(null)

  const orgQuery = useOrganizationQuery(orgId)
  const projectsQuery = useProjectsQuery(orgId, viewMode === "deleted")

  const isFrozen = orgQuery.data?.state === "ORGANIZATION_STATE_FROZEN"

  const filteredProjects = useMemo(() => {
    const raw = projectsQuery.data ?? []
    const scoped = raw.filter((item) =>
      viewMode === "deleted"
        ? item.state === "PROJECT_STATE_DELETED"
        : item.state !== "PROJECT_STATE_DELETED"
    )
    const q = keyword.trim().toLowerCase()
    if (!q) return scoped
    return scoped.filter(
      (item) =>
        (item.displayName ?? "").toLowerCase().includes(q) ||
        (item.projectId ?? "").toLowerCase().includes(q) ||
        (item.slug ?? "").toLowerCase().includes(q)
    )
  }, [projectsQuery.data, viewMode, keyword])

  const handleUndelete = async (projectId: string, etag?: string) => {
    setRestoringId(projectId)
    try {
      const restored =
        await createResourceManagerApi().projectService.UndeleteProject({
          name: ProjectName.format({ project: projectId }),
          etag,
        })
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: consoleQueryKeys.projects(orgId, false),
        }),
        queryClient.invalidateQueries({
          queryKey: consoleQueryKeys.projects(orgId, true),
        }),
      ])
      toast.success(`已恢复项目「${restored.displayName ?? projectId}」`)
      setViewMode("active")
    } catch (err) {
      toast.error(resolveConsoleError(err, "恢复项目失败。").message)
    } finally {
      setRestoringId(null)
    }
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="项目"
        description="聚合各类服务"
        action={
          <Button
            type="button"
            disabled={isFrozen}
            onClick={() => setCreateOpen(true)}
          >
            创建项目
          </Button>
        }
      />

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="relative w-full sm:max-w-xs">
          <Search
            className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            placeholder="搜索项目名称或 ID…"
            className="pl-8"
          />
        </div>

        <Tabs
          value={viewMode}
          onValueChange={(val) => setViewMode(val as "active" | "deleted")}
        >
          <TabsList>
            <TabsTrigger value="active">正常项目</TabsTrigger>
            <TabsTrigger value="deleted">已删除项目</TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      {projectsQuery.isLoading ? (
        <div className="space-y-2 rounded-lg border border-border bg-card p-6">
          <div className="h-5 w-44 animate-pulse rounded bg-muted" />
          <div className="h-5 w-full animate-pulse rounded bg-muted" />
        </div>
      ) : filteredProjects.length === 0 ? (
        <div className="flex flex-col items-start justify-between gap-4 rounded-lg border border-border bg-card p-6 sm:flex-row sm:items-center">
          <div className="space-y-1">
            <h2 className="text-[16px] font-semibold text-foreground">
              {keyword.trim()
                ? "未找到匹配的项目"
                : viewMode === "deleted"
                  ? "暂无已删除项目"
                  : "还没有项目"}
            </h2>
            <p className="text-[14px] text-muted-foreground">
              {keyword.trim()
                ? "请尝试其他关键词。"
                : viewMode === "deleted"
                  ? "删除后的项目会在此保留，可随时恢复。"
                  : "创建你的第一个项目以开始使用各类云服务。"}
            </p>
          </div>
          {viewMode === "active" && !keyword.trim() && (
            <Button
              type="button"
              disabled={isFrozen}
              onClick={() => setCreateOpen(true)}
              className="shrink-0 gap-1.5"
            >
              <FolderPlus className="size-4" />
              <span>创建项目</span>
            </Button>
          )}
        </div>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border bg-card">
          <Table>
            <TableHeader className="bg-muted/70">
              <TableRow>
                <TableHead className="pl-4">项目名称</TableHead>
                <TableHead>项目 ID</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>更新时间</TableHead>
                <TableHead className="pr-4 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredProjects.map((proj) => {
                const pid = proj.projectId ?? ""
                const isDeleted = proj.state === "PROJECT_STATE_DELETED"
                return (
                  <TableRow key={pid}>
                    <TableCell className="pl-4">
                      <div className="space-y-0.5">
                        {isDeleted ? (
                          <span className="font-medium text-foreground">
                            {proj.displayName || pid}
                          </span>
                        ) : (
                          <Link
                            to="/projects/$projectId"
                            params={{ projectId: pid }}
                            className="font-medium text-foreground underline-offset-4 hover:text-brand hover:underline"
                          >
                            {proj.displayName || pid}
                          </Link>
                        )}
                        {proj.description && (
                          <p className="max-w-md truncate text-[13px] text-muted-foreground">
                            {proj.description}
                          </p>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <CopyableCode value={pid} />
                    </TableCell>
                    <TableCell>
                      {isDeleted ? (
                        <StatusIndicator tone="warning" label="已删除" />
                      ) : (
                        <StatusIndicator tone="success" label="正常" />
                      )}
                    </TableCell>
                    <TableCell className="text-[13px] text-muted-foreground">
                      {formatDateTime(
                        isDeleted ? proj.deleteTime : proj.updateTime
                      )}
                    </TableCell>
                    <TableCell className="pr-4 text-right">
                      {isDeleted ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={isFrozen || restoringId === pid}
                          onClick={() => void handleUndelete(pid, proj.etag)}
                          className="gap-1.5"
                        >
                          <RotateCcw className="size-3.5" />
                          <span>
                            {restoringId === pid ? "恢复中…" : "恢复"}
                          </span>
                        </Button>
                      ) : (
                        <Button asChild variant="outline" size="sm">
                          <Link
                            to="/projects/$projectId"
                            params={{ projectId: pid }}
                          >
                            进入项目
                          </Link>
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}

      <CreateProjectDialog
        orgId={orgId}
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(newProjId) =>
          void navigate({
            to: "/projects/$projectId",
            params: { projectId: newProjId },
          })
        }
      />
    </div>
  )
}
