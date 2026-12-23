import { useEffect, useRef, useState } from "react"
import { toast } from "sonner"
import type { RepoConnection } from "@plateau/api/plateau/devops/v1"
import { RepoConnectionUpdateFields } from "@plateau/api/plateau/devops/v1/repo_connection.crud"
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
import { useDevOpsWriter } from "@/features/devops/api"
import {
  deriveRepoConnectionId,
  devopsResourceIdPattern,
  extractRepoConnectionId,
  inspectRepoUrlInput,
} from "@/features/devops/model"

const PROVIDER_OPTIONS = [
  { value: "__auto__", label: "自动识别" },
  { value: "forgejo", label: "Forgejo" },
  { value: "github", label: "GitHub" },
  { value: "gitlab", label: "GitLab" },
  { value: "gitea", label: "Gitea" },
  { value: "generic", label: "通用 Git" },
] as const

export function RepoConnectionFormDialog({
  projectId,
  open,
  onOpenChange,
  editing,
}: {
  projectId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  editing?: RepoConnection
}) {
  const writer = useDevOpsWriter(projectId)
  const isEdit = Boolean(editing)

  const [connectionId, setConnectionId] = useState("")
  const [displayName, setDisplayName] = useState("")
  const [repoUrl, setRepoUrl] = useState("")
  const [provider, setProvider] = useState("__auto__")
  const [providerUrl, setProviderUrl] = useState("")
  const [username, setUsername] = useState("")
  const [token, setToken] = useState("")
  const [clearToken, setClearToken] = useState(false)
  const [webhookSecret, setWebhookSecret] = useState("")
  const [clearWebhookSecret, setClearWebhookSecret] = useState(false)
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

    setConnectionId(editing ? extractRepoConnectionId(editing.name) : "")
    setDisplayName(editing?.displayName ?? "")
    setRepoUrl(editing?.repoUrl ?? "")
    setProvider(editing?.provider || "__auto__")
    setProviderUrl(editing?.providerUrl ?? "")
    setUsername("")
    setToken("")
    setClearToken(false)
    setWebhookSecret("")
    setClearWebhookSecret(false)
    setFormError(null)
  }, [open, editing])

  const urlInspection = inspectRepoUrlInput(repoUrl)
  const derivedConnectionId = deriveRepoConnectionId(repoUrl)

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault()
    setFormError(null)

    if (urlInspection.kind === "empty" || urlInspection.kind === "ssh-unsupported" || urlInspection.kind === "invalid") {
      setFormError(urlInspection.hint ?? "请输入有效的仓库地址。")
      return
    }
    if (!isEdit) {
      const id = connectionId.trim()
      if (id && !devopsResourceIdPattern.test(id)) {
        setFormError("连接 ID 需以小写字母开头，仅含小写字母、数字和连字符，不超过 40 个字符。")
        return
      }
      if (!id && !derivedConnectionId) {
        setFormError("无法从仓库地址推导连接 ID，请手动填写。")
        return
      }
    }

    setSubmitting(true)
    try {
      const resolvedProvider = provider === "__auto__" ? undefined : provider
      if (!editing) {
        const hasCreds = Boolean(username.trim() || token.trim())
        await writer.createRepoConnection({
          parent: ProjectName.format({ project: projectId }),
          repoConnectionId: connectionId.trim() || undefined,
          repoConnection: {
            displayName: displayName.trim() || undefined,
            repoUrl: repoUrl.trim(),
            provider: resolvedProvider,
            providerUrl: providerUrl.trim() || undefined,
            credentials: hasCreds
              ? {
                  username: username.trim() || undefined,
                  token: token.trim() || undefined,
                }
              : undefined,
            webhookSecret: webhookSecret.trim() || undefined,
          },
        })
        toast.success("已添加仓库连接")
      } else {
        const maskPaths: string[] = [
          RepoConnectionUpdateFields.displayName,
          RepoConnectionUpdateFields.repoUrl,
          RepoConnectionUpdateFields.provider,
          RepoConnectionUpdateFields.providerUrl,
        ]
        const credentials: { username?: string; token?: string } = {}
        if (username.trim()) {
          credentials.username = username.trim()
          maskPaths.push(RepoConnectionUpdateFields.credentialsUsername)
        }
        if (clearToken) {
          credentials.token = ""
          maskPaths.push(RepoConnectionUpdateFields.credentialsToken)
        } else if (token.trim()) {
          credentials.token = token.trim()
          maskPaths.push(RepoConnectionUpdateFields.credentialsToken)
        }

        let webhookPatch: string | undefined
        if (clearWebhookSecret) {
          webhookPatch = ""
          maskPaths.push(RepoConnectionUpdateFields.webhookSecret)
        } else if (webhookSecret.trim()) {
          webhookPatch = webhookSecret.trim()
          maskPaths.push(RepoConnectionUpdateFields.webhookSecret)
        }

        await writer.updateRepoConnection({
          repoConnection: {
            name: editing.name,
            etag: editing.etag,
            displayName: displayName.trim(),
            repoUrl: repoUrl.trim(),
            provider: resolvedProvider ?? "",
            providerUrl: providerUrl.trim(),
            credentials:
              credentials.username !== undefined || credentials.token !== undefined
                ? credentials
                : undefined,
            webhookSecret: webhookPatch,
          },
          updateMask: maskPaths.join(","),
        })
        toast.success("已更新仓库连接")
      }
      onOpenChange(false)
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[540px]">
        <DialogHeader>
          <DialogTitle>{isEdit ? "编辑仓库连接" : "添加仓库连接"}</DialogTitle>
          <DialogDescription>
            {isEdit
              ? extractRepoConnectionId(editing?.name)
              : "支持平台内 owner/repo 简写或 HTTPS 仓库地址。"}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="repo-conn-url">仓库地址</Label>
            <Input
              id="repo-conn-url"
              value={repoUrl}
              onChange={(e) => setRepoUrl(e.target.value)}
              placeholder="owner/repo 或 https://github.com/org/repo"
              required
            />
            {urlInspection.hint && (
              <p
                className={
                  urlInspection.kind === "ssh-unsupported" || urlInspection.kind === "invalid"
                    ? "text-[12px] text-status-danger"
                    : "text-[12px] text-muted-foreground"
                }
              >
                {urlInspection.hint}
              </p>
            )}
          </div>

          <div className={isEdit ? "space-y-1.5" : "grid gap-4 sm:grid-cols-2"}>
            {!isEdit && (
              <div className="space-y-1.5">
                <Label htmlFor="repo-conn-id">连接 ID</Label>
                <Input
                  id="repo-conn-id"
                  value={connectionId}
                  onChange={(e) => setConnectionId(e.target.value)}
                  placeholder={derivedConnectionId ? `默认 ${derivedConnectionId}` : "选填，默认按路径生成"}
                />
              </div>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="repo-conn-display">显示名称</Label>
              <Input
                id="repo-conn-display"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder="选填"
                maxLength={64}
              />
            </div>
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label>托管平台</Label>
              <Select value={provider} onValueChange={setProvider}>
                <SelectTrigger className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {PROVIDER_OPTIONS.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="repo-conn-provider-url">服务地址</Label>
              <Input
                id="repo-conn-provider-url"
                value={providerUrl}
                onChange={(e) => setProviderUrl(e.target.value)}
                placeholder="选填，自建实例时填写"
              />
            </div>
          </div>

          <div className="space-y-3 rounded-md border border-border bg-muted/30 p-3.5">
            <p className="text-[13px] font-medium text-foreground">访问凭据</p>

            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="repo-conn-user">用户名</Label>
                <Input
                  id="repo-conn-user"
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  placeholder={isEdit ? "留空保持不变" : "选填"}
                  autoComplete="off"
                />
              </div>

              <div className="space-y-1.5">
                <Label htmlFor="repo-conn-token">访问令牌</Label>
                <Input
                  id="repo-conn-token"
                  type="password"
                  value={token}
                  disabled={clearToken}
                  onChange={(e) => setToken(e.target.value)}
                  placeholder={isEdit && editing?.hasToken ? "留空保持不变" : "选填，公开仓库可留空"}
                  autoComplete="new-password"
                />
                {isEdit && editing?.hasToken && (
                  <label className="flex items-center gap-2 pt-0.5 text-[12px] text-muted-foreground">
                    <Checkbox
                      checked={clearToken}
                      onCheckedChange={(checked) => {
                        setClearToken(Boolean(checked))
                        if (checked) setToken("")
                      }}
                    />
                    <span>清除访问令牌</span>
                  </label>
                )}
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="repo-conn-wh">Webhook 密钥</Label>
              <Input
                id="repo-conn-wh"
                type="password"
                value={webhookSecret}
                disabled={clearWebhookSecret}
                onChange={(e) => setWebhookSecret(e.target.value)}
                placeholder={isEdit && editing?.hasWebhookSecret ? "留空保持不变" : "选填"}
                autoComplete="new-password"
              />
              {isEdit && editing?.hasWebhookSecret && (
                <label className="flex items-center gap-2 pt-0.5 text-[12px] text-muted-foreground">
                  <Checkbox
                    checked={clearWebhookSecret}
                    onCheckedChange={(checked) => {
                      setClearWebhookSecret(Boolean(checked))
                      if (checked) setWebhookSecret("")
                    }}
                  />
                  <span>清除 Webhook 密钥</span>
                </label>
              )}
            </div>
          </div>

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
      </DialogContent>
    </Dialog>
  )
}

export function DeleteRepoConnectionDialog({
  projectId,
  connection,
  open,
  onOpenChange,
}: {
  projectId: string
  connection?: RepoConnection
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const writer = useDevOpsWriter(projectId)
  const [submitting, setSubmitting] = useState(false)
  const refs = connection?.referencedBy ?? []
  const blocked = refs.length > 0

  async function handleDelete() {
    if (!connection?.name || blocked) return
    setSubmitting(true)
    try {
      await writer.deleteRepoConnection({
        name: connection.name,
        etag: connection.etag,
      })
      toast.success("已删除仓库连接")
      onOpenChange(false)
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[440px]">
        <DialogHeader>
          <DialogTitle>删除仓库连接</DialogTitle>
          <DialogDescription>删除此连接不会影响远端代码仓库。</DialogDescription>
        </DialogHeader>

        {connection && (
          <div className="space-y-3 text-[13px]">
            <div className="rounded-md border border-border bg-muted/40 p-3">
              <p className="font-medium text-foreground">
                {connection.displayName || extractRepoConnectionId(connection.name)}
              </p>
              <p className="mt-1 break-all font-mono text-[12px] text-muted-foreground">
                {connection.repoUrl}
              </p>
            </div>

            {blocked && (
              <div className="rounded-md border border-border bg-status-warning-bg p-3 text-status-warning">
                仍被以下应用引用，请先解除关联：
                <span className="ml-1 font-mono font-medium">{refs.join("、")}</span>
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
            disabled={submitting || blocked || !writer.writable}
            onClick={() => void handleDelete()}
          >
            {submitting ? "正在删除…" : "删除"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
