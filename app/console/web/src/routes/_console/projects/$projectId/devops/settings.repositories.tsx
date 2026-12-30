import { createFileRoute, Link } from "@tanstack/react-router"
import {
  ExternalLink,
  GitBranch,
  KeyRound,
  Pencil,
  Plus,
  Search,
  ShieldCheck,
  Trash2,
  Webhook,
} from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"
import type { RepoConn } from "@plateau/api/plateau/devops/v1"

import { resolveConsoleError } from "@/api/errors"
import {
  CopyableCode,
  PageHeader,
  StatusIndicator,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { useDevOpsWriter, useRepoConns } from "@/features/devops/api"
import {
  DeleteRepoConnDialog,
  RepoConnFormDialog,
} from "@/features/devops/components/repo-conn-dialogs"
import {
  extractApplicationId,
  extractRepoConnId,
  filterRepoConns,
  providerDisplayLabel,
  resourceHealthStatus,
  toRepoWebUrl,
} from "@/features/devops/model"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/settings/repositories"
)({
  validateSearch: (search): { repo?: string } => ({
    repo: typeof search.repo === "string" && search.repo ? search.repo : undefined,
  }),
  component: DevOpsReposPage,
})

function DevOpsReposPage() {
  const { projectId } = Route.useParams()
  const repoConnsQuery = useRepoConns(projectId)
  const writer = useDevOpsWriter(projectId)

  const { repo } = Route.useSearch()
  const navigate = Route.useNavigate()
  const keyword = repo ?? ""
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<RepoConn | undefined>()
  const [deleting, setDeleting] = useState<RepoConn | undefined>()
  const [syncingWebhookId, setSyncingWebhookId] = useState<string | null>(null)

  async function handleSyncWebhook(item: RepoConn, id: string) {
    if (!item.name) return
    setSyncingWebhookId(id)
    try {
      await writer.setupRepoWebhook({ name: item.name })
      toast.success("已同步仓库 Webhook")
    } catch {
      // Error toast is emitted by writer.
    } finally {
      setSyncingWebhookId(null)
    }
  }

  const rows = useMemo(
    () => filterRepoConns(repoConnsQuery.data ?? [], keyword),
    [repoConnsQuery.data, keyword]
  )

  const webhookUrl = repoConnsQuery.data?.[0]?.webhookUrl

  return (
    <div className="space-y-4">
      <PageHeader
        title="设置"
        action={
          writer.writable ? (
            <Button
              type="button"
              className="gap-1.5"
              onClick={() => {
                setEditing(undefined)
                setFormOpen(true)
              }}
            >
              <Plus className="size-4" />
              <span>添加仓库连接</span>
            </Button>
          ) : undefined
        }
      />

      <h2 className="text-lg font-semibold">仓库连接</h2>
      {webhookUrl && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-card px-4 py-3 text-[13px]">
          <Webhook className="size-4 shrink-0 text-brand" aria-hidden="true" />
          <span className="font-medium text-foreground">Webhook 接收地址</span>
          <CopyableCode value={webhookUrl} />
        </div>
      )}

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="relative w-full sm:max-w-sm">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={keyword}
            onChange={(e) => void navigate({ search: { repo: e.target.value || undefined }, replace: true })}
            aria-label="筛选仓库连接"
            placeholder="筛选连接 ID、名称或仓库地址"
            className="pl-8"
          />
        </div>
        <p className="text-[13px] text-muted-foreground">
          共 {rows.length} 项
        </p>
      </div>

      {repoConnsQuery.isError ? (
        <div className="rounded-lg border border-border bg-card p-6 text-center text-[14px] text-status-danger">
          {resolveConsoleError(repoConnsQuery.error).message}
        </div>
      ) : repoConnsQuery.isPending ? (
        <div className="rounded-lg border border-border bg-card p-8 text-center text-[14px] text-muted-foreground">
          正在加载仓库连接…
        </div>
      ) : rows.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center">
          <GitBranch className="size-8 text-muted-foreground/70" aria-hidden="true" />
          <h2 className="mt-3 text-[15px] font-medium text-foreground">
            {keyword ? "没有匹配的仓库连接" : "暂无仓库连接"}
          </h2>
          <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
            {keyword
              ? "请调整筛选条件。"
              : "支持平台内 owner/repo 简写或 HTTPS 仓库地址。"}
          </p>
          {!keyword && writer.writable && (
            <Button
              type="button"
              className="mt-4 gap-1.5"
              onClick={() => {
                setEditing(undefined)
                setFormOpen(true)
              }}
            >
              <Plus className="size-4" />
              <span>添加仓库连接</span>
            </Button>
          )}
        </div>
      ) : (
        <div className="overflow-hidden rounded-lg border border-border bg-card">
          <Table className="max-xl:block">
            <TableHeader className="bg-muted/60 max-xl:sr-only">
              <TableRow>
                <TableHead>状态</TableHead>
                <TableHead>连接</TableHead>
                <TableHead>仓库地址</TableHead>
                <TableHead>托管平台</TableHead>
                <TableHead>关联应用</TableHead>
                {writer.writable && <TableHead className="text-right">操作</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody className="max-xl:block">
              {rows.map((item) => {
                const id = extractRepoConnId(item.name)
                const health = resourceHealthStatus(item.conditions, item.reconciling)
                const refs = item.referencedBy ?? []
                const webUrl = toRepoWebUrl(item.repoUrl)
                return (
                  <TableRow key={id} className="max-xl:grid max-xl:grid-cols-[minmax(0,1fr)_auto] max-xl:gap-2 max-xl:p-4 max-xl:[&>td]:min-w-0 max-xl:[&>td]:p-0">
                    <TableCell className="max-xl:col-start-2 max-xl:row-start-1 max-xl:max-w-32">
                      <div className="space-y-0.5">
                        <StatusIndicator tone={health.tone} label={health.label} />
                        {health.tone === "danger" && health.detail && (
                          <p className="max-w-44 text-[13px] whitespace-normal text-status-danger wrap-anywhere">
                            {health.detail}
                          </p>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="max-w-56 whitespace-normal wrap-anywhere max-xl:col-start-1 max-xl:row-start-1 max-xl:max-w-full">
                      {webUrl ? (
                        <a
                          href={webUrl}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
                        >
                          <span>{item.displayName || id}</span>
                          <ExternalLink className="size-3.5 shrink-0" />
                        </a>
                      ) : (
                        <div className="font-medium text-foreground">
                          {item.displayName || id}
                        </div>
                      )}
                      {item.displayName && item.displayName !== id && (
                        <div className="font-mono text-[13px] text-muted-foreground">{id}</div>
                      )}
                    </TableCell>
                    <TableCell className="max-xl:col-span-2 xl:max-w-[260px]">
                      <CopyableCode
                        value={item.repoUrl ?? ""}
                        className="max-w-full"
                      />
                    </TableCell>
                    <TableCell className="max-xl:col-span-2">
                      <div className="flex flex-wrap items-center gap-1.5 text-[13px]">
                        <span className="rounded-sm bg-muted px-2 py-0.5 font-medium text-foreground">
                          {providerDisplayLabel(item.provider)}
                        </span>
                        {item.hasToken && (
                          <span className="inline-flex items-center gap-1 rounded-sm bg-status-success-bg px-2 py-0.5 text-status-success">
                            <KeyRound className="size-3" />
                            <span>令牌</span>
                          </span>
                        )}
                        {item.hasWebhookSecret && (
                          <span className="inline-flex items-center gap-1 rounded-sm bg-status-success-bg px-2 py-0.5 text-status-success">
                            <ShieldCheck className="size-3" />
                            <span>Webhook 密钥</span>
                          </span>
                        )}
                        {!item.hasToken && !item.hasWebhookSecret && (
                          <span className="text-muted-foreground">公开</span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="max-xl:col-span-2 max-xl:flex max-xl:flex-wrap max-xl:items-center max-xl:gap-2">
                      <span className="text-[13px] text-muted-foreground xl:hidden">关联应用</span>
                      {refs.length > 0 ? (
                        <div className="flex flex-wrap gap-1">
                          {refs.map((appName) => (
                            <Link
                              key={appName}
                              to="/projects/$projectId/devops/applications/$applicationId/overview"
                              params={{ projectId, applicationId: extractApplicationId(appName) }}
                              className="rounded-sm border border-border bg-muted/60 px-1.5 py-0.5 font-mono text-[13px] whitespace-normal text-brand hover:underline wrap-anywhere"
                            >
                              {extractApplicationId(appName)}
                            </Link>
                          ))}
                        </div>
                      ) : (
                        <span className="text-[13px] text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    {writer.writable && (
                      <TableCell className="text-right max-xl:col-span-2">
                        <div className="inline-flex items-center justify-end gap-1 max-xl:[&>button]:size-10">
                          {item.hasToken && item.provider !== "generic" && (
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-sm"
                              aria-label={`同步 Webhook ${id}`}
                              title="同步 Webhook"
                              disabled={syncingWebhookId === id}
                              onClick={() => void handleSyncWebhook(item, id)}
                            >
                              <Webhook className={`size-3.5 ${syncingWebhookId === id ? "animate-pulse" : ""}`} />
                            </Button>
                          )}
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`编辑 ${id}`}
                            onClick={() => {
                              setEditing(item)
                              setFormOpen(true)
                            }}
                          >
                            <Pencil className="size-3.5" />
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`删除 ${id}`}
                            className="text-muted-foreground hover:text-status-danger"
                            onClick={() => setDeleting(item)}
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      </TableCell>
                    )}
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}

      {formOpen && (
        <RepoConnFormDialog
          key={editing?.name ?? projectId}
          projectId={projectId}
          purpose="general"
          onClose={() => setFormOpen(false)}
          editing={editing}
        />
      )}

      {deleting && (
        <DeleteRepoConnDialog
          projectId={projectId}
          conn={deleting}
          open={Boolean(deleting)}
          onOpenChange={(open) => {
            if (!open) setDeleting(undefined)
          }}
        />
      )}
    </div>
  )
}
