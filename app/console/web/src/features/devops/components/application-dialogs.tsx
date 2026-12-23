import { Link } from "@tanstack/react-router"
import { Plus, Trash2 } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { toast } from "sonner"
import type { Application, DeliveryTarget, RepoConnection } from "@plateau/api/plateau/devops/v1"
import { ApplicationUpdateFields } from "@plateau/api/plateau/devops/v1/application.crud"
import type { Location } from "@plateau/api/plateau/location/v1"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"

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
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { useDevOpsWriter } from "@/features/devops/api"
import {
  devopsResourceIdPattern,
  extractApplicationId,
  extractRepoConnectionId,
} from "@/features/devops/model"

interface TargetDraft {
  environment: string
  location: string
  connectionRef: string
  targetRevision: string
  path: string
  autoSync: boolean
}

function defaultTargetDraft(defaultConn: string, defaultLoc: string): TargetDraft {
  return {
    environment: "dev",
    location: defaultLoc,
    connectionRef: defaultConn,
    targetRevision: "HEAD",
    path: "",
    autoSync: true,
  }
}

function formatConnectionOption(rc: RepoConnection): string {
  const id = extractRepoConnectionId(rc.name)
  return rc.displayName && rc.displayName !== id ? `${rc.displayName} · ${id}` : id
}

