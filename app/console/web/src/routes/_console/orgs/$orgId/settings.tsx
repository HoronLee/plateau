import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { RotateCcw } from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"
import { buildUpdatePatch } from "@horonlee/plateau-utils/crud"
import {
  OrganizationName,
  OrganizationUpdateFields,
} from "@plateau/api/plateau/resourcemanager/v1/organization.crud"

import { createResourceManagerApi } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useOrganizationQuery,
  useOrganizationsQuery,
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { Textarea } from "@/components/ui/textarea"
import { formatDateTime } from "@/lib/resource-names"

export const Route = createFileRoute("/_console/orgs/$orgId/settings")({
  component: OrganizationSettingsPage,
})

function OrganizationSettingsPage() {
  const { orgId } = Route.useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()

  const orgQuery = useOrganizationQuery(orgId)
  const allOrgsWithDeletedQuery = useOrganizationsQuery(true)

  const org = orgQuery.data
  const isPersonal = org?.kind === "ORGANIZATION_KIND_PERSONAL"
  const isFrozen = org?.state === "ORGANIZATION_STATE_FROZEN"

  const [displayName, setDisplayName] = useState("")
  const [description, setDescription] = useState("")
  const [saving, setSaving] = useState(false)

  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)
  const [confirmText, setConfirmText] = useState("")
  const [deleting, setDeleting] = useState(false)
  const [restoringOrgId, setRestoringOrgId] = useState<string | null>(null)

  useEffect(() => {
    if (!org) return
    setDisplayName(org.displayName ?? "")
    setDescription(org.description ?? "")
  }, [org])

  const deletedOrgs = (allOrgsWithDeletedQuery.data ?? []).filter(
    (item) => item.state === "ORGANIZATION_STATE_DELETED"
  )

  const handleSave = async (event: FormEvent) => {
    event.preventDefault()
    if (!org?.name) return
    const cleanName = displayName.trim()
    if (!cleanName) {
      toast.error("组织名称不能为空。")
      return
    }
    const patch = buildUpdatePatch(
      OrganizationUpdateFields,
      {
        displayName: org.displayName ?? "",
        description: org.description ?? "",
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
      await createResourceManagerApi().organizationService.UpdateOrganization({
        organization: {
          name: org.name,
          etag: org.etag,
          ...patch.body,
        },
        updateMask: patch.updateMask,
      })
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: consoleQueryKeys.organization(orgId),
        }),
        queryClient.invalidateQueries({ queryKey: ["organizations"] }),
      ])
      toast.success("已保存组织信息")
    } catch (err) {
      toast.error(resolveConsoleError(err, "保存组织信息失败。").message)
    } finally {
      setSaving(false)
    }
  }

  const handleSoftDelete = async () => {
    if (!org?.name) return
    setDeleting(true)
    try {
      await createResourceManagerApi().organizationService.DeleteOrganization({
        name: org.name,
        etag: org.etag,
      })
      await queryClient.invalidateQueries({ queryKey: ["organizations"] })
      toast.success(`已删除组织「${org.displayName ?? orgId}」`)
      setDeleteDialogOpen(false)
      await navigate({ to: "/", replace: true })
    } catch (err) {
      toast.error(resolveConsoleError(err, "删除组织失败。").message)
    } finally {
      setDeleting(false)
    }
  }

  const handleRestoreOrg = async (targetOrgId: string, etag?: string) => {
    setRestoringOrgId(targetOrgId)
    try {
      const restored =
        await createResourceManagerApi().organizationService.UndeleteOrganization(
          {
            name: OrganizationName.format({ organization: targetOrgId }),
            etag,
          }
        )
      await queryClient.invalidateQueries({ queryKey: ["organizations"] })
      const nextId =
        restored.organizationId ||
        (restored.name
          ? OrganizationName.tryParse(restored.name)?.organization
          : undefined)
      toast.success(`已恢复组织「${restored.displayName ?? targetOrgId}」`)
      if (nextId) {
        await navigate({
          to: "/orgs/$orgId/projects",
          params: { orgId: nextId },
        })
      }
    } catch (err) {
      toast.error(resolveConsoleError(err, "恢复组织失败。").message)
    } finally {
      setRestoringOrgId(null)
    }
  }

  return (
    <div className="space-y-8">
      <PageHeader title="组织设置" description="维护你组织的信息" />

      <section className="rounded-lg border border-border bg-card p-6">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-4">
          <div className="space-y-0.5">
            <h2 className="text-[18px] font-semibold tracking-[-0.015em] text-foreground">
              基本信息
            </h2>
            <p className="text-[13px] text-muted-foreground">
              类型：{isPersonal ? "个人空间" : "团队组织"}
            </p>
          </div>
          <div className="flex items-center gap-2">
            <span className="text-[13px] text-muted-foreground">组织 ID</span>
            <CopyableCode value={orgId} />
            {isFrozen ? (
              <StatusIndicator tone="warning" label="已冻结" />
            ) : (
              <StatusIndicator tone="success" label="正常" />
            )}
          </div>
        </div>

        <form onSubmit={(e) => void handleSave(e)} className="mt-5 space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="org-settings-name">组织名称</Label>
            <Input
              id="org-settings-name"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              disabled={isFrozen || isPersonal}
              maxLength={80}
              required
            />
            {isPersonal && (
              <p className="text-[13px] text-muted-foreground">
                个人空间信息固定，不支持修改或删除。
              </p>
            )}
          </div>

          <div className="space-y-1.5">
            <Label htmlFor="org-settings-desc">描述</Label>
            <Textarea
              id="org-settings-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              disabled={isFrozen || isPersonal}
              rows={3}
              maxLength={256}
            />
          </div>

          {!isPersonal && (
            <div className="flex justify-end pt-1">
              <Button type="submit" disabled={isFrozen || saving}>
                {saving ? "保存中…" : "保存更改"}
              </Button>
            </div>
          )}
        </form>
      </section>

      {deletedOrgs.length > 0 && (
        <section className="space-y-3">
          <div className="space-y-0.5">
            <h2 className="text-[18px] font-semibold tracking-[-0.015em] text-foreground">
              已删除的组织
            </h2>
            <p className="text-[14px] text-muted-foreground">
              你名下已删除的团队组织可在此恢复。
            </p>
          </div>
          <div className="overflow-hidden rounded-lg border border-border bg-card">
            <Table>
              <TableHeader className="bg-muted/70">
                <TableRow>
                  <TableHead className="pl-4">组织名称</TableHead>
                  <TableHead>组织 ID</TableHead>
                  <TableHead>删除时间</TableHead>
                  <TableHead className="pr-4 text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {deletedOrgs.map((item) => {
                  const oid = item.organizationId ?? ""
                  return (
                    <TableRow key={oid}>
                      <TableCell className="pl-4 font-medium text-foreground">
                        {item.displayName || oid}
                      </TableCell>
                      <TableCell>
                        <CopyableCode value={oid} />
                      </TableCell>
                      <TableCell className="text-[13px] text-muted-foreground">
                        {formatDateTime(item.deleteTime)}
                      </TableCell>
                      <TableCell className="pr-4 text-right">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={restoringOrgId === oid}
                          onClick={() => void handleRestoreOrg(oid, item.etag)}
                          className="gap-1.5"
                        >
                          <RotateCcw className="size-3.5" />
                          <span>
                            {restoringOrgId === oid ? "恢复中…" : "恢复"}
                          </span>
                        </Button>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        </section>
      )}

      {!isPersonal && (
        <section className="flex flex-col items-start justify-between gap-4 rounded-lg border border-status-danger/40 bg-card p-6 sm:flex-row sm:items-center">
          <div className="space-y-1">
            <h2 className="text-[18px] font-semibold text-foreground">
              删除组织
            </h2>
            <p className="max-w-xl text-[14px] text-muted-foreground">
              删除前请先删除该组织下的全部项目。删除后可在任意组织的设置页中恢复。
            </p>
          </div>
          <Button
            type="button"
            variant="destructive"
            disabled={isFrozen}
            onClick={() => {
              setConfirmText("")
              setDeleteDialogOpen(true)
            }}
            className="shrink-0"
          >
            删除组织
          </Button>
        </section>
      )}

      <Dialog open={deleteDialogOpen} onOpenChange={setDeleteDialogOpen}>
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>删除组织</DialogTitle>
            <DialogDescription>
              输入组织 ID <code className="font-mono">{orgId}</code> 确认删除「
              {org?.displayName ?? orgId}」。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="confirm-delete-org">组织 ID</Label>
            <Input
              id="confirm-delete-org"
              value={confirmText}
              onChange={(e) => setConfirmText(e.target.value)}
              placeholder={orgId}
              className="font-mono text-[13px]"
            />
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setDeleteDialogOpen(false)}
              disabled={deleting}
            >
              取消
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={deleting || confirmText.trim() !== orgId}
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
