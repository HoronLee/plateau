import { useState } from "react"
import { RefreshCw } from "lucide-react"
import type { Service } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"

import { StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { formatDateTime } from "@/lib/resource-names"
import { useRevisionHistory, useServiceEvents } from "../api"
import { eventFilter, eventSummary, isTemporaryReadError } from "../service-model"
import { RevisionSelector } from "./revision-selector"
import { RequestError } from "./status-badges"

interface ServiceEventsProps {
  service: Service
  revisionId?: string
  onRevisionChange: (revisionId?: string) => void
}

export function ServiceEvents({ service, revisionId, onRevisionChange }: ServiceEventsProps) {
  const [level, setLevel] = useState("all")
  const history = useRevisionHistory(service.name!)
  const filter = eventFilter(service.name!, revisionId, level)
  const query = useServiceEvents(service.name!, filter)
  const events = query.isError && !isTemporaryReadError(query.error) ? undefined :
    query.data?.pages.flatMap((page) => page.events ?? [])
  const loadMore = () => void query.fetchNextPage({ cancelRefetch: false })
  return (
    <section className="min-w-0 space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <RevisionSelector history={history} revisionId={revisionId} scope="events" onChange={onRevisionChange} />
        <Select value={level} onValueChange={setLevel}>
          <SelectTrigger aria-label="事件级别"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部级别</SelectItem>
            <SelectItem value="Warning">警告</SelectItem>
            <SelectItem value="Normal">正常</SelectItem>
          </SelectContent>
        </Select>
        {(revisionId !== undefined || level !== "all") && (
          <Button variant="ghost" onClick={() => {
            setLevel("all")
            if (revisionId !== undefined) onRevisionChange(undefined)
          }}>清空筛选</Button>
        )}
        <Button variant="outline" size="icon" title="刷新事件" aria-label="刷新事件"
          disabled={query.isFetching || filter === null} onClick={() => void query.refetch()}><RefreshCw /></Button>
      </div>
      {filter === null ? <p role="alert">版本无效，请重新选择。</p> : query.isPending && <p role="status">正在加载事件…</p>}
      {query.isSuccess && !events?.length && <p className="text-sm text-muted-foreground">暂无匹配的事件。</p>}
      <ol className="divide-y divide-border text-sm">
        {events?.map((event) => {
          const id = RevisionName.tryParse(event.revision ?? "")?.revision
          return (
            <li key={event.uid} className="min-w-0 space-y-2 py-4">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                {event.type === "Warning" ? <StatusIndicator tone="warning" label="警告" /> : <StatusIndicator tone="neutral" label="正常" />}
                {event.internalProbe && <span>平台就绪检查</span>}
                {id ? <code className="break-all">{id}</code> : event.revisionNotCreated && <span>未创建版本</span>}
                <span className="text-muted-foreground">{event.count ?? 1} 次</span>
                <div className="ml-auto text-[13px] text-muted-foreground">
                  {event.firstTime && event.firstTime !== event.lastTime && <><time>{formatDateTime(event.firstTime)}</time> 至 </>}
                  <time>{formatDateTime(event.lastTime)}</time>
                </div>
              </div>
              <p className="[overflow-wrap:anywhere]">{eventSummary(event)}</p>
              <details className="space-y-2 text-[13px] text-muted-foreground">
                <summary className="cursor-pointer">技术详情</summary>
                <p className="break-all">{event.reason} {event.involvedKind} {event.involvedName}</p>
                {event.internalProbe && <p>此处的探测地址和端口由平台使用，无需将应用端口改成该端口。</p>}
                {event.message && <p className="whitespace-pre-wrap [overflow-wrap:anywhere]">{event.message}</p>}
              </details>
            </li>
          )
        })}
      </ol>
      {query.isError && <RequestError error={query.error}
        retry={query.isFetchNextPageError && events ? loadMore : query.refetch} />}
      {events && query.hasNextPage && !query.isFetchNextPageError && (
        <Button variant="outline" disabled={query.isFetching} onClick={loadMore}>
          {query.isFetchingNextPage ? "正在加载…" : "加载更多事件"}
        </Button>
      )}
    </section>
  )
}
