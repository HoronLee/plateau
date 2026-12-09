import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"
import { buildUpdatePatch } from "@horonlee/plateau-utils/crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectUpdateFields } from "@plateau/api/plateau/resourcemanager/v1/project.crud"

import { createResourceManagerApi } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useOrganizationQuery,
  useProjectQuery,
} from "@/api/queries"
import {
  CopyableCode,
  PageHeader,
  StatusIndicator,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"

export const Route = createFileRoute("/_console/projects/$projectId/settings")({
  component: ProjectSettingsPage,
})

function ProjectSettingsPage() {
  const { projectId } = Route.useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()

  const projectQuery = useProjectQuery(projectId)
  const project = projectQuery.data
  const parentOrgId = project?.parent
    ? OrganizationName.tryParse(project.parent)?.organization
    : undefined
  const orgQuery = useOrganizationQuery(parentOrgId)

  const isFrozen = orgQuery.data?.state === "ORGANIZATION_STATE_FROZEN"

  const [displayName, setDisplayName] = useState("")
  const [description, setDescription] = useState("")
  const [saving, setSaving] = useState(false)

  const [deleteOpen, setDeleteOpen] = useState(false)
  const [confirmProjectId, setConfirmProjectId] = useState("")
  const [deleting, setDeleting] = useState(false)

  useEffect(() => {
    if (!project) return
    setDisplayName(project.displayName ?? "")
    setDescription(project.description ?? "")
  }, [project])

  const handleSave = async (event: FormEvent) => {
    event.preventDefault()
    if (!project?.name) return
    const cleanName = displayName.trim()
    if (!cleanName) {
      toast.error("项目名称不能为空。")
      return
    }
    const patch = buildUpdatePatch(
      ProjectUpdateFields,
      {
        displayName: project.displayName ?? "",
        description: project.description ?? "",
      },
      {
        displayName: cleanName,
        description: description.trim(),
      },
      { clearableFields: ["description"] }
    )
    if (!patch.hasChanges) {
      toast.info("没有需要保存的更改")
      return
    }
    setSaving(true)
    try {
      await createResourceManagerApi().projectService.UpdateProject({
        project: {
          name: project.name,
          etag: project.etag,
          ...patch.body,
        },
        updateMask: patch.updateMask,
      })
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: consoleQueryKeys.project(projectId),
        }),
        parentOrgId
          ? queryClient.invalidateQueries({
              queryKey: consoleQueryKeys.projects(parentOrgId, false),
            })
          : Promise.resolve(),
      ])
      toast.success("已保存项目信息")
    } catch (err) {
      toast.error(resolveConsoleError(err, "保存项目信息失败。").message)
    } finally {
      setSaving(false)
    }
  }

  const handleSoftDelete = async () => {
    if (!project?.name) return
    setDeleting(true)
    try {
      await createResourceManagerApi().projectService.DeleteProject({
        name: project.name,
        etag: project.etag,
      })
      if (parentOrgId) {
        await Promise.all([
          queryClient.invalidateQueries({
            queryKey: consoleQueryKeys.projects(parentOrgId, false),
          }),
          queryClient.invalidateQueries({
            queryKey: consoleQueryKeys.projects(parentOrgId, true),
          }),
        ])
      }
      toast.success(`已删除项目「${project.displayName ?? projectId}」`)
      setDeleteOpen(false)
      if (parentOrgId) {
        await navigate({
          to: "/orgs/$orgId/projects",
          params: { orgId: parentOrgId },
          replace: true,
        })
      } else {
        await navigate({ to: "/", replace: true })
      }
    } catch (err) {
      toast.error(resolveConsoleError(err, "删除项目失败。").message)
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="space-y-8">
      <PageHeader title="项目设置" description="维护你项目的信息" />

      <section className="rounded-lg border border-border bg-card p-6">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-4">
          <div className="space-y-0.5">
            <h2 className="text-[18px] font-semibold tracking-[-0.015em] text-foreground">
              基本信息
            </h2>
            <p className="text-[13px] text-muted-foreground">
              项目 ID 创建后固定不变。
            </p>
          </div>
          <div className="flex items-center gap-2">
            <span className="text-[13px] text-muted-foreground">项目 ID</span>
            <CopyableCode value={projectId} />
            <StatusIndicator tone="success" label="正常" />
          </div>
        </div>

        <form onSubmit={(e) => void handleSave(e)} className="mt-5 space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="proj-settings-name">项目名称</Label>
            <Input
              id="proj-settings-name"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              disabled={isFrozen}
              maxLength={80}
              required
            />
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="proj-settings-desc">描述</Label>
            <Textarea
              id="proj-settings-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              disabled={isFrozen}
              rows={3}
              maxLength={256}
            />
          </div>

          <div className="flex justify-end pt-1">
            <Button type="submit" disabled={isFrozen || saving}>
              {saving ? "保存中…" : "保存更改"}
            </Button>
          </div>
        </form>
      </section>

      <section className="flex flex-col items-start justify-between gap-4 rounded-lg border border-status-danger/40 bg-card p-6 sm:flex-row sm:items-center">
        <div className="space-y-1">
          <h2 className="text-[18px] font-semibold text-foreground">
            删除项目
          </h2>
          <p className="max-w-xl text-[14px] text-muted-foreground">
            删除后，该项目下的服务账号将立即停止签发令牌。你仍可在项目列表的已删除项目中恢复。
          </p>
        </div>
        <Button
          type="button"
          variant="destructive"
          disabled={isFrozen}
          onClick={() => {
            setConfirmProjectId("")
            setDeleteOpen(true)
          }}
          className="shrink-0"
        >
          删除项目
        </Button>
      </section>

      <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>删除项目</DialogTitle>
            <DialogDescription>
              输入项目 ID <code className="font-mono">{projectId}</code>{" "}
              确认删除「{project?.displayName ?? projectId}」。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="confirm-proj-delete">项目 ID</Label>
            <Input
              id="confirm-proj-delete"
              value={confirmProjectId}
              onChange={(e) => setConfirmProjectId(e.target.value)}
              placeholder={projectId}
              className="font-mono text-[13px]"
            />
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setDeleteOpen(false)}
              disabled={deleting}
            >
              取消
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={deleting || confirmProjectId.trim() !== projectId}
              onClick={() => void handleSoftDelete()}
            >
              {deleting ? "删除中…" : "确认删除"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
