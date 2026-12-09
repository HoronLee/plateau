import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"
import {
  AlertTriangle,
  Check,
  Copy,
  KeyRound,
  MoreHorizontal,
  Pencil,
  Plus,
  Power,
  Search,
  Trash2,
} from "lucide-react"
import { useMemo, useState, type FormEvent } from "react"
import { toast } from "sonner"
import { buildUpdatePatch } from "@horonlee/plateau-utils/crud"
import type {
  ServiceAccount,
  ServiceAccountKey,
} from "@plateau/api/plateau/resourcemanager/v1"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { ServiceAccountUpdateFields } from "@plateau/api/plateau/resourcemanager/v1/service_account.crud"

import {
  createResourceManagerApi,
  resolveTokenEndpointPreview,
} from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useOrganizationQuery,
  useProjectQuery,
  useServiceAccountKeysQuery,
  useServiceAccountsQuery,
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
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

export const Route = createFileRoute(
  "/_console/projects/$projectId/service-accounts"
)({
  component: ProjectServiceAccountsPage,
})

const ACCOUNT_ID_REGEX = /^[a-z][a-z0-9-]{0,61}[a-z0-9]$/

function ProjectServiceAccountsPage() {
  const { projectId } = Route.useParams()
  const queryClient = useQueryClient()

  const projectQuery = useProjectQuery(projectId)
  const parentOrgId = projectQuery.data?.parent
    ? OrganizationName.tryParse(projectQuery.data.parent)?.organization
    : undefined
  const orgQuery = useOrganizationQuery(parentOrgId)
  const saListQuery = useServiceAccountsQuery(projectId)

  const isFrozen = orgQuery.data?.state === "ORGANIZATION_STATE_FROZEN"

  const [keyword, setKeyword] = useState("")

  // Create ServiceAccount state
  const [createOpen, setCreateOpen] = useState(false)
  const [accountId, setAccountId] = useState("")
  const [displayName, setDisplayName] = useState("")
  const [description, setDescription] = useState("")
  const [createError, setCreateError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)

  // Edit ServiceAccount state
  const [editingSa, setEditingSa] = useState<ServiceAccount | null>(null)
  const [editDisplayName, setEditDisplayName] = useState("")
  const [editDescription, setEditDescription] = useState("")
  const [savingEdit, setSavingEdit] = useState(false)

  // Delete ServiceAccount state
  const [deletingSa, setDeletingSa] = useState<ServiceAccount | null>(null)
  const [confirmAccountId, setConfirmAccountId] = useState("")
  const [deleting, setDeleting] = useState(false)

  // Keys Management Drawer state
  const [keysSa, setKeysSa] = useState<ServiceAccount | null>(null)

  const filteredAccounts = useMemo(() => {
    const items = saListQuery.data ?? []
    const q = keyword.trim().toLowerCase()
    if (!q) return items
    return items.filter(
      (sa) =>
        (sa.accountId ?? "").toLowerCase().includes(q) ||
        (sa.displayName ?? "").toLowerCase().includes(q) ||
        (sa.oauth2ClientId ?? "").toLowerCase().includes(q)
    )
  }, [saListQuery.data, keyword])

  const invalidateSaCaches = async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.serviceAccounts(projectId),
      }),
      parentOrgId
        ? queryClient.invalidateQueries({
            queryKey: consoleQueryKeys.orgServiceAccounts(parentOrgId),
          })
        : Promise.resolve(),
    ])
  }

  const handleCreateSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const cleanId = accountId.trim().toLowerCase()
    if (!ACCOUNT_ID_REGEX.test(cleanId)) {
      setCreateError(
        "服务账号 ID 须以小写字母开头，仅含小写字母、数字与连字符，长度 2–63 位且不以连字符结尾。"
      )
      return
    }
    setCreating(true)
    setCreateError(null)
    try {
      const created =
        await createResourceManagerApi().serviceAccountService.CreateServiceAccount(
          {
            parent: ProjectName.format({ project: projectId }),
            accountId: cleanId,
            serviceAccount: {
              displayName: displayName.trim() || cleanId,
              description: description.trim() || undefined,
            },
          }
        )
      await invalidateSaCaches()
      toast.success(`已创建服务账号「${created.accountId ?? cleanId}」`)
      setAccountId("")
      setDisplayName("")
      setDescription("")
      setCreateOpen(false)
      setKeysSa(created)
    } catch (err) {
      setCreateError(resolveConsoleError(err, "创建服务账号失败。").message)
    } finally {
      setCreating(false)
    }
  }

  const handleEditSubmit = async (event: FormEvent) => {
    event.preventDefault()
    if (!editingSa?.name) return
    const patch = buildUpdatePatch(
      ServiceAccountUpdateFields,
      {
        displayName: editingSa.displayName ?? "",
        description: editingSa.description ?? "",
      },
      {
        displayName: editDisplayName.trim(),
        description: editDescription.trim(),
      },
      { clearableFields: ["displayName", "description"] }
    )
    if (!patch.hasChanges) {
      setEditingSa(null)
      return
    }
    setSavingEdit(true)
    try {
      await createResourceManagerApi().serviceAccountService.UpdateServiceAccount(
        {
          serviceAccount: {
            name: editingSa.name,
            etag: editingSa.etag,
            ...patch.body,
          },
          updateMask: patch.updateMask,
        }
      )
      await invalidateSaCaches()
      toast.success("已更新服务账号信息")
      setEditingSa(null)
    } catch (err) {
      toast.error(resolveConsoleError(err, "更新服务账号失败。").message)
    } finally {
      setSavingEdit(false)
    }
  }

  const handleToggleState = async (sa: ServiceAccount) => {
    if (!sa.name) return
    const isCurrentlyActive = sa.state === "SERVICE_ACCOUNT_STATE_ACTIVE"
    try {
      const api = createResourceManagerApi().serviceAccountService
      const updated = isCurrentlyActive
        ? await api.DisableServiceAccount({ name: sa.name, etag: sa.etag })
        : await api.EnableServiceAccount({ name: sa.name, etag: sa.etag })
      await invalidateSaCaches()
      if (keysSa?.name === sa.name) {
        setKeysSa(updated)
      }
      toast.success(
        isCurrentlyActive
          ? `已停用服务账号「${sa.accountId}」，新令牌签发已阻断`
          : `已重新启用服务账号「${sa.accountId}」`
      )
    } catch (err) {
      toast.error(resolveConsoleError(err, "切换服务账号状态失败。").message)
    }
  }

  const handlePermanentDelete = async () => {
    if (!deletingSa?.name) return
    setDeleting(true)
    try {
      await createResourceManagerApi().serviceAccountService.DeleteServiceAccount(
        {
          name: deletingSa.name,
          etag: deletingSa.etag,
        }
      )
      await Promise.all([
        invalidateSaCaches(),
        queryClient.invalidateQueries({
          queryKey: consoleQueryKeys.projectMembers(projectId),
        }),
      ])
      if (keysSa?.name === deletingSa.name) {
        setKeysSa(null)
      }
      toast.success(`已永久删除服务账号「${deletingSa.accountId}」及其全部凭据`)
      setDeletingSa(null)
    } catch (err) {
      toast.error(resolveConsoleError(err, "删除服务账号失败。").message)
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="服务账号"
        description="管理用于自动化调用的服务账号与访问密钥"
        action={
          <Button
            type="button"
            disabled={isFrozen}
            onClick={() => {
              setCreateError(null)
              setCreateOpen(true)
            }}
            className="gap-1.5"
          >
            <Plus className="size-4" />
            <span>创建服务账号</span>
          </Button>
        }
      />

      <div className="relative w-full sm:max-w-xs">
        <Search
          className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
          aria-hidden="true"
        />
        <Input
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder="搜索服务账号 ID、名称或 Client ID…"
          className="pl-8"
        />
      </div>

      <div className="overflow-hidden rounded-lg border border-border bg-card">
        <Table>
          <TableHeader className="bg-muted/70">
            <TableRow>
              <TableHead className="pl-4">服务账号</TableHead>
              <TableHead>OAuth2 Client ID</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>创建时间</TableHead>
              <TableHead className="pr-4 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {saListQuery.isLoading ? (
              <TableRow>
                <TableCell
                  colSpan={5}
                  className="py-8 text-center text-muted-foreground"
                >
                  正在加载服务账号…
                </TableCell>
              </TableRow>
            ) : filteredAccounts.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={5}
                  className="py-8 text-center text-muted-foreground"
                >
                  {keyword.trim()
                    ? "没有匹配当前搜索条件的服务账号。"
                    : "当前项目尚未创建服务账号。"}
                </TableCell>
              </TableRow>
            ) : (
              filteredAccounts.map((sa) => {
                const isActive = sa.state === "SERVICE_ACCOUNT_STATE_ACTIVE"
                return (
                  <TableRow key={sa.name ?? sa.serviceAccountId}>
                    <TableCell className="pl-4">
                      <div className="space-y-0.5">
                        <div className="font-medium text-foreground">
                          {sa.displayName || sa.accountId}
                        </div>
                        <div className="flex items-center gap-2 text-[13px] text-muted-foreground">
                          <span className="font-mono">{sa.accountId}</span>
                          {sa.description && (
                            <span className="max-w-xs truncate">
                              · {sa.description}
                            </span>
                          )}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell>
                      <CopyableCode value={sa.oauth2ClientId ?? ""} />
                    </TableCell>
                    <TableCell>
                      {isActive ? (
                        <StatusIndicator tone="success" label="正常" />
                      ) : (
                        <StatusIndicator tone="neutral" label="已停用" />
                      )}
                    </TableCell>
                    <TableCell className="text-[13px] text-muted-foreground">
                      {formatDateTime(sa.createTime)}
                    </TableCell>
                    <TableCell className="pr-4 text-right">
                      <div className="inline-flex items-center gap-1.5">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={() => setKeysSa(sa)}
                          className="gap-1.5"
                        >
                          <KeyRound className="size-3.5" />
                          <span>密钥管理</span>
                        </Button>

                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label="更多服务账号操作"
                            >
                              <MoreHorizontal className="size-4" />
                            </Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end" className="w-44">
                            <DropdownMenuItem
                              disabled={isFrozen}
                              onSelect={() => {
                                setEditingSa(sa)
                                setEditDisplayName(sa.displayName ?? "")
                                setEditDescription(sa.description ?? "")
                              }}
                              className="gap-2"
                            >
                              <Pencil className="size-4 text-muted-foreground" />
                              <span>编辑显示信息</span>
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              disabled={isFrozen}
                              onSelect={() => void handleToggleState(sa)}
                              className="gap-2"
                            >
                              <Power className="size-4 text-muted-foreground" />
                              <span>{isActive ? "停用服务账号" : "启用服务账号"}</span>
                            </DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem
                              disabled={isFrozen}
                              onSelect={() => {
                                setConfirmAccountId("")
                                setDeletingSa(sa)
                              }}
                              className="gap-2 text-status-danger focus:text-status-danger"
                            >
                              <Trash2 className="size-4" />
                              <span>永久删除…</span>
                            </DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>

      {/* Create Service Account Dialog */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-[460px]">
          <DialogHeader>
            <DialogTitle>创建服务账号</DialogTitle>
            <DialogDescription>
              创建完成后可按需签发访问密钥，并在成员授权中分配项目权限。
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => void handleCreateSubmit(e)}
            className="space-y-4"
          >
            <div className="space-y-1.5">
              <Label htmlFor="sa-account-id">服务账号 ID</Label>
              <Input
                id="sa-account-id"
                placeholder="例如：ci-deployer"
                value={accountId}
                onChange={(e) => setAccountId(e.target.value.toLowerCase())}
                className="font-mono text-[13px]"
                maxLength={63}
                required
                autoFocus
              />
              <p className="text-[13px] text-muted-foreground">
                2–63 位小写字母、数字或连字符，创建后不可修改。
              </p>
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sa-display-name">显示名称</Label>
              <Input
                id="sa-display-name"
                placeholder="例如：GitHub Actions 部署流水线"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                maxLength={100}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="sa-desc">描述</Label>
              <Textarea
                id="sa-desc"
                placeholder="选填，说明关联的流水线或工作负载"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                rows={3}
                maxLength={256}
              />
            </div>

            {createError && (
              <p
                role="alert"
                className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
              >
                {createError}
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setCreateOpen(false)}
                disabled={creating}
              >
                取消
              </Button>
              <Button type="submit" disabled={creating}>
                {creating ? "创建中…" : "创建并配置密钥"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Edit Service Account Dialog */}
      <Dialog
        open={Boolean(editingSa)}
        onOpenChange={(open) => {
          if (!open) setEditingSa(null)
        }}
      >
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>编辑服务账号</DialogTitle>
            <DialogDescription>
              服务账号 ID <code className="font-mono">{editingSa?.accountId}</code>{" "}
              固定不变，你可更新显示名称与描述。
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleEditSubmit(e)} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="edit-sa-name">显示名称</Label>
              <Input
                id="edit-sa-name"
                value={editDisplayName}
                onChange={(e) => setEditDisplayName(e.target.value)}
                maxLength={100}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="edit-sa-desc">描述</Label>
              <Textarea
                id="edit-sa-desc"
                value={editDescription}
                onChange={(e) => setEditDescription(e.target.value)}
                rows={3}
                maxLength={256}
              />
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setEditingSa(null)}
                disabled={savingEdit}
              >
                取消
              </Button>
              <Button type="submit" disabled={savingEdit}>
                {savingEdit ? "保存中…" : "保存更改"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Permanent Delete Service Account Dialog */}
      <Dialog
        open={Boolean(deletingSa)}
        onOpenChange={(open) => {
          if (!open) setDeletingSa(null)
        }}
      >
        <DialogContent className="sm:max-w-[460px]">
          <DialogHeader>
            <DialogTitle>永久删除服务账号</DialogTitle>
            <DialogDescription>
              此操作不可撤销：将立即销毁「{deletingSa?.accountId}」关联的全部 OAuth2 密钥，并级联清理其在同组织所有项目中的 IAM 角色绑定。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="confirm-sa-delete">
              请输入服务账号 ID{" "}
              <code className="font-mono">{deletingSa?.accountId}</code> 确认删除
            </Label>
            <Input
              id="confirm-sa-delete"
              value={confirmAccountId}
              onChange={(e) => setConfirmAccountId(e.target.value)}
              placeholder={deletingSa?.accountId}
              className="font-mono text-[13px]"
            />
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setDeletingSa(null)}
              disabled={deleting}
            >
              取消
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={
                deleting ||
                confirmAccountId.trim() !== (deletingSa?.accountId ?? "")
              }
              onClick={() => void handlePermanentDelete()}
            >
              {deleting ? "删除中…" : "确认永久删除"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Service Account Key Rotation Sheet & One-Time Secret Modal */}
      <ServiceAccountKeysDrawer
        serviceAccount={keysSa}
        isFrozen={isFrozen}
        onClose={() => setKeysSa(null)}
      />
    </div>
  )
}

