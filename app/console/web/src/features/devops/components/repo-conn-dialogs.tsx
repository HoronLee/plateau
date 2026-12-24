import { Check, Lock, RefreshCw, Search } from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"
import { toast } from "sonner"
import type {
  DiscoveredRepo,
  RepoConn,
} from "@plateau/api/plateau/devops/v1"
import { RepoConnUpdateFields } from "@plateau/api/plateau/devops/v1/repo_conn.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { makeUpdateMask } from "@servora/proto-utils/crud"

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
  deriveRepoConnId,
  devopsResourceIdPattern,
  extractRepoConnId,
  inspectRepoUrlInput,
  tokenScopeHint,
} from "@/features/devops/model"

const PROVIDER_OPTIONS = [
  { value: "__auto__", label: "自动识别" },
  { value: "forgejo", label: "Forgejo" },
  { value: "github", label: "GitHub" },
  { value: "gitlab", label: "GitLab" },
  { value: "gitea", label: "Gitea" },
  { value: "generic", label: "通用 Git" },
] as const

export function RepoConnFormDialog({
  projectId,
  open,
  onOpenChange,
  onCreated,
  editing,
}: {
  projectId: string
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated?: (created: RepoConn) => void
  editing?: RepoConn
}) {
  const writer = useDevOpsWriter(projectId)
  const isEdit = Boolean(editing)

  const [connId, setConnId] = useState("")
  const [displayName, setDisplayName] = useState("")
  const [repoUrl, setRepoUrl] = useState("")
  const [provider, setProvider] = useState("__auto__")
  const [providerUrl, setProviderUrl] = useState("")
  const [username, setUsername] = useState("")
  const [token, setToken] = useState("")
  const [clearToken, setClearToken] = useState(false)
  const [webhookSecret, setWebhookSecret] = useState("")
  const [clearWebhookSecret, setClearWebhookSecret] = useState(false)
  const [autoSetupWebhook, setAutoSetupWebhook] = useState(true)
  const [discoveredRepos, setDiscoveredRepos] = useState<DiscoveredRepo[]>([])
  const [discoverFilter, setDiscoverFilter] = useState("")
  const [discovering, setDiscovering] = useState(false)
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

    setConnId(editing ? extractRepoConnId(editing.name) : "")
    setDisplayName(editing?.displayName ?? "")
    setRepoUrl(editing?.repoUrl ?? "")
    setProvider(editing?.provider || "__auto__")
    setProviderUrl(editing?.providerUrl ?? "")
    setUsername("")
    setToken("")
    setClearToken(false)
    setWebhookSecret("")
    setClearWebhookSecret(false)
    setAutoSetupWebhook(!editing)
    setDiscoveredRepos([])
    setDiscoverFilter("")
    setFormError(null)
  }, [open, editing])

  const urlInspection = inspectRepoUrlInput(repoUrl)
  const derivedConnId = deriveRepoConnId(repoUrl)
  const hasUsableToken =
    !clearToken && (Boolean(token.trim()) || Boolean(isEdit && editing?.hasToken))
  const supportsProviderApi = provider !== "generic"
  const canDiscoverRepos = writer.writable && !submitting && supportsProviderApi && hasUsableToken
  const canAutoWebhook = supportsProviderApi && hasUsableToken && !clearWebhookSecret
  const scopeHint = tokenScopeHint(provider)

  const filteredDiscovered = useMemo(() => {
    const term = discoverFilter.trim().toLowerCase()
    if (!term) return discoveredRepos
    return discoveredRepos.filter((item) =>
      [item.fullName, item.displayName, item.ownerName].some((field) =>
        field?.toLowerCase().includes(term)
      )
    )
  }, [discoveredRepos, discoverFilter])

  async function handleDiscoverRepos() {
    if (!canDiscoverRepos) return
    setDiscovering(true)
    setFormError(null)
    try {
      const resolvedProvider = provider === "__auto__" ? undefined : provider
      const repos = await writer.discoverRepos({
        parent: ProjectName.format({ project: projectId }),
        provider: resolvedProvider,
        providerUrl: providerUrl.trim() || undefined,
        token: token.trim() || undefined,
        repoConnId: isEdit ? extractRepoConnId(editing?.name) : undefined,
      })
      setDiscoveredRepos(repos)
      if (repos.length === 0) {
        toast.info("未读取到可访问的代码仓库")
      }
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setDiscovering(false)
    }
  }

  function handleSelectDiscoveredRepo(repo: DiscoveredRepo) {
    if (repo.repoUrl) {
      setRepoUrl(repo.repoUrl)
    }
    if (!displayName.trim() && repo.displayName) {
      setDisplayName(repo.displayName)
    }
    if (!isEdit && !connId.trim() && repo.repoUrl) {
      const derived = deriveRepoConnId(repo.repoUrl)
      if (derived) setConnId(derived)
    }
  }

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault()
    if (submitting || !writer.writable) return
    setFormError(null)

    if (
      urlInspection.kind === "empty" ||
      urlInspection.kind === "ssh-unsupported" ||
      urlInspection.kind === "invalid"
    ) {
      setFormError(urlInspection.hint ?? "请输入有效的仓库地址。")
      return
    }
    if (!isEdit) {
      const id = connId.trim()
      if (id && !devopsResourceIdPattern.test(id)) {
        setFormError("连接 ID 需以小写字母开头，仅含小写字母、数字和连字符，不超过 40 个字符。")
        return
      }
      if (!id && !derivedConnId) {
        setFormError("无法从仓库地址推导连接 ID，请手动填写。")
        return
      }
    }

    setSubmitting(true)
    try {
      const resolvedProvider = provider === "__auto__" ? undefined : provider
      const shouldAutoWebhook = canAutoWebhook && autoSetupWebhook

      if (!editing) {
        const hasCreds = Boolean(username.trim() || token.trim())
        const created = await writer.createRepoConn({
          parent: ProjectName.format({ project: projectId }),
          repoConnId: connId.trim() || undefined,
          autoSetupWebhook: shouldAutoWebhook || undefined,
          repoConn: {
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
        onCreated?.(created)
        toast.success(shouldAutoWebhook ? "已添加仓库连接并配置 Webhook" : "已添加仓库连接")
      } else {
        const fields = {
          displayName: displayName.trim(),
          repoUrl: repoUrl.trim(),
          provider: resolvedProvider ?? "",
          providerUrl: providerUrl.trim(),
        }
        const credentials = {
          username: username.trim() || undefined,
          token: clearToken ? "" : token.trim() || undefined,
        }
        const webhookPatch = clearWebhookSecret ? "" : webhookSecret.trim() || undefined

        await writer.updateRepoConn({
          repoConn: {
            name: editing.name,
            etag: editing.etag,
            ...fields,
            credentials:
              credentials.username !== undefined || credentials.token !== undefined
                ? credentials
                : undefined,
            webhookSecret: webhookPatch,
          },
          updateMask: makeUpdateMask(RepoConnUpdateFields, {
            ...fields,
            ...(credentials.username !== undefined && { credentialsUsername: true }),
            ...(credentials.token !== undefined && { credentialsToken: true }),
            ...(webhookPatch !== undefined && { webhookSecret: true }),
          }),
          autoSetupWebhook: shouldAutoWebhook || undefined,
        })
        toast.success(shouldAutoWebhook ? "已保存并同步 Webhook" : "已更新仓库连接")
      }
      onOpenChange(false)
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!submitting) onOpenChange(next) }}>
      <DialogContent showCloseButton={!submitting} className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-[560px]">
        <DialogHeader>
          <DialogTitle>{isEdit ? "编辑仓库连接" : "连接新仓库"}</DialogTitle>
          <DialogDescription>
            {isEdit
              ? extractRepoConnId(editing?.name)
              : "用访问令牌读取仓库，或直接输入 owner/repo 或 HTTPS 地址。"}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="repo-conn-provider">托管平台</Label>
              <Select value={provider} onValueChange={setProvider}>
                <SelectTrigger id="repo-conn-provider" className="w-full">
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
            <div className="flex items-center justify-between gap-2">
              <p className="text-[13px] font-medium text-foreground">访问凭据</p>
              {supportsProviderApi && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="h-7 gap-1.5 text-[12px]"
                  disabled={!canDiscoverRepos || discovering}
                  onClick={() => void handleDiscoverRepos()}
                >
                  <RefreshCw className={`size-3.5 ${discovering ? "animate-spin" : ""}`} />
                  <span>{discovering ? "读取中…" : "读取仓库"}</span>
                </Button>
              )}
            </div>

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
                {scopeHint && !clearToken && (
                  <p className="text-[12px] text-muted-foreground">{scopeHint}</p>
                )}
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

            {discoveredRepos.length > 0 && (
              <div className="space-y-2 rounded-md border border-border bg-card p-2.5">
                <div className="relative">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                  <Input
                    aria-label="搜索已读取的仓库"
                    value={discoverFilter}
                    onChange={(e) => setDiscoverFilter(e.target.value)}
                    placeholder="搜索已读取的仓库…"
                    className="h-8 pl-8 text-[12px]"
                  />
                </div>
                <div className="max-h-40 space-y-1 overflow-y-auto">
                  {filteredDiscovered.length === 0 ? (
                    <p className="px-2 py-3 text-center text-[12px] text-muted-foreground">
                      没有匹配的仓库
                    </p>
                  ) : (
                    filteredDiscovered.map((repo) => {
                      const selected = repo.repoUrl === repoUrl.trim()
                      return (
                        <button
                          key={repo.fullName || repo.repoUrl}
                          type="button"
                          onClick={() => handleSelectDiscoveredRepo(repo)}
                          className={`flex w-full items-center justify-between gap-2 rounded-sm px-2 py-1.5 text-left text-[12px] transition-colors ${selected
                              ? "bg-primary/10 text-foreground"
                              : "hover:bg-muted text-foreground"
                            }`}
                        >
                          <span className="flex min-w-0 items-center gap-1.5">
                            {repo.private && (
                              <Lock className="size-3 shrink-0 text-muted-foreground" />
                            )}
                            <span className="truncate font-mono">{repo.fullName}</span>
                          </span>
                          <span className="flex shrink-0 items-center gap-1.5 text-muted-foreground">
                            {repo.defaultBranch && (
                              <span className="rounded-sm bg-muted px-1.5 py-0.5 font-mono text-[11px]">
                                {repo.defaultBranch}
                              </span>
                            )}
                            {selected && <Check className="size-3.5 text-brand" />}
                          </span>
                        </button>
                      )
                    })
                  )}
                </div>
              </div>
            )}

            <div className="space-y-1.5">
              <Label htmlFor="repo-conn-wh">Webhook 密钥</Label>
              <Input
                id="repo-conn-wh"
                type="password"
                value={webhookSecret}
                disabled={clearWebhookSecret}
                onChange={(e) => setWebhookSecret(e.target.value)}
                placeholder={
                  isEdit && editing?.hasWebhookSecret
                    ? "留空保持不变"
                    : canAutoWebhook && autoSetupWebhook
                      ? "留空将自动生成随机密钥"
                      : "选填"
                }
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
              {canAutoWebhook && (
                <label className="flex items-center gap-2 pt-1 text-[13px] text-foreground">
                  <Checkbox
                    checked={autoSetupWebhook}
                    onCheckedChange={(checked) => setAutoSetupWebhook(Boolean(checked))}
                  />
                  <span>自动配置仓库 Webhook</span>
                </label>
              )}
            </div>
          </div>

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
                  value={connId}
                  onChange={(e) => setConnId(e.target.value)}
                  placeholder={derivedConnId ? `默认 ${derivedConnId}` : "选填，默认按路径生成"}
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
              {submitting ? "正在提交…" : isEdit ? "保存" : "连接仓库"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function DeleteRepoConnDialog({
  projectId,
  conn,
  open,
  onOpenChange,
}: {
  projectId: string
  conn?: RepoConn
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const writer = useDevOpsWriter(projectId)
  const [submitting, setSubmitting] = useState(false)
  const refs = conn?.referencedBy ?? []
  const blocked = refs.length > 0

  async function handleDelete() {
    if (!conn?.name || blocked) return
    setSubmitting(true)
    try {
      await writer.deleteRepoConn({
        name: conn.name,
        etag: conn.etag,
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
      <DialogContent className="grid-cols-[minmax(0,1fr)] sm:max-w-[440px]">
        <DialogHeader>
          <DialogTitle>删除仓库连接</DialogTitle>
          <DialogDescription>删除此连接不会影响远端代码仓库。</DialogDescription>
        </DialogHeader>

        {conn && (
          <div className="space-y-3 text-[13px]">
            <div className="rounded-md border border-border bg-muted/40 p-3">
              <p className="font-medium text-foreground">
                {conn.displayName || extractRepoConnId(conn.name)}
              </p>
              <p className="mt-1 break-all font-mono text-[12px] text-muted-foreground">
                {conn.repoUrl}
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
