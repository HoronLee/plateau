import { useId, useMemo, useRef, useState, type FormEvent } from "react"
import { Plus, Trash2 } from "lucide-react"
import { toast } from "sonner"
import type {
  Revision,
  Service,
  TrafficTarget,
  TrafficTargetStatus,
  UpdateServiceRequest,
} from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { Button } from "@/components/ui/button"
import {
  Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import {
  Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle,
} from "@/components/ui/sheet"
import { useRevisions, useServiceWriter, type RevisionHistory } from "../api"
import { desiredTraffic, planTraffic, revisionOptions, rollbackTraffic, trafficByRevision } from "../traffic"
import { Endpoint, RequestError } from "./status-badges"

type TrafficProps = { service: Service; writable: boolean; onClose: () => void }

function useTrafficChange({ service, writable, onClose }: TrafficProps) {
  const [snapshot] = useState(service)
  const [busy, setBusy] = useState(false)
  const opener = useRef<Element | null>(null)
  const parts = ServiceName.parse(snapshot.name!)
  const writer = useServiceWriter(parts.project)
  const canSubmit = writable && writer.writable && !busy && service.name === snapshot.name

  async function submit(request: UpdateServiceRequest, message: string) {
    if (!canSubmit) return
    setBusy(true)
    try {
      await writer.update(request)
    } catch {
      setBusy(false)
      return
    }
    toast.success(message)
    onClose()
  }

  const focus = {
    onOpenAutoFocus() {
      opener.current = document.activeElement
    },
    onCloseAutoFocus(event: Event) {
      if (opener.current instanceof HTMLElement) {
        event.preventDefault()
        opener.current.focus()
      }
    },
  }
  return { snapshot, parts, busy, canSubmit, submit, focus }
}

export function RevisionPagination({ query }: { query: RevisionHistory["query"] }) {
  if (query.isPending) return <p role="status" className="py-3 text-muted-foreground">正在加载版本…</p>
  if (query.isError) {
    return <RequestError error={query.error} retry={() => {
      if (query.isFetchNextPageError) void query.fetchNextPage({ cancelRefetch: false })
      else void query.refetch()
    }} />
  }
  if (!query.hasNextPage) return null
  return (
    <Button type="button" variant="outline" disabled={query.isFetching}
      onClick={() => void query.fetchNextPage({ cancelRefetch: false })}>
      {query.isFetchingNextPage ? "正在加载…" : "加载更多版本"}
    </Button>
  )
}

export function TagEndpoints({ tags, internal }: { tags: TrafficTargetStatus[]; internal: boolean }) {
  return tags.map(({ tag, uri }) => (
    <div key={tag} className="flex min-w-0 flex-wrap items-center gap-1.5 py-0.5">
      <code className="text-[13px]">{tag}</code>
      <Endpoint uri={uri} internal={internal} />
    </div>
  ))
}

export function TrafficDrawer(props: TrafficProps) {
  const { snapshot, parts, busy, canSubmit, submit, focus } = useTrafficChange(props)
  const query = useRevisions(snapshot.name!)
  const [rows, setRows] = useState(() => desiredTraffic(snapshot).map((target, id) => ({ id, target })))
  const nextId = useRef(rows.length)
  const formId = useId()
  const revisions = useMemo(() => revisionOptions(snapshot, query.data?.pages), [snapshot, query.data])
  const options = Array.from(revisions.keys(), (name) => (
    <SelectItem key={name} value={name} className="break-all">
      固定版本 · {RevisionName.parse(name).revision}
    </SelectItem>
  ))
  const actual = trafficByRevision(snapshot)
  const { total, issue, request } = planTraffic(snapshot, rows.map(({ target }) => target))

  function edit(id: number, patch: TrafficTarget) {
    setRows((current) => current.map((row) => row.id === id
      ? { id, target: { ...row.target, ...patch } } : row))
  }

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (issue) {
      event.currentTarget.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
      return
    }
    if (request) void submit(request, "已提交流量分配")
  }

  return (
    <Sheet open onOpenChange={(open) => { if (!open && !busy) props.onClose() }}>
      <SheetContent {...focus} showCloseButton={!busy} className="gap-0 data-[side=right]:w-full sm:max-w-2xl">
        <SheetHeader className="border-b pr-12">
          <SheetTitle>流量</SheetTitle>
          <SheetDescription className="break-all">{parts.service} · {parts.location}</SheetDescription>
        </SheetHeader>
        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-4">
          <section className="space-y-3">
            <h3 className="font-medium">期望流量</h3>
            <form id={formId} noValidate onSubmit={save} className="space-y-3">
              {rows.map(({ id, target }, index) => {
                const error = issue?.index === index ? issue : undefined
                const errorId = `${formId}-${id}`
                return (
                  <fieldset key={id} disabled={!canSubmit} className="min-w-0 space-y-1 border-b pb-3">
                    <legend className="sr-only">流量目标 {index + 1}</legend>
                    <div className="grid grid-cols-[5.5rem_minmax(0,1fr)_auto] items-end gap-2 sm:grid-cols-[minmax(0,1fr)_5.5rem_9rem_auto]">
                      <label className="col-span-full grid min-w-0 gap-1 text-[13px] sm:col-span-1">
                        <span>目标版本</span>
                        <Select disabled={!canSubmit} value={target.latestRevision ? "latest" : target.revision ?? ""}
                          onValueChange={(value) => edit(id, {
                            latestRevision: value === "latest" ? true : undefined,
                            revision: value === "latest" ? undefined : value,
                          })}>
                          <SelectTrigger className="w-full" aria-label={`目标版本 ${index + 1}`}
                            aria-invalid={error?.field === "revision"} aria-describedby={error?.field === "revision" ? errorId : undefined}>
                            <SelectValue placeholder="选择版本" />
                          </SelectTrigger>
                          <SelectContent position="popper" className="max-w-[calc(100vw-2rem)]">
                            <SelectItem value="latest">跟随最新版本</SelectItem>
                            {options}
                          </SelectContent>
                        </Select>
                      </label>
                      <label className="grid gap-1 text-[13px]">
                        <span>比例 %</span>
                        <Input type="number" min={0} max={100} step={1} inputMode="numeric"
                          value={Number.isNaN(target.percent) ? "" : target.percent}
                          aria-invalid={error?.field === "percent"} aria-describedby={error?.field === "percent" ? errorId : undefined}
                          onChange={(event) => edit(id, { percent: event.target.valueAsNumber })} />
                      </label>
                      <label className="grid min-w-0 gap-1 text-[13px]">
                        <span>Tag</span>
                        <Input placeholder="选填，最多 15 位" autoCapitalize="none" spellCheck={false} value={target.tag ?? ""}
                          aria-invalid={error?.field === "tag"} aria-describedby={error?.field === "tag" ? errorId : undefined}
                          onChange={(event) => edit(id, { tag: event.target.value })} />
                      </label>
                      <Button type="button" variant="ghost" size="icon" disabled={rows.length === 1}
                        title="移除目标" aria-label={`移除目标 ${index + 1}`}
                        onClick={() => setRows((current) => current.filter((row) => row.id !== id))}>
                        <Trash2 />
                      </Button>
                    </div>
                    {error && <p id={errorId} role="alert" className="break-all text-[13px] text-status-danger">{error.message}</p>}
                  </fieldset>
                )
              })}
            </form>
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" variant="outline" disabled={!canSubmit} onClick={() => {
                const id = nextId.current++
                setRows((current) => [...current, { id, target: { percent: 0 } }])
              }}><Plus />添加目标</Button>
              <RevisionPagination query={query} />
            </div>
          </section>
          <section>
            <h3 className="font-medium">实际流量</h3>
            {actual.size === 0 && <p className="mt-2 text-muted-foreground">暂无分配结果</p>}
            <ul className="divide-y divide-border">
              {Array.from(actual, ([name, { percent, tags }]) => (
                <li key={name} className="space-y-1 py-2">
                  <div className="flex items-center justify-between gap-2">
                    <code className="break-all text-[13px]">{RevisionName.tryParse(name)?.revision ?? "尚未分配版本"}</code>
                    <span>{percent}%</span>
                  </div>
                  <TagEndpoints tags={tags} internal={snapshot.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"} />
                </li>
              ))}
            </ul>
          </section>
        </div>
        <SheetFooter className="flex-row flex-wrap items-center justify-end border-t">
          <span aria-live="polite" className="mr-auto text-[13px]">
            {Number.isFinite(total) ? `合计 ${total}%` : "比例未填完"}
          </span>
          <Button type="button" variant="outline" disabled={busy} onClick={props.onClose}>取消</Button>
          <Button type="submit" form={formId} disabled={!canSubmit || (!issue && !request)}>
            {busy ? "正在保存…" : "保存流量"}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}

