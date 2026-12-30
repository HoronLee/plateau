import { useEffect, useMemo, useRef, useState } from "react"
import { toast } from "sonner"
import type { Env } from "@plateau/api/plateau/devops/v1"
import { EnvUpdateFields } from "@plateau/api/plateau/devops/v1/env.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { buildUpdatePatch } from "@servora/proto-utils/crud"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { FormField, FormSelect } from "@/features/cloudrun/components/form-fields"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useDevOpsLocations, useDevOpsWriter } from "@/features/devops/api"
import { devopsResourceIdPattern, extractEnvId } from "@/features/devops/model"

export function EnvFormDialog({
  projectId,
  open,
  onOpenChange,
  onCreated,
  editing,
}: {
  projectId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated?: (created: Env) => void
  editing?: Env
}) {
  const writer = useDevOpsWriter(projectId)
  const locations = useDevOpsLocations(projectId)
  const isEdit = Boolean(editing)

  const [envId, setEnvId] = useState("")
  const [displayName, setDisplayName] = useState("")
  const [location, setLocation] = useState("")
  const [attempted, setAttempted] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  const initializedKeyRef = useRef<string | null>(null)

  const locationOptions = useMemo(
    () =>
      (locations.data ?? []).map(({ locationId, displayName: label }) => ({
        value: locationId,
        label: label && label !== locationId ? `${label} (${locationId})` : locationId,
      })),
    [locations.data]
  )
  const defaultLocation = locationOptions[0]?.value ?? ""

  useEffect(() => {
    if (!open) {
      initializedKeyRef.current = null
      return
    }
    const key = editing?.name ?? "__create__"
    if (initializedKeyRef.current === key) return
    initializedKeyRef.current = key

    setEnvId(editing ? extractEnvId(editing.name) : "")
    setDisplayName(editing?.displayName ?? "")
    setLocation(editing?.location ?? "")
    setAttempted(false)
  }, [open, editing])

  const effectiveLocation = location || defaultLocation
  const idError =
    attempted && !isEdit && !devopsResourceIdPattern.test(envId.trim())
      ? "限 1 至 40 位小写字母、数字和连字符，以字母开头，不能以连字符结尾。"
      : undefined
  const locationError =
    attempted && !isEdit && !effectiveLocation
      ? "请选择可用地域。"
      : undefined
  const disabled = submitting || !writer.writable || (!isEdit && (!locations.isSuccess || !defaultLocation))

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (disabled) return
    const cleanId = envId.trim()
    if (!isEdit && (!devopsResourceIdPattern.test(cleanId) || !effectiveLocation)) {
      setAttempted(true)
      return
    }

    setSubmitting(true)
    try {
      if (editing) {
        const fields = { displayName: displayName.trim() || undefined }
        const { body, updateMask, hasChanges } = buildUpdatePatch(EnvUpdateFields, editing, fields)
        if (hasChanges) {
          await writer.updateEnv({
            env: { name: editing.name, etag: editing.etag, ...body },
            updateMask,
          })
          toast.success("已更新环境")
        }
        onOpenChange(false)
      } else {
        const created = await writer.createEnv({
          parent: ProjectName.format({ project: projectId }),
          envId: cleanId,
          env: {
            displayName: displayName.trim() || undefined,
            location: effectiveLocation,
          },
        })
        toast.success("已创建环境")
        onCreated?.(created)
        onOpenChange(false)
      }
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{isEdit ? "编辑环境" : "新建环境"}</DialogTitle>
          <DialogDescription>
            {isEdit
              ? "环境 ID 和地域创建后不可修改。"
              : "为项目创建独立的部署环境，同一环境内的应用共享目标命名空间。"}
          </DialogDescription>
        </DialogHeader>
        {!isEdit && locations.isError && (
          <RequestError error={locations.error} retry={locations.refetch} />
        )}
        <form noValidate autoComplete="off" onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          <FormField
            id="env-id"
            label="环境 ID"
            required
            disabled={isEdit || submitting}
            maxLength={40}
            placeholder="例如 dev、test、prod"
            className="font-mono"
            spellCheck={false}
            value={envId}
            error={idError}
            onChange={(value) => setEnvId(value.toLowerCase())}
          />
          <FormField
            id="env-display-name"
            label="显示名称"
            disabled={submitting}
            maxLength={64}
            placeholder="选填，例如 开发环境"
            value={displayName}
            onChange={setDisplayName}
          />
          <FormSelect
            id="env-location"
            label="地域"
            value={isEdit ? editing?.location ?? "" : effectiveLocation}
            options={
              isEdit && editing?.location && !locationOptions.some((opt) => opt.value === editing.location)
                ? [{ value: editing.location, label: editing.location }, ...locationOptions]
                : locationOptions
            }
            disabled={isEdit || submitting || !defaultLocation}
            error={locationError}
            onChange={setLocation}
          />
          {!isEdit && locations.isSuccess && !defaultLocation && (
            <p className="text-[13px] text-muted-foreground">当前没有启用 DevOps 的可用地域。</p>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={submitting} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={disabled}>
              {submitting ? "正在提交…" : isEdit ? "保存" : "创建环境"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function DeleteEnvDialog({
  projectId,
  env,
  open,
  onOpenChange,
}: {
  projectId: string
  env?: Env
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const writer = useDevOpsWriter(projectId)
  const [submitting, setSubmitting] = useState(false)

  const id = extractEnvId(env?.name)
  const refs = env?.referencedBy ?? []
  const inUse = refs.length > 0

  async function handleDelete() {
    if (!env?.name || inUse || submitting || !writer.writable) return
    setSubmitting(true)
    try {
      await writer.deleteEnv({ name: env.name, etag: env.etag })
      toast.success("已删除环境")
      onOpenChange(false)
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>删除环境</DialogTitle>
          <DialogDescription>
            {inUse
              ? `环境「${env?.displayName || id}」仍被以下应用引用，请先在应用设置中解除关联。`
              : `确定删除环境「${env?.displayName || id}」？`}
          </DialogDescription>
        </DialogHeader>
        {inUse ? (
          <div className="flex flex-wrap gap-1.5 rounded-md border border-border bg-muted/40 p-3">
            {refs.map((appId) => (
              <span key={appId} className="rounded bg-background px-2 py-0.5 font-mono text-xs border border-border">
                {appId}
              </span>
            ))}
          </div>
        ) : (
          <p className="rounded-md bg-status-warning/10 px-3 py-2 text-[13px] text-status-warning wrap-anywhere">
            删除环境会一并清理目标命名空间{env?.targetNamespace && <code className="mx-1 font-mono">{env.targetNamespace}</code>}内的资源。
          </p>
        )}
        <DialogFooter>
          <Button type="button" variant="outline" disabled={submitting} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={inUse || submitting || !writer.writable}
            onClick={() => void handleDelete()}
          >
            {submitting ? "正在删除…" : "删除环境"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
