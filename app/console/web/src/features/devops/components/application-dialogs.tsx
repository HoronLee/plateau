import { useState } from "react"
import { toast } from "sonner"
import type { Application } from "@plateau/api/plateau/devops/v1"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { useDevOpsWriter } from "@/features/devops/api"
import { extractApplicationId } from "@/features/devops/model"

export function DeleteApplicationDialog({
  projectId,
  application,
  open,
  onOpenChange,
  onDeleted,
}: {
  projectId: string
  application: Application
  open: boolean
  onOpenChange: (open: boolean) => void
  onDeleted?: () => void
}) {
  const writer = useDevOpsWriter(projectId)
  const [cascade, setCascade] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  const hasDelivery = Boolean(application.delivery?.targets?.length)
  const disabled = submitting || !writer.writable || !application.name || !application.etag

  async function handleDelete() {
    if (disabled) return
    setSubmitting(true)
    try {
      await writer.deleteApplication({
        name: application.name,
        etag: application.etag,
        cascadeDeleteWorkloads: hasDelivery ? cascade : false,
      })
      toast.success("已删除应用")
      onOpenChange(false)
      onDeleted?.()
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!submitting) onOpenChange(next) }}>
      <DialogContent showCloseButton={!submitting} className="grid-cols-[minmax(0,1fr)] sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>删除应用</DialogTitle>
          <DialogDescription>
            删除应用不会影响远端代码仓库或共享的仓库连接。
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3 text-[13px]">
          <div className="rounded-md border border-border bg-muted/40 p-3">
            {application.displayName && <p className="font-medium break-all">{application.displayName}</p>}
            <p className="break-all font-mono">{extractApplicationId(application.name)}</p>
          </div>
          {hasDelivery && (
            <div className="space-y-2">
              <label className="flex items-start gap-2.5">
                <Checkbox
                  checked={cascade}
                  disabled={disabled}
                  onCheckedChange={(checked) => setCascade(checked === true)}
                  className="mt-0.5"
                />
                <span className="font-medium">同时删除已部署的资源</span>
              </label>
              <p className={cascade ? "pl-6 text-status-danger" : "pl-6 text-muted-foreground"}>
                {cascade
                  ? "将删除所有环境中由该应用部署的资源，无法撤销。"
                  : "默认仅解除部署关联，保留已部署的资源。"}
              </p>
            </div>
          )}
        </div>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={submitting}
          >
            取消
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={disabled}
            onClick={() => void handleDelete()}
          >
            {submitting ? "正在删除…" : "删除"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
