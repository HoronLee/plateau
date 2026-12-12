import { useMemo, useState } from "react"
import { GitBranch, RefreshCw, RotateCcw, SquareTerminal } from "lucide-react"
import type { Revision, Service } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"

import { CopyableCode } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import {
  Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, SheetTrigger,
} from "@/components/ui/sheet"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { formatDateTime } from "@/lib/resource-names"
import { useRevisions } from "../api"
import { canRollback, revisionOptions, trafficByRevision } from "../traffic"
import { RuntimeConfig } from "./runtime-config"
import { Conditions, ResourceStatus } from "./status-badges"
import { RevisionPagination, RollbackDialog, TagEndpoints, TrafficDrawer } from "./traffic-drawer"

type RevisionsProps = {
  service: Service
  writable: boolean
  onViewLogs: (revisionId: string) => void
}

export function Revisions({ service, writable, onViewLogs }: RevisionsProps) {
  const query = useRevisions(service.name!)
  const [action, setAction] = useState<{ kind: "traffic" } | { kind: "rollback"; name: string }>()
  const options = useMemo(() => revisionOptions(service, query.data?.pages), [service, query.data])
  const revisions = Array.from(options.values()).filter((item) => item !== undefined)
  const rollback = action?.kind === "rollback" ? options.get(action.name) : undefined
  const allocations = trafficByRevision(service)
  const close = () => setAction(undefined)

  return (
    <section className="min-w-0 space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">版本与流量</h2>
        <div className="flex gap-2">
          <Button variant="outline" disabled={!writable} onClick={() => setAction({ kind: "traffic" })}>
            <GitBranch />管理流量
          </Button>
          <Button variant="outline" size="icon" title="刷新版本" aria-label="刷新版本"
            disabled={query.isFetching} onClick={() => void query.refetch()}>
            <RefreshCw />
          </Button>
        </div>
      </div>
      {revisions.length > 0 ? (
        <div className="overflow-hidden rounded-lg border border-border bg-card">
          <Table aria-label="服务版本">
            <TableHeader className="bg-muted/70">
              <TableRow>
                <TableHead className="pl-4">版本 / 创建时间</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>镜像 / 摘要</TableHead>
                <TableHead>实例 · 实际 / 期望</TableHead>
                <TableHead>实际流量 / Tag 网址</TableHead>
                <TableHead className="pr-4 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {revisions.map((revision, index) => {
                const name = revision.name!
                const revisionId = RevisionName.parse(name).revision
                const allocation = allocations.get(name)
                return (
                  <TableRow key={name}>
                    <TableCell className="pl-4">
                      <RevisionSnapshot revision={revision} revisionId={revisionId} />
                      <time className="block text-[13px] text-muted-foreground">{formatDateTime(revision.createTime)}</time>
                    </TableCell>
                    <TableCell><ResourceStatus resource={revision} /></TableCell>
                    <TableCell className="max-w-64 font-mono text-[13px]">
                      <div title={revision.image} className="truncate">{revision.image || "暂无镜像"}</div>
                      <div title={revision.imageDigest} className="truncate text-muted-foreground">
                        {revision.imageDigest || "暂无摘要"}
                      </div>
                    </TableCell>
                    <TableCell>{revision.actualReplicas ?? 0} / {revision.desiredReplicas ?? 0}</TableCell>
                    <TableCell className="max-w-64 whitespace-normal">
                      {allocations.size ? `${allocation?.percent ?? 0}%` : "待分配"}
                      {allocation && <TagEndpoints tags={allocation.tags} internal={service.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"} />}
                    </TableCell>
                    <TableCell className="pr-4 text-right">
                      <Button variant="ghost" aria-label={`查看 ${revisionId} 日志`} onClick={() => onViewLogs(revisionId)}>
                        <SquareTerminal />日志
                      </Button>
                      {index > 0 && canRollback(service, revision) && (
                        <Button variant="ghost" disabled={!writable} aria-label={`一键回滚到 ${revisionId}`}
                          onClick={() => setAction({ kind: "rollback", name })}>
                          <RotateCcw />回滚
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      ) : query.isSuccess && !query.hasNextPage ? (
        <p className="py-8 text-center text-muted-foreground">暂无版本</p>
      ) : null}
      <RevisionPagination query={query} />
      {action?.kind === "traffic" && <TrafficDrawer service={service} writable={writable} onClose={close} />}
      {rollback && <RollbackDialog service={service} revision={rollback} writable={writable} onClose={close} />}
    </section>
  )
}

function RevisionSnapshot({ revision, revisionId }: { revision: Revision; revisionId: string }) {
  return (
    <Sheet>
      <SheetTrigger asChild>
        <Button variant="link" aria-label={`查看 ${revisionId} 配置快照`}
          className="h-auto max-w-56 px-0 text-left font-mono text-[13px] break-all whitespace-normal">
          {revisionId}
        </Button>
      </SheetTrigger>
      <SheetContent className="gap-0 data-[side=right]:w-full sm:max-w-2xl">
        <SheetHeader className="border-b pr-12">
          <SheetTitle>版本配置快照</SheetTitle>
          <SheetDescription>{formatDateTime(revision.createTime)} 创建</SheetDescription>
        </SheetHeader>
        <div className="min-h-0 flex-1 divide-y divide-border overflow-y-auto px-4">
          <div className="space-y-3 py-4">
            <div className="flex flex-wrap items-center gap-2">
              <CopyableCode value={revisionId} />
              <ResourceStatus resource={revision} />
              <span className="text-[13px] text-muted-foreground">
                实例 {revision.actualReplicas ?? 0} / {revision.desiredReplicas ?? 0}
              </span>
            </div>
            <div>
              <p className="text-[13px] text-muted-foreground">镜像摘要</p>
              <code className="select-all break-all text-[13px]">{revision.imageDigest || "暂无摘要"}</code>
            </div>
          </div>
          <section className="space-y-3 py-4">
            <h3 className="font-medium">运行配置</h3>
            <RuntimeConfig template={revision} />
          </section>
          <section className="space-y-2 py-4">
            <h3 className="font-medium">就绪诊断</h3>
            <Conditions conditions={revision.conditions} />
          </section>
        </div>
      </SheetContent>
    </Sheet>
  )
}
