import { Link } from "@tanstack/react-router"
import { ArrowLeft, RefreshCw } from "lucide-react"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { PageHeader, StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { useRevision, useRevisionHistory, useService, useServiceWriter } from "../api"
import { isTemporaryReadError, logTarget, revisionName, serviceStatus } from "../service-model"
import { DeploymentSummary } from "./deployment-summary"
import RevisionLogTerminal from "./revision-log-terminal"
import { RevisionSelector } from "./revision-selector"
import { RevisionSnapshot } from "./revisions"
import { RequestError } from "./status-badges"

interface ServiceLogsProps {
  serviceName: string
  revisionId?: string
  onRevisionChange: (revisionId?: string) => void
}

export function ServiceLogs({ serviceName, revisionId, onRevisionChange }: ServiceLogsProps) {
  const { project: projectId, location: locationId, service: serviceId } = ServiceName.parse(serviceName)
  const params = { projectId, locationId, serviceId }
  const query = useService(serviceName, true)
  const history = useRevisionHistory(serviceName)
  const service = !query.isError || isTemporaryReadError(query.error) ? query.data : undefined
  const { writable } = useServiceWriter(projectId)
  const name = service ? logTarget(service, history.revisions, revisionId) :
    query.isPending ? revisionName(serviceName, revisionId) : undefined
  const lookup = useRevision(name)
  const canWrite = writable && query.isSuccess && !!service?.etag && !!service.template
  const detail = "/projects/$projectId/cloudrun/$locationId/services/$serviceId"

  function refresh() {
    void query.refetch()
    void history.query.refetch()
    if (name) void lookup.refetch()
  }

  function content() {
    if (query.isError && (!service || !name)) return <RequestError error={query.error} retry={query.refetch} />
    if (!service) return <p role="status">正在加载服务…</p>
    const events = (
      <Button variant="outline" asChild>
        <Link to={detail} params={params} search={{ tab: "events", revision: name ? RevisionName.parse(name).revision : undefined }}>
          事件
        </Link>
      </Button>
    )
    if (!name) {
      if (revisionId !== undefined) return <p role="alert" className="text-status-danger">版本无效，请重新选择。</p>
      if (!service.latestDeployment && !history.query.isSuccess) return null
      return (
        <DeploymentSummary service={service} writable={canWrite} heading="尚未创建版本"
          renderTarget={(target) => <RevisionSnapshot name={target} service={service} writable={canWrite} />}>
          {events}
        </DeploymentSummary>
      )
    }
    if (lookup.isError && (!lookup.data || !isTemporaryReadError(lookup.error))) {
      return <RequestError error={lookup.error} retry={lookup.refetch} />
    }
    const revision = lookup.data
    if (!revision) return <p role="status">正在加载版本…</p>
    if (revision.name !== name) return <p role="alert" className="text-status-danger">版本无效，请重新选择。</p>
    return (
      <>
        {query.isError ? <RequestError error={query.error} retry={query.refetch} /> :
          lookup.isError ? <RequestError error={lookup.error} retry={lookup.refetch} /> : (
            <DeploymentSummary service={service} revision={revision} writable={canWrite}
              renderTarget={(target) => <RevisionSnapshot name={target} service={service} writable={canWrite} />}
              heading={<>版本<RevisionSnapshot name={name} service={service} writable={canWrite} /></>}>
              {events}
            </DeploymentSummary>
          )}
        <RevisionLogTerminal key={revision.uid ?? name} revision={revision} />
      </>
    )
  }

  return (
    <div className="min-w-0 space-y-4">
      <PageHeader title="日志" action={
        <Button asChild variant="outline">
          <Link to={detail} params={params}><ArrowLeft />返回服务详情</Link>
        </Button>
      } />
      <div className="flex min-w-0 flex-wrap items-center gap-3 text-sm">
        <code className="break-all">{serviceId}</code>
        <span className="text-muted-foreground">{locationId}</span>
        {service && <>
          {query.isSuccess && <StatusIndicator {...serviceStatus(service)} />}
          <RevisionSelector history={history} revisionId={revisionId} onChange={onRevisionChange} scope="logs" />
        </>}
        <Button variant="ghost" size="icon" aria-label="刷新服务和版本" title="刷新服务和版本"
          disabled={query.isFetching || lookup.isFetching || history.query.isFetching} onClick={refresh}><RefreshCw /></Button>
      </div>
      {content()}
    </div>
  )
}