function ServiceAccountKeysDrawer({
  serviceAccount,
  isFrozen,
  onClose,
}: {
  serviceAccount: ServiceAccount | null
  isFrozen: boolean
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const saName = serviceAccount?.name
  const keysQuery = useServiceAccountKeysQuery(saName)

  const [issueOpen, setIssueOpen] = useState(false)
  const [keyLabel, setKeyLabel] = useState("")
  const [ttlDays, setTtlDays] = useState<"never" | "30" | "90" | "365">("90")
  const [issuing, setIssuing] = useState(false)
  const [issueError, setIssueError] = useState<string | null>(null)

  // One-time plaintext secret modal state (explicitly cleared on close!)
  const [issuedResult, setIssuedResult] = useState<{
    key: ServiceAccountKey
    clientSecret: string
  } | null>(null)
  const [secretCopied, setSecretCopied] = useState(false)
  const [curlCopied, setCurlCopied] = useState(false)

  const [deletingKeyName, setDeletingKeyName] = useState<string | null>(null)

  const keys = keysQuery.data ?? []
  const reachedLimit = keys.length >= 5

  const handleIssueKey = async (event: FormEvent) => {
    event.preventDefault()
    if (!saName) return
    setIssuing(true)
    setIssueError(null)
    try {
      let expiresTime: string | undefined
      if (ttlDays !== "never") {
        const days = Number.parseInt(ttlDays, 10)
        expiresTime = new Date(
          Date.now() + days * 24 * 60 * 60 * 1000
        ).toISOString()
      }
      const res =
        await createResourceManagerApi().serviceAccountService.IssueServiceAccountKey(
          {
            parent: saName,
            displayName: keyLabel.trim() || undefined,
            expiresTime,
          }
        )
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.serviceAccountKeys(saName),
      })
      setKeyLabel("")
      setIssueOpen(false)
      if (res.key && res.clientSecret) {
        setSecretCopied(false)
        setCurlCopied(false)
        setIssuedResult({
          key: res.key,
          clientSecret: res.clientSecret,
        })
      }
    } catch (err) {
      setIssueError(resolveConsoleError(err, "签发密钥失败。").message)
    } finally {
      setIssuing(false)
    }
  }

  const handleDeleteKey = async (key: ServiceAccountKey) => {
    if (!key.name || !saName) return
    setDeletingKeyName(key.name)
    try {
      await createResourceManagerApi().serviceAccountService.DeleteServiceAccountKey(
        { name: key.name }
      )
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.serviceAccountKeys(saName),
      })
      toast.success(`已吊销密钥 ${key.secretPrefix ?? key.keyId}`)
    } catch (err) {
      toast.error(resolveConsoleError(err, "吊销密钥失败。").message)
    } finally {
      setDeletingKeyName(null)
    }
  }

  const closeOneTimeModal = () => {
    setIssuedResult(null)
    setSecretCopied(false)
    setCurlCopied(false)
  }

  const clientId = serviceAccount?.oauth2ClientId ?? ""
  const curlSnippet = issuedResult
    ? `curl -sS -X POST "${resolveTokenEndpointPreview()}" \\\n  -H "Content-Type: application/x-www-form-urlencoded" \\\n  --data-urlencode "grant_type=client_credentials" \\\n  --data-urlencode "client_id=${clientId}" \\\n  --data-urlencode "client_secret=${issuedResult.clientSecret}"`
    : ""

  return (
    <>
      <Sheet
        open={Boolean(serviceAccount)}
        onOpenChange={(open) => {
          if (!open) {
            closeOneTimeModal()
            onClose()
          }
        }}
      >
        <SheetContent className="w-full overflow-y-auto sm:max-w-[580px]">
          <SheetHeader className="border-b border-border pb-4">
            <SheetTitle>
              密钥轮换管理 ·{" "}
              {serviceAccount?.displayName || serviceAccount?.accountId}
            </SheetTitle>
            <SheetDescription>
              每个服务账号最多同时持有 5 把有效密钥，支持先签发新密钥切换流量、再吊销旧密钥实现零停机轮换。
            </SheetDescription>
          </SheetHeader>

          <div className="space-y-5 p-4">
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-border bg-muted/40 px-3.5 py-2.5">
              <div className="space-y-0.5">
                <div className="text-[13px] text-muted-foreground">
                  OAuth2 Client ID
                </div>
                <CopyableCode value={clientId} />
              </div>
              <Button
                type="button"
                size="sm"
                disabled={isFrozen || reachedLimit}
                onClick={() => {
                  setIssueError(null)
                  setIssueOpen(true)
                }}
                className="gap-1.5"
              >
                <Plus className="size-3.5" />
                <span>签发新密钥 · {keys.length}/5</span>
              </Button>
            </div>

            <div className="overflow-hidden rounded-lg border border-border bg-card">
              <Table>
                <TableHeader className="bg-muted/70">
                  <TableRow>
                    <TableHead className="pl-3">备注 / 前缀</TableHead>
                    <TableHead>有效期至</TableHead>
                    <TableHead>最近使用</TableHead>
                    <TableHead className="pr-3 text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {keysQuery.isLoading ? (
                    <TableRow>
                      <TableCell
                        colSpan={4}
                        className="py-6 text-center text-muted-foreground"
                      >
                        加载密钥列表中…
                      </TableCell>
                    </TableRow>
                  ) : keys.length === 0 ? (
                    <TableRow>
                      <TableCell
                        colSpan={4}
                        className="py-6 text-center text-muted-foreground"
                      >
                        当前尚未签发任何密钥，无法通过 client_credentials 换取令牌。
                      </TableCell>
                    </TableRow>
                  ) : (
                    keys.map((item) => (
                      <TableRow key={item.name ?? item.keyId}>
                        <TableCell className="pl-3">
                          <div className="font-medium text-foreground">
                            {item.displayName || "默认密钥"}
                          </div>
                          <div className="font-mono text-[13px] text-muted-foreground">
                            {item.secretPrefix}…
                          </div>
                        </TableCell>
                        <TableCell className="text-[13px] text-muted-foreground">
                          {item.expiresTime
                            ? formatDateTime(item.expiresTime)
                            : "永不过期"}
                        </TableCell>
                        <TableCell className="text-[13px] text-muted-foreground">
                          {item.lastUsedTime
                            ? formatDateTime(item.lastUsedTime)
                            : "尚未使用"}
                        </TableCell>
                        <TableCell className="pr-3 text-right">
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            disabled={
                              isFrozen || deletingKeyName === item.name
                            }
                            onClick={() => void handleDeleteKey(item)}
                            aria-label="吊销此密钥"
                            className="text-muted-foreground hover:text-status-danger"
                          >
                            <Trash2 className="size-4" />
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))
                  )}
                </TableBody>
              </Table>
            </div>
          </div>
        </SheetContent>
      </Sheet>

      {/* Issue New Key Form Dialog */}
      <Dialog open={issueOpen} onOpenChange={setIssueOpen}>
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>签发新客户端密钥</DialogTitle>
            <DialogDescription>
              生成高熵随机密钥。明文仅在签发成功时展示一次，服务端仅存储单向哈希。
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleIssueKey(e)} className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor="key-label">密钥备注</Label>
              <Input
                id="key-label"
                placeholder="选填，例如 github-actions-2026q4"
                value={keyLabel}
                onChange={(e) => setKeyLabel(e.target.value)}
                maxLength={100}
                autoFocus
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="key-ttl">过期策略</Label>
              <Select
                value={ttlDays}
                onValueChange={(v) =>
                  setTtlDays(v as "never" | "30" | "90" | "365")
                }
              >
                <SelectTrigger id="key-ttl" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="30">30 天后过期</SelectItem>
                  <SelectItem value="90">90 天后过期 · 推荐</SelectItem>
                  <SelectItem value="365">365 天后过期</SelectItem>
                  <SelectItem value="never">永不过期</SelectItem>
                </SelectContent>
              </Select>
            </div>

            {issueError && (
              <p
                role="alert"
                className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
              >
                {issueError}
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setIssueOpen(false)}
                disabled={issuing}
              >
                取消
              </Button>
              <Button type="submit" disabled={issuing}>
                {issuing ? "签发中…" : "立即签发密钥"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* One-Time Plaintext Secret Reveal Modal */}
      <Dialog
        open={Boolean(issuedResult)}
        onOpenChange={(open) => {
          if (!open) closeOneTimeModal()
        }}
      >
        <DialogContent className="sm:max-w-[560px]">
          <DialogHeader>
            <DialogTitle>请立即妥善保存新签发的客户端密钥</DialogTitle>
            <DialogDescription>
              出于安全保护，关闭此窗口后将无法再次查看完整明文密钥。如不慎遗失，请吊销此密钥并重新签发。
            </DialogDescription>
          </DialogHeader>

          {issuedResult && (
            <div className="min-w-0 space-y-4">
              <div className="flex items-start gap-2 rounded-md bg-status-warning-bg px-3 py-2.5 text-[13px] text-status-warning">
                <AlertTriangle
                  className="mt-0.5 size-4 shrink-0"
                  aria-hidden="true"
                />
                <span>
                  请将凭据存入你的密钥管理系统或 CI/CD 机密环境变量，切勿硬编码提交至代码仓库。
                </span>
              </div>

              <div className="space-y-1.5">
                <Label>Client ID</Label>
                <div>
                  <CopyableCode value={clientId} />
                </div>
              </div>

              <div className="min-w-0 space-y-1.5">
                <Label>一次性明文 Client Secret</Label>
                <div className="flex min-w-0 items-center gap-2">
                  <code className="min-w-0 flex-1 overflow-x-auto rounded-md border border-border bg-muted px-3 py-2 font-mono text-[13px] break-all text-foreground">
                    {issuedResult.clientSecret}
                  </code>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={async () => {
                      await navigator.clipboard.writeText(
                        issuedResult.clientSecret
                      )
                      setSecretCopied(true)
                      toast.success("已复制 Client Secret")
                    }}
                    className="shrink-0 gap-1.5"
                  >
                    {secretCopied ? (
                      <Check className="size-3.5 text-status-success" />
                    ) : (
                      <Copy className="size-3.5" />
                    )}
                    <span>{secretCopied ? "已复制" : "复制"}</span>
                  </Button>
                </div>
              </div>

              <div className="min-w-0 space-y-1.5">
                <div className="flex items-center justify-between">
                  <Label>换取访问令牌示例</Label>
                  <button
                    type="button"
                    onClick={async () => {
                      await navigator.clipboard.writeText(curlSnippet)
                      setCurlCopied(true)
                      toast.success("已复制 curl 命令")
                    }}
                    className="inline-flex items-center gap-1 text-[13px] text-brand hover:underline"
                  >
                    {curlCopied ? (
                      <Check className="size-3.5" />
                    ) : (
                      <Copy className="size-3.5" />
                    )}
                    <span>{curlCopied ? "已复制命令" : "复制命令"}</span>
                  </button>
                </div>
                <pre className="max-w-full overflow-x-auto rounded-md border border-border bg-muted p-3 font-mono text-[13px] leading-[1.45] text-foreground">
                  {curlSnippet}
                </pre>
              </div>
            </div>
          )}

          <DialogFooter>
            <Button type="button" onClick={closeOneTimeModal}>
              我已保存密钥，关闭窗口
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
