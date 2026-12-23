import { createFileRoute } from "@tanstack/react-router"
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
import type { RepoConnection } from "@plateau/api/plateau/devops/v1"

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
import { useDevOpsWriter, useRepoConnections } from "@/features/devops/api"
import {
  DeleteRepoConnectionDialog,
  RepoConnectionFormDialog,
} from "@/features/devops/components/repo-connection-dialogs"
import {
  extractRepoConnectionId,
  filterRepoConnections,
  providerDisplayLabel,
  resourceHealthStatus,
  toRepoWebUrl,
} from "@/features/devops/model"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/repositories"
)({
  component: DevOpsRepositoriesPage,
})

function DevOpsRepositoriesPage() {
  const { projectId } = Route.useParams()
  const reposQuery = useRepoConnections(projectId)
  const writer = useDevOpsWriter(projectId)

  const [keyword, setKeyword] = useState("")
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<RepoConnection | undefined>()
  const [deleting, setDeleting] = useState<RepoConnection | undefined>()

  const rows = useMemo(
    () => filterRepoConnections(reposQuery.data ?? [], keyword),
    [reposQuery.data, keyword]
  )

  const webhookUrl = reposQuery.data?.[0]?.webhookUrl

  return (
    <div className="space-y-4">
      <PageHeader
        title="仓库连接"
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
            onChange={(e) => setKeyword(e.target.value)}
            placeholder="筛选连接 ID、名称或仓库地址"
            className="pl-8"
          />
        </div>
        <p className="text-[13px] text-muted-foreground">
          共 {rows.length} 项
        </p>
      </div>

      {reposQuery.isError ? (
        <div className="rounded-lg border border-border bg-card p-6 text-center text-[14px] text-status-danger">
          {resolveConsoleError(reposQuery.error).message}
        </div>
      ) : reposQuery.isPending ? (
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
          <Table>
            <TableHeader className="bg-muted/60">
              <TableRow>
                <TableHead>状态</TableHead>
                <TableHead>连接</TableHead>
                <TableHead>仓库地址</TableHead>
                <TableHead>托管平台与凭据</TableHead>
                <TableHead>关联应用</TableHead>
                {writer.writable && <TableHead className="text-right">操作</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((item) => {
                const id = extractRepoConnectionId(item.name)
                const health = resourceHealthStatus(item.conditions, item.reconciling)
                const refs = item.referencedBy ?? []
                const webUrl = toRepoWebUrl(item.repoUrl)
                return (
                  <TableRow key={id}>
                    <TableCell>
                      <div className="space-y-0.5">
                        <StatusIndicator tone={health.tone} label={health.label} />
                        {health.tone === "danger" && health.detail && (
                          <p className="max-w-[220px] truncate text-[12px] text-status-danger" title={health.detail}>
                            {health.detail}
                          </p>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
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
                        <div className="font-mono text-[12px] text-muted-foreground">{id}</div>
                      )}
                    </TableCell>
                    <TableCell className="max-w-[340px]">
                      <CopyableCode
                        value={item.repoUrl ?? ""}
                        className="max-w-full"
                      />
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-1.5 text-[12px]">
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
                            <span>Webhook</span>
                          </span>
                        )}
                        {!item.hasToken && !item.hasWebhookSecret && (
                          <span className="text-muted-foreground">公开</span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      {refs.length > 0 ? (
                        <div className="flex flex-wrap gap-1">
                          {refs.map((appName) => (
                            <span
                              key={appName}
                              className="rounded-sm border border-border bg-muted/60 px-1.5 py-0.5 font-mono text-[12px] text-foreground"
                            >
                              {appName}
                            </span>
                          ))}
                        </div>
                      ) : (
                        <span className="text-[13px] text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    {writer.writable && (
                      <TableCell className="text-right">
                        <div className="inline-flex items-center justify-end gap-1">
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
        <RepoConnectionFormDialog
          projectId={projectId}
          open={formOpen}
          onOpenChange={setFormOpen}
          editing={editing}
        />
      )}

      {deleting && (
        <DeleteRepoConnectionDialog
          projectId={projectId}
          connection={deleting}
          open={Boolean(deleting)}
          onOpenChange={(open) => {
            if (!open) setDeleting(undefined)
          }}
        />
      )}
    </div>
  )
}
