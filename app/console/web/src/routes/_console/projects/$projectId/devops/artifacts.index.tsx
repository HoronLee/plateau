import { createFileRoute } from "@tanstack/react-router"
import {
  applyCursorPage,
  createCursorPagination,
  currentCursorToken,
  hasPrevCursorPage,
  nextCursorPage,
  prevCursorPage,
} from "@servora/proto-utils/crud"
import { ExternalLink, Package, RefreshCw, Search } from "lucide-react"
import { useEffect, useState } from "react"

import { PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useArtifactRepos } from "@/features/devops/api"
import { ProjectArtifactRepoTable } from "@/features/devops/components/artifact-list"
import { toRepoWebUrl } from "@/features/devops/model"

export const Route = createFileRoute("/_console/projects/$projectId/devops/artifacts/")({
  validateSearch: (search): { q?: string } => ({
    q: typeof search.q === "string" && search.q.trim() ? search.q.trim() : undefined,
  }),
  component: ProjectArtifactsPage,
})

function ProjectArtifactsPage() {
  const { projectId } = Route.useParams()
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
    <ProjectArtifactsContent
      key={`${projectId}|${q ?? ""}`}
      projectId={projectId}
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

function ProjectArtifactsContent({
  projectId,
  queryText,
  draft,
  onDraftChange,
  onSubmit,
}: {
  projectId: string
  queryText?: string
  draft: string
  onDraftChange: (value: string) => void
  onSubmit: () => void
}) {
  const [cursor, setCursor] = useState(() => createCursorPagination(25))
  const query = useArtifactRepos(projectId, {
    query: queryText,
    pageSize: cursor.pageSize,
    pageToken: currentCursorToken(cursor),
  })

  const hasPrevious = hasPrevCursorPage(cursor)
  const hasNext = query.isSuccess && Boolean(query.data.nextPageToken)
  const registryHref = toRepoWebUrl(query.data?.registryUrl)

  function handleNextPage() {
    if (!query.data?.nextPageToken) return
    const { state } = applyCursorPage(cursor, {
      itemCount: query.data.repos.length,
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
            {registryHref && (
              <Button asChild variant="outline" size="sm">
                <a href={registryHref} target="_blank" rel="noopener noreferrer">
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
            aria-label="筛选制品仓库"
            placeholder="筛选仓库、应用、标签或摘要"
            className="pl-8"
          />
        </div>
        {query.isSuccess && (
          <p className="text-[13px] text-muted-foreground">
            共 {query.data.repos.length} 个仓库
          </p>
        )}
      </form>

      {query.data?.registryDegraded && (
        <p role="status" className="rounded-md bg-status-warning-bg px-3 py-2 text-sm text-status-warning">
          镜像库暂不可达，当前仅展示已记录的构建制品。
        </p>
      )}

      {query.isError ? (
        <RequestError error={query.error} retry={query.refetch} />
      ) : query.isPending ? (
        <p role="status" className="py-10 text-center text-sm text-muted-foreground">
          正在加载制品仓库…
        </p>
      ) : query.data.repos.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center">
          <Package className="size-8 text-muted-foreground/70" aria-hidden="true" />
          <h2 className="mt-3 text-[15px] font-medium text-foreground">
            {queryText ? "没有匹配的制品仓库" : "暂无制品仓库"}
          </h2>
          <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
            {queryText
              ? "请调整筛选关键词。"
              : "应用完成镜像构建推送后，将自动汇聚在此处。"}
          </p>
        </div>
      ) : (
        <ProjectArtifactRepoTable projectId={projectId} repos={query.data.repos} />
      )}

      {(hasPrevious || hasNext) && (
        <nav aria-label="制品仓库分页" className="flex items-center justify-end gap-3">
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