export function RollbackDialog({ revision, ...props }: TrafficProps & { revision: Revision }) {
  const { snapshot, parts, busy, canSubmit, submit, focus } = useTrafficChange(props)
  const targets = rollbackTraffic(snapshot, revision)
  const plan = targets && planTraffic(snapshot, targets)
  const request = plan?.request
  const previews = targets?.slice(1)
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) props.onClose() }}>
      <DialogContent {...focus} showCloseButton={!busy} className="max-h-[90dvh] overflow-y-auto sm:max-w-md">
        <DialogHeader>
          <DialogTitle>回滚流量</DialogTitle>
          <DialogDescription className="break-all">
            {parts.location} · {parts.service} 的 100% 流量将固定到 <code>{RevisionName.parse(revision.name!).revision}</code>，不再跟随最新版本。
          </DialogDescription>
        </DialogHeader>
        <p>目标版本使用部署时的配置和凭据，不覆盖当前部署模板。</p>
        {previews && previews.length > 0 && (
          <div className="space-y-2">
            <h3 className="font-medium">保留的 Tag · 0% 流量</h3>
            {previews.map(({ tag, revision: name }) => (
              <div key={tag} className="flex flex-wrap justify-between gap-2 break-all text-[13px]">
                <code>{tag}</code>
                <span>{name ? RevisionName.parse(name).revision : "跟随最新版本"}</span>
              </div>
            ))}
          </div>
        )}
        {!request && <p role="status" className="text-status-warning">
          {plan ? plan.issue?.message ?? "流量已固定到此版本。" : "此版本当前无法回滚。"}
        </p>}
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={props.onClose}>取消</Button>
          <Button disabled={!canSubmit || !request} onClick={() => {
            if (request) void submit(request, "已提交流量回滚")
          }}>{busy ? "正在回滚…" : "确认回滚"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
