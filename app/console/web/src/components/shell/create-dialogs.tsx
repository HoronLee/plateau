import { useQueryClient } from "@tanstack/react-query"
import { useState, type FormEvent } from "react"
import { toast } from "sonner"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"

import { createResourceManagerApi } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import { consoleQueryKeys } from "@/api/queries"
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

export function CreateOrganizationDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated?: (orgId: string) => void
}) {
  const queryClient = useQueryClient()
  const [displayName, setDisplayName] = useState("")
  const [orgIdInput, setOrgIdInput] = useState("")
  const [description, setDescription] = useState("")
  const [errorMsg, setErrorMsg] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  const resetForm = () => {
    setDisplayName("")
    setOrgIdInput("")
    setDescription("")
    setErrorMsg(null)
  }

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const cleanName = displayName.trim()
    if (!cleanName) {
      setErrorMsg("请输入组织名称。")
      return
    }
    const cleanId = orgIdInput.trim().toLowerCase()
    setSubmitting(true)
    setErrorMsg(null)
    try {
      const created =
        await createResourceManagerApi().organizationService.CreateOrganization({
          organizationId: cleanId || undefined,
          organization: {
            displayName: cleanName,
            slug: cleanId || undefined,
            description: description.trim() || undefined,
          },
        })
      await queryClient.invalidateQueries({ queryKey: ["organizations"] })
      const newOrgId =
        created.organizationId ||
        (created.name
          ? OrganizationName.tryParse(created.name)?.organization
          : undefined) ||
        ""
      toast.success(`已创建组织「${created.displayName ?? cleanName}」`)
      resetForm()
      onOpenChange(false)
      if (newOrgId && onCreated) {
        onCreated(newOrgId)
      }
    } catch (err) {
      const feedback = resolveConsoleError(err, "创建组织失败。")
      setErrorMsg(feedback.message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) resetForm()
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>创建团队组织</DialogTitle>
          <DialogDescription>
            创建团队组织以邀请成员协同管理项目。
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="create-org-name">组织名称</Label>
            <Input
              id="create-org-name"
              placeholder="例如：Acme Cloud"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              maxLength={80}
              required
              autoFocus
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="create-org-id">组织 ID</Label>
            <Input
              id="create-org-id"
              placeholder="例如：acme-cloud，留空自动分配"
              value={orgIdInput}
              onChange={(e) => setOrgIdInput(e.target.value.toLowerCase())}
              className="font-mono text-[13px]"
              maxLength={63}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="create-org-desc">描述</Label>
            <Textarea
              id="create-org-desc"
              placeholder="选填，简要说明组织用途"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              rows={3}
              maxLength={256}
            />
          </div>
          {errorMsg && (
            <p
              role="alert"
              className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
            >
              {errorMsg}
            </p>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={submitting}
            >
              取消
            </Button>
            <Button type="submit" disabled={submitting}>
              {submitting ? "创建中…" : "创建组织"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function CreateProjectDialog({
  orgId,
  open,
  onOpenChange,
  onCreated,
}: {
  orgId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated?: (projectId: string) => void
}) {
  const queryClient = useQueryClient()
  const [displayName, setDisplayName] = useState("")
  const [projectIdInput, setProjectIdInput] = useState("")
  const [description, setDescription] = useState("")
  const [errorMsg, setErrorMsg] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)

  const resetForm = () => {
    setDisplayName("")
    setProjectIdInput("")
    setDescription("")
    setErrorMsg(null)
  }

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const cleanName = displayName.trim()
    if (!cleanName) {
      setErrorMsg("请输入项目名称。")
      return
    }
    const cleanId = projectIdInput.trim().toLowerCase()
    setSubmitting(true)
    setErrorMsg(null)
    try {
      const created =
        await createResourceManagerApi().projectService.CreateProject({
          parent: OrganizationName.format({ organization: orgId }),
          projectId: cleanId || undefined,
          project: {
            displayName: cleanName,
            slug: cleanId || undefined,
            description: description.trim() || undefined,
          },
        })
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.projects(orgId, false),
      })
      const newProjectId =
        created.projectId ||
        (created.name
          ? ProjectName.tryParse(created.name)?.project
          : undefined) ||
        ""
      toast.success(`已创建项目「${created.displayName ?? cleanName}」`)
      resetForm()
      onOpenChange(false)
      if (newProjectId && onCreated) {
        onCreated(newProjectId)
      }
    } catch (err) {
      const feedback = resolveConsoleError(err, "创建项目失败。")
      setErrorMsg(feedback.message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) resetForm()
        onOpenChange(next)
      }}
    >
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>创建项目</DialogTitle>
          <DialogDescription>
            创建项目以聚合和管理你的各类云服务。
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="create-proj-name">项目名称</Label>
            <Input
              id="create-proj-name"
              placeholder="例如：Production API"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              maxLength={80}
              required
              autoFocus
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="create-proj-id">项目 ID</Label>
            <Input
              id="create-proj-id"
              placeholder="例如：prod-api，留空自动分配"
              value={projectIdInput}
              onChange={(e) => setProjectIdInput(e.target.value.toLowerCase())}
              className="font-mono text-[13px]"
              maxLength={63}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="create-proj-desc">描述</Label>
            <Textarea
              id="create-proj-desc"
              placeholder="选填，简要说明项目用途"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              rows={3}
              maxLength={256}
            />
          </div>
          {errorMsg && (
            <p
              role="alert"
              className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
            >
              {errorMsg}
            </p>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={submitting}
            >
              取消
            </Button>
            <Button type="submit" disabled={submitting}>
              {submitting ? "创建中…" : "创建项目"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
