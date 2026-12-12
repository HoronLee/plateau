import { useState } from "react"
import { useNavigate } from "@tanstack/react-router"
import { toast } from "sonner"
import type { Service } from "@plateau/api/plateau/cloudrun/v1"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { Button } from "@/components/ui/button"
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { useServiceWriter } from "../api"
import { editMetadata } from "../service-model"
import { IngressChoices } from "./form-fields"

interface DialogProps {
  service: Service
  onClose: () => void
}

export function DeleteServiceDialog({ service, onClose }: DialogProps) {
  const { project, location, service: serviceId } = ServiceName.parse(service.name!)
  const { writable, remove } = useServiceWriter(project)
  const [confirmation, setConfirmation] = useState("")
  const [busy, setBusy] = useState(false)
  const navigate = useNavigate()
  const canDelete = writable && service.etag && confirmation === serviceId && !busy

  async function confirm() {
    if (!canDelete) return
    setBusy(true)
    try {
      await remove(service)
    } catch {
      setBusy(false)
      return
    }
    toast.success("服务已删除。")
    onClose()
    await navigate({ to: "/projects/$projectId/cloudrun", params: { projectId: project }, replace: true })
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent showCloseButton={!busy}>
        <DialogHeader>
          <DialogTitle>删除服务</DialogTitle>
          <DialogDescription>
            将永久删除区域 <strong>{location}</strong> 中的 <strong>{serviceId}</strong> 及其受管密钥。此操作无法撤销。
          </DialogDescription>
        </DialogHeader>
        <form className="grid gap-4" onSubmit={(event) => {
          event.preventDefault()
          void confirm()
        }}>
          <Label htmlFor="delete-service-id">输入服务 ID 确认删除</Label>
          <Input id="delete-service-id" autoComplete="off" value={confirmation}
            onChange={(event) => setConfirmation(event.target.value)} disabled={busy} />
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>取消</Button>
            <Button variant="destructive" disabled={!canDelete}>{busy ? "正在删除…" : "永久删除"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function EditServiceDialog({ service, onClose }: DialogProps) {
  const { project, location, service: serviceId } = ServiceName.parse(service.name!)
  const { writable, update } = useServiceWriter(project)
  const [busy, setBusy] = useState(false)
  const [displayName, setDisplayName] = useState(service.displayName ?? "")
  const [description, setDescription] = useState(service.description ?? "")
  const [ingress, setIngress] = useState(service.ingress)
  const request = editMetadata(service, { displayName, description, ingress })
  const canSave = writable && service.etag && request && !busy

  async function save() {
    if (!canSave || !request) return
    setBusy(true)
    try {
      await update(request)
      toast.success("服务设置已更新。")
      onClose()
    } catch {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent showCloseButton={!busy} className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>编辑服务设置</DialogTitle>
          <DialogDescription>{serviceId} · {location}</DialogDescription>
        </DialogHeader>
        <form className="grid min-w-0 gap-4" onSubmit={(event) => {
          event.preventDefault()
          void save()
        }}>
          <fieldset className="grid min-w-0 gap-4" disabled={busy || !writable}>
            <div className="grid gap-2">
              <Label htmlFor="service-display-name">显示名称</Label>
              <Input id="service-display-name" value={displayName} maxLength={64}
                onChange={(event) => setDisplayName(event.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="service-description">描述</Label>
              <Textarea id="service-description" value={description} maxLength={512}
                onChange={(event) => setDescription(event.target.value)} />
            </div>
            <IngressChoices value={ingress} onChange={setIngress} />
          </fieldset>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>取消</Button>
            <Button disabled={!canSave}>{busy ? "正在保存…" : "保存"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
