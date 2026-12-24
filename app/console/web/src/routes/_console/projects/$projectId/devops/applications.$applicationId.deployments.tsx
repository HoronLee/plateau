import { createFileRoute, Link } from "@tanstack/react-router"
import { ExternalLink } from "lucide-react"

import { resolveConsoleError } from "@/api/errors"
import { PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { useApplication } from "@/features/devops/api"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/$applicationId/deployments")({
  validateSearch: (search): { environment?: string } => ({
    environment: typeof search.environment === "string" ? search.environment : undefined,
  }),
  component: ApplicationDeploymentsPage,
})

function ApplicationDeploymentsPage() {
  const params = Route.useParams()
  const { projectId, applicationId } = params
  const { environment } = Route.useSearch()
  const query = useApplication(projectId, applicationId)
  if (query.isError) return <p role="alert" className="text-sm text-status-danger">{resolveConsoleError(query.error).message}</p>
  if (!query.data) return <p className="text-sm text-muted-foreground">正在加载部署目标…</p>

  const app = query.data
  const targets = app.delivery?.targets ?? []
  const rows = environment ? targets.filter((t) => t.environment === environment) : targets
  const statuses = new Map(app.targetStatuses?.map((s) => [s.environment, s]))

  return (
    <div className="space-y-5">
      <PageHeader
        title="部署"
        description={app.displayName || applicationId}
        action={
          <Button asChild variant="outline">
            <Link to="/projects/$projectId/devops/applications/$applicationId/settings" params={params}>应用设置</Link>
          </Button>
        }
      />
      {environment && (
        <Link to={Route.to} params={params} search={{}} className="inline-block text-sm text-brand hover:underline">查看全部环境</Link>
      )}
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">{environment ? `未关联环境「${environment}」` : "此应用未配置部署目标。"}</p>
      ) : (
        <div className="divide-y divide-border rounded-lg border border-border bg-card">
          {rows.map((target) => {
            const status = statuses.get(target.environment)
            return (
              <section key={target.environment} className="space-y-4 p-4 sm:p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h2 className="text-lg font-semibold wrap-anywhere">{target.environment}</h2>
                  {status?.argoUrl ? (
                    <a href={status.argoUrl} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-sm text-brand hover:underline">
                      查看 Argo CD<ExternalLink className="size-3.5" aria-hidden="true" />
                    </a>
                  ) : (
                    <span className="text-[13px] text-muted-foreground">{status?.argoApplication || (app.reconciling ? "正在关联 Argo CD…" : "暂无 Argo CD 关联")}</span>
                  )}
                </div>
                <dl className="grid grid-cols-2 gap-4 text-sm wrap-anywhere lg:grid-cols-[1fr_1.4fr_1fr_2fr_1fr] [&_dt]:mb-1 [&_dt]:text-[13px] [&_dt]:text-muted-foreground">
                  <div><dt>地域</dt><dd>{target.location || "local"}</dd></div>
                  <div>
                    <dt>部署仓库</dt>
                    <dd>
                      <Link to="/projects/$projectId/devops/settings/repositories" params={{ projectId }} search={{ repo: target.connRef }} className="text-brand hover:underline">
                        {target.connRef}
                      </Link>
                    </dd>
                  </div>
                  <div><dt>Git 引用</dt><dd className="font-mono">{target.targetRevision || "HEAD"}</dd></div>
                  <div><dt>清单路径</dt><dd className="font-mono">{target.path}</dd></div>
                  <div><dt>同步方式</dt><dd>{target.autoSync === false ? "手动同步" : "自动同步"}</dd></div>
                </dl>
              </section>
            )
          })}
        </div>
      )}
    </div>
  )
}