export function ApplicationFormDialog({
  projectId,
  open,
  onOpenChange,
  editing,
  repoConnections,
  locations,
}: {
  projectId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  editing?: Application
  repoConnections: readonly RepoConnection[]
  locations: readonly Location[]
}) {
  const writer = useDevOpsWriter(projectId)
  const isEdit = Boolean(editing)

  const defaultConnId = repoConnections[0] ? extractRepoConnectionId(repoConnections[0].name) : ""
  const defaultLocId = locations[0]?.locationId || "local"

  const [appId, setAppId] = useState("")
  const [displayName, setDisplayName] = useState("")
  const [enableCI, setEnableCI] = useState(true)
  const [sourceConnRef, setSourceConnRef] = useState("")
  const [contextDir, setContextDir] = useState("")
  const [artifactRepo, setArtifactRepo] = useState("")
  const [enableCD, setEnableCD] = useState(false)
  const [targets, setTargets] = useState<TargetDraft[]>([])
  const [submitting, setSubmitting] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  const initializedKeyRef = useRef<string | null>(null)

  useEffect(() => {
    if (!open) {
      initializedKeyRef.current = null
      return
    }
    const key = editing?.name ?? "__create__"
    if (initializedKeyRef.current === key) return
    initializedKeyRef.current = key

    setFormError(null)
    if (editing) {
      setAppId(extractApplicationId(editing.name))
      setDisplayName(editing.displayName ?? "")
      const hasSource = Boolean(editing.source?.connectionRef)
      setEnableCI(hasSource)
      setSourceConnRef(editing.source?.connectionRef ?? defaultConnId)
      setContextDir(editing.source?.contextDir ?? "")
      setArtifactRepo(editing.artifact?.repository ?? "")

      const existingTargets = editing.delivery?.targets ?? []
      setEnableCD(existingTargets.length > 0)
      setTargets(
        existingTargets.length > 0
          ? existingTargets.map((t) => ({
              environment: t.environment ?? "",
              location: t.location || defaultLocId,
              connectionRef: t.connectionRef ?? defaultConnId,
              targetRevision: t.targetRevision || "HEAD",
              path: t.path ?? "",
              autoSync: t.autoSync ?? true,
            }))
          : [defaultTargetDraft(defaultConnId, defaultLocId)]
      )
    } else {
      setAppId("")
      setDisplayName("")
      setEnableCI(true)
      setSourceConnRef(defaultConnId)
      setContextDir("")
      setArtifactRepo("")
      setEnableCD(false)
      setTargets([defaultTargetDraft(defaultConnId, defaultLocId)])
    }
  }, [open, editing, defaultConnId, defaultLocId])

  function updateTarget(index: number, patch: Partial<TargetDraft>) {
    setTargets((prev) => prev.map((item, idx) => (idx === index ? { ...item, ...patch } : item)))
  }

  function addTarget() {
    setTargets((prev) => [
      ...prev,
      {
        environment: prev.length === 1 ? "prod" : `env-${prev.length + 1}`,
        location: defaultLocId,
        connectionRef: defaultConnId,
        targetRevision: "HEAD",
        path: "",
        autoSync: true,
      },
    ])
  }

  function removeTarget(index: number) {
    setTargets((prev) => prev.filter((_, idx) => idx !== index))
  }

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault()
    setFormError(null)

    if (!isEdit) {
      if (!devopsResourceIdPattern.test(appId.trim())) {
        setFormError("应用 ID 需以小写字母开头，仅含小写字母、数字和连字符，不超过 40 个字符。")
        return
      }
    }
    if (!enableCI && !enableCD) {
      setFormError("请至少开启持续集成或持续部署。")
      return
    }
    if (enableCI && !sourceConnRef) {
      setFormError("请选择代码仓库。")
      return
    }

    let deliveryTargets: DeliveryTarget[] | undefined
    if (enableCD) {
      if (targets.length === 0) {
        setFormError("请至少添加一个部署环境。")
        return
      }
      const envSet = new Set<string>()
      deliveryTargets = []
      for (const target of targets) {
        const env = target.environment.trim()
        if (!devopsResourceIdPattern.test(env)) {
          setFormError(`环境名称「${env || "空"}」需以小写字母开头，仅含小写字母、数字和连字符。`)
          return
        }
        if (envSet.has(env)) {
          setFormError(`环境名称「${env}」重复。`)
          return
        }
        envSet.add(env)
        if (!target.connectionRef) {
          setFormError(`请为环境「${env}」选择部署仓库。`)
          return
        }
        if (!target.path.trim()) {
          setFormError(`请填写环境「${env}」的清单目录。`)
          return
        }
        deliveryTargets.push({
          environment: env,
          location: target.location || defaultLocId,
          connectionRef: target.connectionRef,
          targetRevision: target.targetRevision.trim() || "HEAD",
          path: target.path.trim(),
          autoSync: target.autoSync,
        })
      }
    }

    const payload: Application = {
      name: editing?.name,
      etag: editing?.etag,
      displayName: displayName.trim() || undefined,
      source: enableCI
        ? {
            connectionRef: sourceConnRef,
            contextDir: contextDir.trim() || undefined,
          }
        : undefined,
      artifact: artifactRepo.trim() ? { repository: artifactRepo.trim() } : undefined,
      delivery: enableCD && deliveryTargets ? { targets: deliveryTargets } : undefined,
    }

    setSubmitting(true)
    try {
      if (!editing) {
        await writer.createApplication({
          parent: ProjectName.format({ project: projectId }),
          applicationId: appId.trim(),
          application: payload,
        })
        toast.success("已创建应用")
      } else {
        const maskPaths = [
          ApplicationUpdateFields.displayName,
          ApplicationUpdateFields.source,
          ApplicationUpdateFields.artifact,
          ApplicationUpdateFields.delivery,
        ]
        await writer.updateApplication({
          application: {
            ...payload,
            displayName: displayName.trim(),
          },
          updateMask: maskPaths.join(","),
        })
        toast.success("已更新应用")
      }
      onOpenChange(false)
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  const noRepoConnections = repoConnections.length === 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[88dvh] overflow-y-auto sm:max-w-[640px]">
        <DialogHeader>
          <DialogTitle>{isEdit ? "编辑应用" : "新建应用"}</DialogTitle>
          <DialogDescription>
            {isEdit ? extractApplicationId(editing?.name) : "按需开启持续集成或持续部署。"}
          </DialogDescription>
        </DialogHeader>

        {noRepoConnections ? (
          <div className="space-y-4 py-2 text-[13px]">
            <div className="rounded-md border border-border bg-muted/40 p-4 text-muted-foreground">
              请先添加仓库连接，再创建应用。
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                关闭
              </Button>
              <Button asChild onClick={() => onOpenChange(false)}>
                <Link to="/projects/$projectId/devops/repositories" params={{ projectId }}>
                  前往仓库连接
                </Link>
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
            <div className="grid gap-4 sm:grid-cols-2">
              {!isEdit && (
                <div className="space-y-1.5">
                  <Label htmlFor="app-id">应用 ID</Label>
                  <Input
                    id="app-id"
                    value={appId}
                    onChange={(e) => setAppId(e.target.value)}
                    placeholder="例如 hello-app"
                    required
                  />
                </div>
              )}
              <div className={isEdit ? "space-y-1.5 sm:col-span-2" : "space-y-1.5"}>
                <Label htmlFor="app-display-name">显示名称</Label>
                <Input
                  id="app-display-name"
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  placeholder="选填"
                  maxLength={64}
                />
              </div>
            </div>

            {/* CI Section */}
            <section className="space-y-3 rounded-md border border-border p-4">
              <div className="flex items-center justify-between gap-4">
                <h3 className="text-[14px] font-medium text-foreground">持续集成</h3>
                <Switch checked={enableCI} onCheckedChange={setEnableCI} aria-label="开启持续集成" />
              </div>

              {enableCI && (
                <div className="space-y-3 border-t border-border pt-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label>代码仓库</Label>
                      <Select value={sourceConnRef} onValueChange={setSourceConnRef}>
                        <SelectTrigger className="w-full">
                          <SelectValue placeholder="选择仓库连接" />
                        </SelectTrigger>
                        <SelectContent>
                          {repoConnections.map((rc) => {
                            const id = extractRepoConnectionId(rc.name)
                            return (
                              <SelectItem key={id} value={id}>
                                {formatConnectionOption(rc)}
                              </SelectItem>
                            )
                          })}
                        </SelectContent>
                      </Select>
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="app-context-dir">构建目录</Label>
                      <Input
                        id="app-context-dir"
                        value={contextDir}
                        onChange={(e) => setContextDir(e.target.value)}
                        placeholder="选填，默认根目录"
                      />
                    </div>
                  </div>

                  <div className="space-y-1.5">
                    <Label htmlFor="app-artifact-repo">镜像仓库路径</Label>
                    <Input
                      id="app-artifact-repo"
                      value={artifactRepo}
                      onChange={(e) => setArtifactRepo(e.target.value)}
                      placeholder="选填，留空使用默认路径"
                    />
                  </div>
                </div>
              )}
            </section>

            {/* CD Section */}
            <section className="space-y-3 rounded-md border border-border p-4">
              <div className="flex items-center justify-between gap-4">
                <h3 className="text-[14px] font-medium text-foreground">持续部署</h3>
                <Switch checked={enableCD} onCheckedChange={setEnableCD} aria-label="开启持续部署" />
              </div>

              {enableCD && (
                <div className="space-y-3 border-t border-border pt-3">
                  {targets.map((target, idx) => (
                    <div
                      key={idx}
                      className="space-y-3 rounded-md border border-border bg-muted/30 p-3"
                    >
                      <div className="flex items-center justify-between">
                        <span className="text-[13px] font-medium text-foreground">
                          环境 #{idx + 1}
                        </span>
                        {targets.length > 1 && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={() => removeTarget(idx)}
                            className="h-7 gap-1 px-2 text-muted-foreground hover:text-status-danger"
                          >
                            <Trash2 className="size-3.5" />
                            <span>移除</span>
                          </Button>
                        )}
                      </div>

                      <div className="grid gap-3 sm:grid-cols-3">
                        <div className="space-y-1">
                          <Label>环境名称</Label>
                          <Input
                            value={target.environment}
                            onChange={(e) => updateTarget(idx, { environment: e.target.value })}
                            placeholder="例如 prod"
                            required
                          />
                        </div>
                        <div className="space-y-1">
                          <Label>区域</Label>
                          <Select
                            value={target.location}
                            onValueChange={(value) => updateTarget(idx, { location: value })}
                          >
                            <SelectTrigger className="w-full">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {(locations.length > 0
                                ? locations
                                : [{ locationId: "local", displayName: "local" }]
                              ).map((loc) => (
                                <SelectItem
                                  key={loc.locationId ?? "local"}
                                  value={loc.locationId ?? "local"}
                                >
                                  {loc.displayName || loc.locationId}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        <div className="space-y-1">
                          <Label>分支或标签</Label>
                          <Input
                            value={target.targetRevision}
                            onChange={(e) => updateTarget(idx, { targetRevision: e.target.value })}
                            placeholder="HEAD"
                          />
                        </div>
                      </div>

                      <div className="grid gap-3 sm:grid-cols-2">
                        <div className="space-y-1">
                          <Label>部署仓库</Label>
                          <Select
                            value={target.connectionRef}
                            onValueChange={(value) => updateTarget(idx, { connectionRef: value })}
                          >
                            <SelectTrigger className="w-full">
                              <SelectValue placeholder="选择仓库连接" />
                            </SelectTrigger>
                            <SelectContent>
                              {repoConnections.map((rc) => {
                                const id = extractRepoConnectionId(rc.name)
                                return (
                                  <SelectItem key={id} value={id}>
                                    {formatConnectionOption(rc)}
                                  </SelectItem>
                                )
                              })}
                            </SelectContent>
                          </Select>
                        </div>
                        <div className="space-y-1">
                          <Label>清单目录</Label>
                          <Input
                            value={target.path}
                            onChange={(e) => updateTarget(idx, { path: e.target.value })}
                            placeholder="例如 deploy"
                            required
                          />
                        </div>
                      </div>

                      <div className="flex items-center justify-between pt-1">
                        <span className="text-[12px] text-muted-foreground">
                          自动同步代码仓库变更
                        </span>
                        <Switch
                          checked={target.autoSync}
                          onCheckedChange={(checked) => updateTarget(idx, { autoSync: checked })}
                          aria-label="自动同步"
                        />
                      </div>
                    </div>
                  ))}

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={addTarget}
                    className="gap-1.5"
                  >
                    <Plus className="size-3.5" />
                    <span>添加环境</span>
                  </Button>
                </div>
              )}
            </section>

            {formError && (
              <p role="alert" className="text-[13px] text-status-danger">
                {formError}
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
              <Button type="submit" disabled={submitting || !writer.writable}>
                {submitting ? "正在提交…" : isEdit ? "保存" : "创建"}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function DeleteApplicationDialog({
  projectId,
  application,
  open,
  onOpenChange,
  onDeleted,
}: {
  projectId: string
  application?: Application
  open: boolean
  onOpenChange: (open: boolean) => void
  onDeleted?: () => void
}) {
  const writer = useDevOpsWriter(projectId)
  const [cascade, setCascade] = useState(false)
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (open) setCascade(false)
  }, [open])

  const hasDelivery = Boolean(application?.delivery?.targets && application.delivery.targets.length > 0)

  async function handleDelete() {
    if (!application?.name) return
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
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>删除应用</DialogTitle>
          <DialogDescription>
            删除应用不会影响远端代码仓库或共享的仓库连接。
          </DialogDescription>
        </DialogHeader>

        {application && (
          <div className="space-y-3 text-[13px]">
            <div className="rounded-md border border-border bg-muted/40 p-3">
              <p className="font-medium text-foreground">
                {application.displayName || extractApplicationId(application.name)}
              </p>
              <p className="mt-0.5 font-mono text-[12px] text-muted-foreground">
                {extractApplicationId(application.name)}
              </p>
            </div>

            {hasDelivery && (
              <div className="space-y-2 rounded-md border border-border p-3">
                <label className="flex cursor-pointer items-start gap-2.5">
                  <Checkbox
                    checked={cascade}
                    onCheckedChange={(checked) => setCascade(Boolean(checked))}
                    className="mt-0.5"
                  />
                  <span className="font-medium text-foreground">
                    同时删除该应用已部署的线上资源
                  </span>
                </label>
                <p className="pl-6 text-[12px] text-muted-foreground">
                  {cascade
                    ? "将一并删除目标环境中由该应用部署的线上资源，此操作无法撤销。"
                    : "不勾选时仅解除部署关联，已运行的线上资源保持不变。"}
                </p>
              </div>
            )}
          </div>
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
          <Button
            type="button"
            variant="destructive"
            disabled={submitting || !writer.writable}
            onClick={() => void handleDelete()}
          >
            {submitting ? "正在删除…" : "删除"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
