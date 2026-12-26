import { createFileRoute, Link } from "@tanstack/react-router"
import {
  applyCursorPage,
  createCursorPagination,
  currentCursorToken,
  hasPrevCursorPage,
  nextCursorPage,
  prevCursorPage,
} from "@servora/proto-utils/crud"
import { ExternalLink, Info, Package, RefreshCw, Search } from "lucide-react"
import { useEffect, useState } from "react"

import { CopyableCode, PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useApplication, useApplicationArtifacts } from "@/features/devops/api"
import { ApplicationArtifactTable } from "@/features/devops/components/artifact-list"
import { toRepoWebUrl } from "@/features/devops/model"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/applications/$applicationId/artifacts"
)({
  validateSearch: (search): { q?: string } => ({
    q: typeof search.q === "string" && search.q.trim() ? search.q.trim() : undefined,
  }),
  component: ApplicationArtifactsPage,
})

function ApplicationArtifactsPage() {
  const { projectId, applicationId } = Route.useParams()
  const { q } = Route.useSearch()
  const navigate = Route.useNavigate()
  const [draft, setDraft] = useState(q ?? "")

  useEffect(() => {
    setDraft(q ?? "")
  }, [q])

  useEffect(() => {
    const trimmed = draft.trim() || undefined
    if (trimmed === q) return
    const timer = window.setTimeout(() => {
      void navigate({ search: { q: trimmed }, replace: true })
    }, 250)
    return () => window.clearTimeout(timer)
  }, [draft, navigate, q])

  return (
    <ApplicationArtifactsContent
      key={`${projectId}|${applicationId}|${q ?? ""}`}
      projectId={projectId}
      applicationId={applicationId}
      queryText={q}
      draft={draft}
      onDraftChange={setDraft}
      onSubmit={() => {
        const trimmed = draft.trim() || undefined
        if (trimmed !== q) {
          void navigate({ search: { q: trimmed }, replace: true })
        }
      }}
    />
  )
}

function ApplicationArtifactsContent({
  projectId,
  applicationId,
  queryText,
  draft,
  onDraftChange,
  onSubmit,
}: {
  projectId: string
  applicationId: string
  queryText?: string
  draft: string
  onDraftChange: (value: string) => void
  onSubmit: () => void
}) {
  const [cursor, setCursor] = useState(() => createCursorPagination(25))
  const appQuery = useApplication(projectId, applicationId)
  const query = useApplicationArtifacts(projectId, applicationId, {
    query: queryText,
    pageSize: cursor.pageSize,
    pageToken: currentCursorToken(cursor),
  })

  const hasPrevious = hasPrevCursorPage(cursor)
  const hasNext = query.isSuccess && Boolean(query.data.nextPageToken)
  const repo = query.data?.repo || appQuery.data?.artifact?.repo || ""
  const webUrl = toRepoWebUrl(query.data?.registryWebUrl)

  function handleNextPage() {
    if (!query.data?.nextPageToken) return
    const { state } = applyCursorPage(cursor, {
      itemCount: query.data.artifacts.length,
      nextPageToken: query.data.nextPageToken,
    })
    const next = nextCursorPage(state)
    if (next) setCursor(next)
  }

  return (
    <div className="min-w-0 space-y-4">
      <PageHeader
        title="制品"
        action={
          <div className="flex items-center gap-2">
            {webUrl && (
              <Button asChild variant="outline" size="sm">
                <a href={webUrl} target="_blank" rel="noopener noreferrer">
                  <ExternalLink className="size-3.5" aria-hidden="true" />
                  打开镜像库
                </a>
              </Button>
            )}
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={query.isFetching}
              onClick={() => void query.refetch()}
            >
              <RefreshCw className={query.isFetching ? "animate-spin" : undefined} aria-hidden="true" />
              刷新
            </Button>
          </div>
        }
      />

      {repo && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-card px-4 py-2.5 text-[13px]">
          <Package className="size-4 shrink-0 text-brand" aria-hidden="true" />
          <span className="font-medium text-foreground">镜像仓库</span>
          <CopyableCode value={repo} className="max-w-full" />
        </div>
      )}

      {query.data?.registryExternal && (
        <p role="status" className="flex items-center gap-2 rounded-md border border-border bg-muted/60 px-3 py-2 text-sm text-muted-foreground">
          <Info className="size-4 shrink-0" aria-hidden="true" />
          <span>当前使用外部镜像库，仅展示平台构建产出的制品记录。</span>
        </p>
      )}

      {query.data?.registryDegraded && (
        <p role="status" className="rounded-md bg-status-warning-bg px-3 py-2 text-sm text-status-warning">
          镜像库暂不可达，当前仅展示已记录的构建制品。
        </p>
      )}

      <form
        className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"
        onSubmit={(event) => {
          event.preventDefault()
          onSubmit()
        }}
      >
        <div className="relative w-full sm:max-w-sm">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={draft}
            onChange={(e) => onDraftChange(e.target.value)}
            aria-label="筛选制品版本"
            placeholder="筛选标签、摘要、分支或提交"
            className="pl-8"
          />
        </div>
        {query.isSuccess && (
          <p className="text-[13px] text-muted-foreground">
            共 {query.data.artifacts.length} 个版本
          </p>
        )}
      </form>

      {query.isError ? (
        <RequestError error={query.error} retry={query.refetch} />
      ) : query.isPending ? (
        <p role="status" className="py-10 text-center text-sm text-muted-foreground">
          正在加载制品列表…
        </p>
      ) : query.data.artifacts.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center">
          <Package className="size-8 text-muted-foreground/70" aria-hidden="true" />
          <h2 className="mt-3 text-[15px] font-medium text-foreground">
            {queryText ? "没有匹配的制品版本" : "暂无制品版本"}
          </h2>
          <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
            {queryText
              ? "请调整筛选条件。"
              : "触发构建流水线推送镜像后，将按不可变摘要展示在此处。"}
          </p>
          {!queryText && appQuery.data?.source?.connRef && (
            <Button asChild variant="outline" size="sm" className="mt-4">
              <Link
                to="/projects/$projectId/devops/applications/$applicationId/pipelines"
                params={{ projectId, applicationId }}
              >
                前往流水线
              </Link>
            </Button>
          )}
        </div>
      ) : (
        <ApplicationArtifactTable
          projectId={projectId}
          applicationId={applicationId}
          repo={repo}
          registryWebUrl={webUrl}
          artifacts={query.data.artifacts}
        />
      )}

      {(hasPrevious || hasNext) && (
        <nav aria-label="制品分页" className="flex items-center justify-end gap-3">
          <Button
            type="button"
            variant="outline"
            disabled={!hasPrevious}
            onClick={() => setCursor((current) => prevCursorPage(current) ?? current)}
          >
            上一页
          </Button>
          <span className="text-[13px] text-muted-foreground">
            第 {cursor.currentPageIndex + 1} 页
          </span>
          <Button
            type="button"
            variant="outline"
            disabled={!hasNext || query.isFetching}
            onClick={handleNextPage}
          >
            下一页
          </Button>
        </nav>
      )}
    </div>
  )
}
