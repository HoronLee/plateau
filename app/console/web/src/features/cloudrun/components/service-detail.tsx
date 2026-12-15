import { useState } from "react"
import { Link } from "@tanstack/react-router"
import { ArrowLeft, GitBranch, Pencil, RefreshCw, Trash2, Upload } from "lucide-react"
import type { Service } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { CopyableCode, PageHeader, StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useService, useServiceWriter } from "../api"
import { isDeploying, serviceStatus, type ServiceSearch } from "../service-model"
import { desiredTraffic, trafficByRevision } from "../traffic"
import { DeploymentSummary, LogLink } from "./deployment-summary"
import { Revisions, RevisionSnapshot } from "./revisions"
import { RuntimeConfig } from "./runtime-config"
import { DeleteServiceDialog, EditServiceDialog } from "./service-dialogs"
import { ServiceEvents } from "./service-events"
import { Conditions, Endpoint, RequestError } from "./status-badges"
import { TagEndpoints, TrafficDrawer } from "./traffic-drawer"

const tabs = [
  ["overview", "概览"],
  ["revisions", "版本"],
  ["events", "事件"],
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
  const service = query.isSuccess ? query.data : undefined
  const canWrite = writable && !!service?.etag && !!service.template
  const latest = service?.latestDeployment
  const latestId = latest?.revision ? RevisionName.parse(latest.revision).revision : undefined
  const showDeployment = isDeploying(latest?.phase) || latest?.phase === "DEPLOYMENT_PHASE_FAILED" ||
    latest?.diagnostic || service?.routeDiagnostic
  const close = () => setAction(undefined)

  return (
    <div className="min-w-0 space-y-5">
      <PageHeader title={service?.displayName || serviceId} action={
        <div className="flex flex-wrap items-center gap-2">
          {canWrite ? (
            <Button asChild>
              <Link to="/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit" params={{ projectId, locationId, serviceId }}>
                <Upload />部署
              </Link>
            </Button>
          ) : <Button disabled><Upload />部署</Button>}
          <LogLink />
          <Button variant="outline" disabled={!canWrite} onClick={() => service && setAction({ kind: "edit", service })}>
            <Pencil />设置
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
        {service && <StatusIndicator {...serviceStatus(service)} />}
        {service?.uri && <Endpoint uri={service.uri} internal={service.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"} />}
      </div>
      {query.isPending && <p role="status">正在加载服务…</p>}
      {query.isError && <RequestError error={query.error} retry={query.refetch} />}
      {service && showDeployment && (
        <DeploymentSummary service={service} writable={canWrite}
          renderTarget={(name) => <RevisionSnapshot name={name} service={service} writable={canWrite} />}
          heading={<>最新部署{latest?.revision ? (
            <RevisionSnapshot name={latest.revision} service={service} writable={canWrite} />
          ) : latest && <span className="text-muted-foreground">尚未创建版本</span>}</>}>
          {latestId && <LogLink revisionId={latestId} />}
          <Button variant="ghost" onClick={() => onChange({ tab: "events", revision: latestId })}>事件</Button>
        </DeploymentSummary>
      )}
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
            <Revisions service={service} writable={canWrite} />
          </TabsContent>
          <TabsContent value="events" className="min-w-0">
            <ServiceEvents service={service} revisionId={search.revision}
              onRevisionChange={(revision) => onChange({ tab: "events", revision })} />
          </TabsContent>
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
          <Button variant="outline" disabled={!writable} onClick={onManage}><GitBranch />流量</Button>
        </div>
        {!allocations.size && <p className="text-muted-foreground">
          {service.servingState === "SERVING_STATE_UNAVAILABLE" ? "暂无已生效的流量。" : "当前流量待确认。"}
        </p>}
        {Array.from(allocations, ([name, { percent, tags }]) => (
          <div key={name} className="flex flex-wrap items-center gap-3">
            {name ? <RevisionSnapshot name={name} service={service} writable={writable} /> : "待分配版本"}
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
        <Conditions conditions={service.conditions} />
      </section>
    </div>
  )
}
