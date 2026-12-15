import { ExternalLink, RefreshCw } from "lucide-react"
import type { Condition, Revision } from "@plateau/api/plateau/cloudrun/v1"

import { resolveConsoleError } from "@/api/errors"
import { CopyableCode, StatusIndicator } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { formatDateTime } from "@/lib/resource-names"
import { deploymentStatus, endpointUrl } from "../service-model"

export function RevisionStatus({ revision }: { revision: Revision }) {
  return <StatusIndicator {...deploymentStatus(revision.deployment?.phase)} />
}

export function Endpoint({ uri, internal }: { uri?: string; internal?: boolean }) {
  const href = endpointUrl(uri)
  if (!href) return <span className="text-muted-foreground">—</span>
  return (
    <span className="inline-flex max-w-full min-w-0 items-center gap-1 align-middle">
      {internal && <span className="shrink-0 text-[13px] text-muted-foreground">内部</span>}
      <CopyableCode value={href} className="min-w-0" />
      <Button asChild size="icon-xs" variant="ghost">
        <a href={href} target="_blank" rel="noopener noreferrer" title="打开网址" aria-label={`打开 ${href}`}>
          <ExternalLink />
        </a>
      </Button>
    </span>
  )
}

export function Conditions({ conditions }: { conditions?: Condition[] }) {
  if (!conditions?.length) return null
  return (
    <details className="text-sm">
      <summary className="cursor-pointer font-medium">技术详情</summary>
      <ul className="divide-y divide-border">
        {conditions.map((condition) => (
          <li key={condition.type} className="space-y-1 py-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{condition.type}</span>
              {condition.status === "CONDITION_STATUS_TRUE" ? (
                <StatusIndicator tone="success" label="满足" />
              ) : condition.status === "CONDITION_STATUS_FALSE" ? (
                <StatusIndicator tone="warning" label="未满足" />
              ) : <StatusIndicator tone="neutral" label="未知" />}
              <span className="break-all text-muted-foreground">{condition.reason}</span>
              <time className="ml-auto text-[13px] text-muted-foreground">{formatDateTime(condition.lastTransitionTime)}</time>
            </div>
            {condition.message && <p className="[overflow-wrap:anywhere]">{condition.message}</p>}
          </li>
        ))}
      </ul>
    </details>
  )
}

export function RequestError({ error, retry }: { error: unknown; retry: () => void }) {
  return (
    <div role="alert" className="flex flex-wrap items-center gap-2 py-3 text-sm text-status-danger">
      {resolveConsoleError(error).message}
      <Button variant="outline" size="sm" onClick={retry}><RefreshCw />重试</Button>
    </div>
  )
}
