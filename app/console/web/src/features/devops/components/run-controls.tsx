import { Check, ChevronDown, GitBranch, RefreshCw } from "lucide-react"
import { useState, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { pipelineRunStateMeta } from "../model"
import { runStates, type RunFilters } from "../run-filters"

export function RunRefresh({ refreshing, onRefresh }: { refreshing: boolean; onRefresh: () => void }) {
  return (
    <Button variant="outline" disabled={refreshing} onClick={onRefresh}>
      <RefreshCw className={refreshing ? "motion-safe:animate-spin" : undefined} />刷新
    </Button>
  )
}

function RefFilter({ value, branches, onChange }: {
  value?: string
  branches: ReadonlySet<string>
  onChange: (ref?: string) => void
}) {
  const [draft, setDraft] = useState(value ?? "")
  const ref = draft.trim() || undefined
  function select(next?: string) {
    setDraft(next ?? "")
    if (next !== value) onChange(next)
  }

  return (
    <form className="relative flex w-full items-center sm:w-56" onSubmit={(event) => {
      event.preventDefault()
      select(ref)
    }}>
      <GitBranch className="pointer-events-none absolute left-2.5 size-4 text-muted-foreground" />
      <Input value={draft} className="pr-16 pl-8" placeholder="全部分支" aria-label="分支或引用"
        onChange={(event) => setDraft(event.target.value)} />
      <div className="absolute right-0 flex items-center">
        {ref !== value && (
          <Button type="submit" size="icon-sm" variant="ghost" aria-label="应用分支筛选" title="应用分支筛选">
            <Check />
          </Button>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button type="button" size="icon" variant="ghost" aria-label="选择分支或引用"><ChevronDown /></Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-56 max-w-[calc(100vw-2rem)]">
            <DropdownMenuRadioGroup value={value ?? ""} onValueChange={(next) => select(next || undefined)}>
              <DropdownMenuRadioItem value="">全部分支</DropdownMenuRadioItem>
              {Array.from(branches, (branch) => (
                <DropdownMenuRadioItem key={branch} value={branch} className="font-mono text-[13px] wrap-anywhere">
                  {branch}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </form>
  )
}

export function RunControls({ label, value, options, onSelect, branches, filters, onFilter, onReset, children }: {
  label: string
  value?: string
  options: ReadonlyMap<string, string>
  onSelect: (value?: string) => void
  branches: ReadonlySet<string>
  filters: RunFilters
  onFilter: (patch: RunFilters) => void
  onReset: () => void
  children?: ReactNode
}) {
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <Select value={value ?? "__all__"} onValueChange={(next) => onSelect(next === "__all__" ? undefined : next)}>
        <SelectTrigger aria-label={label} className="w-full min-w-0 sm:w-56">
          <SelectValue><span className="truncate">{value ? options.get(value) || value : `全部${label}`}</span></SelectValue>
        </SelectTrigger>
        <SelectContent className="max-w-[calc(100vw-2rem)]">
          <SelectItem value="__all__">全部{label}</SelectItem>
          {value && !options.has(value) && <SelectItem value={value}>{value}</SelectItem>}
          {Array.from(options, ([id, name]) => (
            <SelectItem key={id} value={id} className="wrap-anywhere">{name}</SelectItem>
          ))}
        </SelectContent>
      </Select>
      <RefFilter key={filters.ref} value={filters.ref} branches={branches} onChange={(ref) => onFilter({ ref })} />
      <Select value={filters.state ?? "__all__"}
        onValueChange={(next) => onFilter({ state: runStates.find((state) => state === next) })}>
        <SelectTrigger aria-label="执行状态" className="w-32"><SelectValue /></SelectTrigger>
        <SelectContent>
          <SelectItem value="__all__">全部状态</SelectItem>
          {runStates.map((state) => (
            <SelectItem key={state} value={state}>{pipelineRunStateMeta(state).label}</SelectItem>
          ))}
        </SelectContent>
      </Select>
      {(value || filters.state || filters.ref) && <Button variant="ghost" onClick={onReset}>重置筛选</Button>}
      {children}
    </div>
  )
}
