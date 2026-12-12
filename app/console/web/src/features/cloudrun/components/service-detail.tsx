import { useState } from "react"
import { Link } from "@tanstack/react-router"
import { ArrowLeft, GitBranch, Pencil, RefreshCw, Trash2, Upload } from "lucide-react"
import type { Service } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { CopyableCode, PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useService, useServiceWriter } from "../api"
import type { ServiceSearch } from "../service-model"
import { desiredTraffic, trafficByRevision } from "../traffic"
import RevisionLogTerminal from "./revision-log-terminal"
import { Revisions } from "./revisions"
import { RuntimeConfig } from "./runtime-config"
import { DeleteServiceDialog, EditServiceDialog } from "./service-dialogs"
import { ServiceEvents } from "./service-events"
import { Conditions, Endpoint, RequestError, ResourceStatus } from "./status-badges"
import { TagEndpoints, TrafficDrawer } from "./traffic-drawer"

const tabs = [
  ["overview", "概览与配置"],
  ["revisions", "版本与流量"],
  ["logs", "实时日志"],
  ["events", "诊断事件"],
] as const

interface ServiceDetailProps {
  serviceName: string
  search: ServiceSearch
  onChange: (next: ServiceSearch) => void
}

export function ServiceDetail({ serviceName, search, onChange }: ServiceDetailProps) {
  const { project: projectId, location: locationId, service: serviceId } = ServiceName.parse(serviceName)
  const query = useService(serviceName, true)
  const { writable } = useServiceWriter(projectId)
  const [action, setAction] = useState<{ kind: "delete" | "edit" | "traffic"; service: Service }>()
  const service = query.data
  const canWrite = writable && !!service?.etag && !!service.template && !query.isError
  const viewLogs = (revision?: string) => onChange({ tab: "logs", revision })
  const close = () => setAction(undefined)

  return (
    <div className="min-w-0 space-y-5">
      <PageHeader title={service?.displayName || serviceId} action={
        <div className="flex flex-wrap items-center gap-2">
          {canWrite ? (
            <Button asChild>
              <Link to="/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit" params={{ projectId, locationId, serviceId }}>
                <Upload />部署新版本
              </Link>
            </Button>
          ) : <Button disabled><Upload />部署新版本</Button>}
          <Button variant="outline" disabled={!canWrite} onClick={() => service && setAction({ kind: "edit", service })}>
            <Pencil />编辑设置
          </Button>
          <Button variant="outline" size="icon" disabled={query.isFetching} title="刷新服务" aria-label="刷新服务"
            onClick={() => void query.refetch()}><RefreshCw /></Button>
          <Button variant="destructive" size="icon" disabled={!canWrite} title="删除服务" aria-label="删除服务"
            onClick={() => service && setAction({ kind: "delete", service })}><Trash2 /></Button>
        </div>
      } />
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <Link className="inline-flex items-center gap-1.5 text-brand hover:underline" to="/projects/$projectId/cloudrun" params={{ projectId }}>
          <ArrowLeft className="size-4" />Cloud Run
        </Link>
        <span className="text-muted-foreground">{locationId}</span>
        <CopyableCode value={serviceId} />
        {service && <ResourceStatus resource={service} />}
        {service?.uri && <Endpoint uri={service.uri} internal={service.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"} />}
      </div>
      {query.isPending && <p role="status">正在加载服务…</p>}
      {query.isError && <RequestError error={query.error} retry={query.refetch} />}
      {service && (
        <Tabs value={search.tab ?? "overview"} className="min-w-0 gap-5" onValueChange={(value) => {
          const tab = tabs.find(([key]) => key === value)?.[0]
          onChange({ tab })
        }}>
          <div className="overflow-x-auto border-b border-border">
            <TabsList variant="line" aria-label="服务详情">
              {tabs.map(([key, label]) => <TabsTrigger key={key} value={key}>{label}</TabsTrigger>)}
            </TabsList>
          </div>
          <TabsContent value="overview" className="min-w-0">
            <Overview service={service} writable={canWrite} onManage={() => setAction({ kind: "traffic", service })} />
          </TabsContent>
          <TabsContent value="revisions" className="min-w-0">
            <Revisions service={service} writable={canWrite} onViewLogs={viewLogs} />
          </TabsContent>
          <TabsContent value="logs" className="min-w-0">
            <RevisionLogTerminal serviceName={serviceName} revisionId={search.revision} onRevisionChange={viewLogs} />
          </TabsContent>
          <TabsContent value="events" className="min-w-0"><ServiceEvents serviceName={serviceName} /></TabsContent>
        </Tabs>
      )}
      {action?.kind === "edit" && <EditServiceDialog service={action.service} onClose={close} />}
      {action?.kind === "delete" && <DeleteServiceDialog service={action.service} onClose={close} />}
      {action?.kind === "traffic" && <TrafficDrawer service={action.service} writable={canWrite} onClose={close} />}
    </div>
  )
}

function Overview({ service, writable, onManage }: { service: Service; writable: boolean; onManage: () => void }) {
  const internal = service.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"
  const allocations = trafficByRevision(service)
  return (
    <div className="divide-y divide-border text-sm">
      <section className="space-y-3 pb-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">当前流量</h2>
          <Button variant="outline" disabled={!writable} onClick={onManage}><GitBranch />管理流量</Button>
        </div>
        {!allocations.size && <p className="text-muted-foreground">暂无已生效的流量。</p>}
        {Array.from(allocations, ([name, { percent, tags }]) => (
          <div key={name} className="flex flex-wrap items-center gap-3">
            <code className="min-w-32 break-all">{RevisionName.tryParse(name)?.revision ?? "待分配版本"}</code>
            <span className="h-2 w-36 overflow-hidden rounded-sm bg-muted" aria-hidden="true">
              <span className="block h-full bg-primary" style={{ width: `${percent}%` }} />
            </span>
            <span className="w-12 text-right font-medium">{percent}%</span>
            <TagEndpoints tags={tags} internal={internal} />
          </div>
        ))}
        <p className="text-[13px] break-all text-muted-foreground">
          目标流量：{desiredTraffic(service).map((target) => {
            const name = target.latestRevision ? "跟随最新版本" : RevisionName.tryParse(target.revision ?? "")?.revision
            return `${name}${target.tag ? ` (${target.tag})` : ""} ${target.percent}%`
          }).join(" · ")}
        </p>
      </section>
      <section className="space-y-4 py-5">
        <h2 className="text-lg font-semibold">运行配置</h2>
        {service.description && <p className="whitespace-pre-wrap [overflow-wrap:anywhere]">{service.description}</p>}
        <div className="flex flex-wrap gap-x-8 gap-y-2">
          <span>网络入口：{internal ? "仅限内部" : service.ingress === "INGRESS_TRAFFIC_ALL" ? "全部" : "—"}</span>
          <span>镜像拉取凭据：{service.hasRegistryAuth ? "已配置" : "未配置"}</span>
        </div>
        {service.template && <RuntimeConfig template={service.template} />}
      </section>
      <section className="space-y-2 pt-5">
        <h2 className="text-lg font-semibold">就绪诊断</h2>
        <Conditions conditions={service.conditions} />
      </section>
    </div>
  )
}
