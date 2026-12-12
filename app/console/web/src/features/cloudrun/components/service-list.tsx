import { useState } from "react"
import { Link } from "@tanstack/react-router"
import { CodeXml, Ellipsis, GitBranch, Plus, RefreshCw, Search } from "lucide-react"
import type { Service } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"

import { CopyableCode, PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { formatDateTime } from "@/lib/resource-names"
import { useLocations, useServices, useServiceWriter } from "../api"
import { serviceRows } from "../service-model"
import { DeleteServiceDialog } from "./service-dialogs"
import { Endpoint, RequestError, ResourceStatus } from "./status-badges"
import { TrafficDrawer } from "./traffic-drawer"

export function ServiceList({ projectId }: { projectId: string }) {
  const [region, setRegion] = useState("-")
  const [keyword, setKeyword] = useState("")
  const [action, setAction] = useState<{ kind: "traffic" | "delete"; service: Service }>()
  const { writable } = useServiceWriter(projectId)
  const locations = useLocations(projectId)
  const list = useServices(projectId, region)
  const services = list.data?.pages.flatMap((page) => page.services ?? []) ?? []
  const rows = serviceRows(services, projectId, region, keyword)
  const canCreate = writable && !!locations.data?.length

  return (
    <div className="min-w-0 space-y-4">
      <PageHeader title="Cloud Run" action={
        <div className="flex flex-wrap gap-2">
          {canCreate ? (
            <Button asChild>
              <Link to="/projects/$projectId/cloudrun/new" params={{ projectId }}
                search={region === "-" ? {} : { location: region }}>
                <Plus />部署容器
              </Link>
            </Button>
          ) : <Button disabled><Plus />部署容器</Button>}
          <Button variant="outline" disabled><GitBranch />连接代码仓</Button>
          <Button variant="outline" disabled><CodeXml />编写函数</Button>
          <Button size="icon" variant="outline" title="刷新" aria-label="刷新服务列表"
            disabled={list.isFetching || locations.isFetching}
            onClick={() => { void list.refetch(); void locations.refetch() }}>
            <RefreshCw />
          </Button>
        </div>
      } />
      <Tabs value="services" className="min-w-0 gap-4">
        <div className="overflow-x-auto border-b border-border">
          <TabsList variant="line" aria-label="Cloud Run">
            <TabsTrigger value="services">服务</TabsTrigger>
            <TabsTrigger value="jobs" disabled>作业</TabsTrigger>
            <TabsTrigger value="workers" disabled>工作池</TabsTrigger>
            <TabsTrigger value="domains" disabled>自定义域名</TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value="services" className="min-w-0 space-y-4">
          <div className="flex flex-wrap items-center gap-3">
            <Select value={region} onValueChange={setRegion}>
              <SelectTrigger aria-label="区域" className="min-w-36 max-w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="-">全部区域</SelectItem>
                {locations.data?.map((item) => (
                  <SelectItem key={item.name} value={item.locationId}>
                    {item.displayName || item.locationId}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <div className="relative w-full sm:max-w-sm">
              <Search className="pointer-events-none absolute top-2 left-2.5 size-4 text-muted-foreground" />
              <Input type="search" className="pl-8" value={keyword} onChange={(event) => setKeyword(event.target.value)}
                aria-label="筛选已加载服务" placeholder="筛选已加载的服务 ID、名称或镜像" />
            </div>
            {list.data && <span className="ml-auto text-[13px] text-muted-foreground">已加载 {services.length} 项</span>}
          </div>
          {locations.isError && <RequestError error={locations.error} retry={locations.refetch} />}
          {locations.data?.length === 0 && <p className="text-sm text-muted-foreground">暂无可用区域。</p>}
          {list.isError && <RequestError error={list.error}
            retry={list.isFetchNextPageError ? () => list.fetchNextPage() : list.refetch} />}
          <div className="overflow-hidden rounded-lg border border-border bg-card">
            <Table>
              <TableHeader className="bg-muted/60">
                <TableRow>
                  {["状态", "服务", "区域", "访问端点", "网络入口", "最新就绪版本", "配置镜像", "更新时间"].map((label) => (
                    <TableHead key={label}>{label}</TableHead>
                  ))}
                  <TableHead className="sticky right-0 bg-muted text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.length === 0 && !list.isError && (
                  <TableRow>
                    <TableCell colSpan={9} className="h-32 text-center text-muted-foreground">
                      {list.isPending ? "正在加载服务…" : keyword.trim() ? "已加载的服务中没有匹配项。" : "该区域范围内暂无服务。"}
                    </TableCell>
                  </TableRow>
                )}
                {rows.map(({ service, serviceId, locationId }) => {
                  const params = { projectId, serviceId, locationId }
                  const canEdit = writable && !!service.etag && !!service.template
                  const internal = service.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY"
                  return (
                    <TableRow key={service.name}>
                      <TableCell><ResourceStatus resource={service} /></TableCell>
                      <TableCell>
                        <Link className="block max-w-48 truncate font-medium text-brand hover:underline"
                          to="/projects/$projectId/cloudrun/$locationId/services/$serviceId" params={params}>
                          {service.displayName || serviceId}
                        </Link>
                        {service.displayName && service.displayName !== serviceId && (
                          <CopyableCode value={serviceId} className="mt-1 bg-transparent px-0 text-muted-foreground" />
                        )}
                      </TableCell>
                      <TableCell>{locationId}</TableCell>
                      <TableCell className="max-w-44 2xl:max-w-56"><Endpoint uri={service.uri} internal={internal} /></TableCell>
                      <TableCell>{internal ? "仅限内部" : service.ingress === "INGRESS_TRAFFIC_ALL" ? "全部" : "—"}</TableCell>
                      <TableCell className="font-mono text-[13px]">
                        {RevisionName.tryParse(service.latestReadyRevision ?? "")?.revision ?? "—"}
                      </TableCell>
                      <TableCell className="max-w-40 truncate font-mono text-[13px] 2xl:max-w-52" title={service.template?.container?.image}>
                        {service.template?.container?.image ?? "—"}
                      </TableCell>
                      <TableCell className="text-[13px]">{formatDateTime(service.updateTime)}</TableCell>
                      <TableCell className="sticky right-0 bg-card text-right">
                        <DropdownMenu>
                          <DropdownMenuTrigger asChild>
                            <Button size="icon-sm" variant="ghost" aria-label={`${locationId} ${serviceId} 操作`} title="服务操作"><Ellipsis /></Button>
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            {canEdit ? (
                              <DropdownMenuItem asChild>
                                <Link to="/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit" params={params}>部署新版本</Link>
                              </DropdownMenuItem>
                            ) : <DropdownMenuItem disabled>部署新版本</DropdownMenuItem>}
                            <DropdownMenuItem disabled={!canEdit} onSelect={() => setAction({ kind: "traffic", service })}>管理流量</DropdownMenuItem>
                            <DropdownMenuItem asChild>
                              <Link to="/projects/$projectId/cloudrun/$locationId/services/$serviceId" params={params} search={{ tab: "logs" }}>查看日志</Link>
                            </DropdownMenuItem>
                            <DropdownMenuSeparator />
                            <DropdownMenuItem variant="destructive" disabled={!writable || !service.etag}
                              onSelect={() => setAction({ kind: "delete", service })}>删除服务</DropdownMenuItem>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
          {list.hasNextPage && !list.isFetchNextPageError && (
            <Button variant="outline" className="mx-auto flex" disabled={list.isFetching} onClick={() => void list.fetchNextPage()}>
              {list.isFetchingNextPage ? "正在加载…" : "加载更多"}
            </Button>
          )}
        </TabsContent>
      </Tabs>
      {action?.kind === "delete" && <DeleteServiceDialog service={action.service} onClose={() => setAction(undefined)} />}
      {action?.kind === "traffic" && <TrafficDrawer service={action.service} writable={writable} onClose={() => setAction(undefined)} />}
    </div>
  )
}
