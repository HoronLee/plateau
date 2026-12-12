import { useState } from "react"
import { RefreshCw } from "lucide-react"

import { StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { formatDateTime } from "@/lib/resource-names"
import { useServiceEvents } from "../api"
import { RequestError } from "./status-badges"

export function ServiceEvents({ serviceName }: { serviceName: string }) {
  const [level, setLevel] = useState("all")
  const query = useServiceEvents(serviceName)
  const events = query.data?.events?.filter((event) => level === "all" || event.type === level)
  return (
    <section className="space-y-4">
      <div className="flex items-center gap-3">
        <Select value={level} onValueChange={setLevel}>
          <SelectTrigger aria-label="事件级别"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">全部级别</SelectItem>
            <SelectItem value="Warning">警告</SelectItem>
            <SelectItem value="Normal">正常</SelectItem>
          </SelectContent>
        </Select>
        <Button variant="outline" size="icon" title="刷新事件" aria-label="刷新事件"
          disabled={query.isFetching} onClick={() => void query.refetch()}><RefreshCw /></Button>
      </div>
      {query.isError && <RequestError error={query.error} retry={query.refetch} />}
      {query.isPending && <p role="status">正在加载事件…</p>}
      {query.isSuccess && !events?.length && <p className="text-sm text-muted-foreground">暂无匹配的事件。</p>}
      <ol className="divide-y divide-border text-sm">
        {events?.map((event) => (
          <li key={event.uid} className="space-y-2 py-4">
            <div className="flex flex-wrap items-center gap-2">
              {event.type === "Warning" ? <StatusIndicator tone="warning" label="警告" /> : <StatusIndicator tone="neutral" label="正常" />}
              <strong className="font-medium break-all">{event.reason}</strong>
              <code className="break-all">{event.involvedKind} / {event.involvedName}</code>
              <span className="text-muted-foreground">{event.count ?? 1} 次</span>
              <time className="ml-auto text-[13px] text-muted-foreground">{formatDateTime(event.lastTime)}</time>
            </div>
            <p className="whitespace-pre-wrap [overflow-wrap:anywhere]">{event.message}</p>
          </li>
        ))}
      </ol>
    </section>
  )
}
