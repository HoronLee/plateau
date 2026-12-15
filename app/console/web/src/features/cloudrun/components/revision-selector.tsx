import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"

import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import type { RevisionHistory } from "../api"
import { revisionName } from "../service-model"
import { RevisionPagination } from "./traffic-drawer"

interface RevisionSelectorProps {
  history: RevisionHistory
  revisionId?: string
  onChange: (revisionId?: string) => void
  scope: "events" | "logs"
}

export function RevisionSelector({ history, revisionId, onChange, scope }: RevisionSelectorProps) {
  const { query, revisions, serviceName } = history
  const selected = revisionName(serviceName, revisionId)
  const events = scope === "events"
  const valid = selected || (events && revisionId === "@none")
  const value = revisionId === undefined ? "@default" : valid ? revisionId : ""
  return (
    <>
      <Select value={value} onValueChange={(id) => onChange(id === "@default" ? undefined : id)}>
        <SelectTrigger aria-label="版本" className="min-w-0 max-w-full">
          <SelectValue placeholder="选择版本" />
        </SelectTrigger>
        <SelectContent position="popper" className="max-w-[90vw]">
          <SelectItem value="@default">{events ? "全部版本" : "最新版本"}</SelectItem>
          {events && <SelectItem value="@none">未创建版本</SelectItem>}
          {selected && !revisions.has(selected) && <SelectItem value={value}>{value}</SelectItem>}
          {Array.from(revisions.keys(), (name) => {
            const id = RevisionName.parse(name).revision
            return <SelectItem key={name} value={id}>{id}</SelectItem>
          })}
        </SelectContent>
      </Select>
      <RevisionPagination query={query} />
    </>
  )
}
