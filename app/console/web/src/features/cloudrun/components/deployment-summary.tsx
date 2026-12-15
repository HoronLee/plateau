import type { ReactNode } from "react"
import { Link, useParams } from "@tanstack/react-router"
import { SquareTerminal, Upload } from "lucide-react"
import type { Revision, Service } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"

import { StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { deploymentStatus, diagnosticSummary, editSearch } from "../service-model"
import { trafficByRevision } from "../traffic"

const serviceRoute = "/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId"

export function LogLink({ revisionId, inline }: { revisionId?: string; inline?: boolean }) {
  const params = useParams({ from: serviceRoute })
  return (
    <Button asChild variant={inline ? "ghost" : "outline"}>
      <Link to="/projects/$projectId/cloudrun/$locationId/services/$serviceId/logs" params={params}
        search={{ revision: revisionId }} aria-label={revisionId ? `查看 ${revisionId} 日志` : "日志"}>
        <SquareTerminal />日志
      </Link>
    </Button>
  )
}

interface DeploymentSummaryProps {
  service: Service
  revision?: Revision
  heading: ReactNode
  renderTarget?: (name: string) => ReactNode
  writable: boolean
  children: ReactNode
}

export function DeploymentSummary({ service, revision, heading, writable, renderTarget, children }: DeploymentSummaryProps) {
  const params = useParams({ from: serviceRoute })
  const deployment = revision ? revision.deployment : service.latestDeployment
  const status = deploymentStatus(deployment?.phase)
  const cause = diagnosticSummary(deployment?.diagnostic)
  const route = diagnosticSummary(service.routeDiagnostic)
  const targets = []
  const serving = service.servingState === "SERVING_STATE_SERVING"
  const affected = status.tone === "warning" || status.tone === "danger" || !!cause
  for (const [name, { percent }] of trafficByRevision(service)) {
    const id = RevisionName.tryParse(name)?.revision
    if (!id || percent <= 0) continue
    targets.push(
      <span key={name} className="inline-flex min-w-0 items-center gap-1.5">
        {serving && "版本"}
        {renderTarget ? renderTarget(name) : <code className="break-all">{id}</code>}
        {serving && (affected ? "仍承接" : "承接")}
        <strong className="font-medium">{percent}%</strong>
        {serving && "流量"}
      </span>
    )
  }

  return (
    <section aria-label="部署状态" className={cn("min-w-0 space-y-2 border-l-2 py-1 pl-4 text-sm",
      status.tone === "danger" ? "border-status-danger" : affected || route ? "border-status-warning" : "border-border")}>
      <div aria-live="polite" className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <h2 className="flex min-w-0 flex-wrap items-center gap-2 font-medium">
          {heading}
          <StatusIndicator {...status} />
        </h2>
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          {targets.length ? (
            <>{!serving && "当前流量分配"}{targets}</>
          ) : service.servingState === "SERVING_STATE_UNAVAILABLE" ? "暂无可用流量目标" : "当前流量待确认"}
        </span>
      </div>
      {cause && <p className="leading-relaxed [overflow-wrap:anywhere]">{cause}</p>}
      {!cause && status.tone === "danger" && <p>部署未能完成，请查看事件并核对部署配置。</p>}
      {route && <p className="leading-relaxed">{route}</p>}
      <div className="flex flex-wrap items-center gap-2">
        {writable ? (
          <Button asChild variant="outline">
            <Link to="/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit" params={params}
              search={editSearch({ field: deployment?.diagnostic?.fieldPath })}>
              <Upload />重新部署
            </Link>
          </Button>
        ) : <Button variant="outline" disabled><Upload />重新部署</Button>}
        {children}
      </div>
    </section>
  )
}
