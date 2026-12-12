import { useEffect, useState } from "react"
import { RefreshCw } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useRevisions } from "../api"
import { revisionLogTarget } from "../revision-log-stream"
import { RequestError } from "./status-badges"

type RevisionLogTerminalProps = {
  serviceName: string
  revisionId?: string
  onRevisionChange: (revisionId?: string) => void
}

export default function RevisionLogTerminal({ serviceName, revisionId, onRevisionChange }: RevisionLogTerminalProps) {
  const revisions = useRevisions(serviceName)
  const { name, listed, ids } = revisionLogTarget(serviceName, revisions.data?.pages, revisionId)
  const [view, setView] = useState<typeof import("./log-terminal-view") | "failed">()

  useEffect(() => {
    if (view) return
    let cancelled = false
    void import("./log-terminal-view").then(
      (module) => { if (!cancelled) setView(module) },
      () => { if (!cancelled) setView("failed") }
    )
    return () => { cancelled = true }
  }, [view])

  if (revisions.isPending) return <p role="status">正在读取版本…</p>

  return (
    <section aria-label="版本日志" className="min-w-0 space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span>版本</span>
        <Select
          value={revisionId === undefined ? "@latest" : name ? revisionId : ""}
          onValueChange={(id) => onRevisionChange(id === "@latest" ? undefined : id)}
          disabled={!ids.length && !name}
        >
          <SelectTrigger aria-label="版本" className="min-w-0 max-w-full rounded-md font-mono text-[13px]">
            <SelectValue placeholder="选择版本" />
          </SelectTrigger>
          <SelectContent position="popper" className="max-w-[90vw]">
            {ids.length > 0 && <SelectItem value="@latest">最新 · {ids[0]}</SelectItem>}
            {name && revisionId && !listed && <SelectItem value={revisionId}>{revisionId}</SelectItem>}
            {ids.map((id) => <SelectItem key={id} value={id}>{id}</SelectItem>)}
          </SelectContent>
        </Select>
        {revisions.hasNextPage && !revisions.isFetchNextPageError && (
          <Button variant="ghost" disabled={revisions.isFetching} onClick={() => void revisions.fetchNextPage()}>
            加载更多版本
          </Button>
        )}
        <Button
          size="icon" variant="ghost" title="刷新版本" aria-label="刷新版本"
          disabled={revisions.isFetching} onClick={() => void revisions.refetch()}
        >
          <RefreshCw />
        </Button>
      </div>
      {revisions.isError && (
        <RequestError error={revisions.error} retry={() => void (
          revisions.isFetchNextPageError ? revisions.fetchNextPage() : revisions.refetch()
        )} />
      )}
      {!name ? (
        revisionId !== undefined ? <p role="alert">版本无效，请重新选择。</p> :
          !revisions.isError && <p className="text-muted-foreground">暂无版本</p>
      ) : view === "failed" ? (
        <div role="alert" className="flex items-center gap-2 text-status-danger">
          日志终端加载失败。
          <Button variant="outline" onClick={() => setView(undefined)}><RefreshCw />重试</Button>
        </div>
      ) : view ? (
        <view.LogTerminalView key={name} name={name} listed={listed} />
      ) : <p role="status">正在加载日志终端…</p>}
    </section>
  )
}
