import { createFileRoute, Link, useNavigate } from "@tanstack/react-router"
import { Rocket } from "lucide-react"
import { useMemo } from "react"

import { resolveConsoleError } from "@/api/errors"
import { PageHeader } from "@/components/brand/console-brand-mark"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import {
  useApplication,
  useDeployments,
  useDevOpsLocations,
} from "@/features/devops/api"
import {
  ArtifactSummaryInline,
  DeploymentExternalUrlsInline,
  DeploymentStatusBadge,
} from "@/features/devops/components/deployment-detail"
import { resolveDeploymentStatusBadge } from "@/features/devops/deployment-status"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/applications/$applicationId/deployments/"
)({
  component: ApplicationDeploymentsIndexPage,
})

function ApplicationDeploymentsIndexPage() {
  const { projectId, applicationId } = Route.useParams()
  const navigate = useNavigate()
  const appQuery = useApplication(projectId, applicationId)
  const deploymentsQuery = useDeployments(projectId, { applicationId })
  const locationsQuery = useDevOpsLocations(projectId)

  const locationLabels = useMemo(() => {
    const map = new Map<string, string>()
    for (const loc of locationsQuery.data ?? []) {
      map.set(loc.locationId, loc.displayName || loc.locationId)
    }
    return map
  }, [locationsQuery.data])

  if (appQuery.isError) {
    return (
      <p role="alert" className="text-sm text-status-danger">
        {resolveConsoleError(appQuery.error).message}
      </p>
    )
  }
  if (deploymentsQuery.isError) {
    return (
      <p role="alert" className="text-sm text-status-danger">
        {resolveConsoleError(deploymentsQuery.error).message}
      </p>
    )
  }
  if (!appQuery.data || deploymentsQuery.isPending) {
    return <p className="text-sm text-muted-foreground">正在加载部署列表…</p>
  }

  const app = appQuery.data
  const rows = deploymentsQuery.data ?? []

  return (
    <div className="space-y-5">
      <PageHeader
        title="部署"
        description={app.displayName || applicationId}
      />

      {rows.length === 0 ? (
        <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-card px-6 py-12 text-center">
          <Rocket
            className="size-8 text-muted-foreground/70"
            aria-hidden="true"
          />
          <h2 className="mt-3 text-[15px] font-medium text-foreground">
            未关联部署环境
          </h2>
          <p className="mt-1 max-w-md text-[13px] text-muted-foreground">
            前往左侧「应用设置」开启持续部署并选择目标环境。
          </p>
        </div>
      ) : (
        <div className="overflow-x-auto rounded-lg border border-border bg-card">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>环境</TableHead>
                <TableHead>地域</TableHead>
                <TableHead>交付方式</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>制品</TableHead>
                <TableHead>访问地址</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((dep) => {
                const envId = dep.env ?? ""
                const envTitle = dep.envDisplayName || envId
                const locLabel = dep.location
                  ? (locationLabels.get(dep.location) ?? dep.location)
                  : "—"
                const badge = resolveDeploymentStatusBadge({
                  syncState: dep.syncState,
                  healthState: dep.healthState,
                  clusterUnreachable: dep.clusterUnreachable,
                })
                return (
                  <TableRow
                    key={dep.name || envId}
                    className="cursor-pointer"
                    onClick={() =>
                      void navigate({
                        to: "/projects/$projectId/devops/applications/$applicationId/deployments/$envId",
                        params: { projectId, applicationId, envId },
                      })
                    }
                  >
                    <TableCell>
                      <div className="space-y-0.5">
                        <Link
                          to="/projects/$projectId/devops/applications/$applicationId/deployments/$envId"
                          params={{ projectId, applicationId, envId }}
                          onClick={(e) => e.stopPropagation()}
                          className="font-medium text-foreground hover:text-brand hover:underline"
                        >
                          {envTitle}
                        </Link>
                        {dep.envDisplayName && dep.envDisplayName !== envId && (
                          <div className="font-mono text-xs text-muted-foreground">
                            {envId}
                          </div>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-[13px]">{locLabel}</TableCell>
                    <TableCell className="text-[13px] text-muted-foreground">
                      Argo CD GitOps
                    </TableCell>
                    <TableCell>
                      <DeploymentStatusBadge badge={badge} />
                    </TableCell>
                    <TableCell onClick={(e) => e.stopPropagation()}>
                      <ArtifactSummaryInline artifacts={dep.artifacts} />
                    </TableCell>
                    <TableCell>
                      <DeploymentExternalUrlsInline urls={dep.externalUrls} />
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  )
}
