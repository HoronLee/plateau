import { createFileRoute, Link } from "@tanstack/react-router"
import { ExternalLink } from "lucide-react"

import { resolveConsoleError } from "@/api/errors"
import { CopyableCode, PageHeader } from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { useApplication } from "@/features/devops/api"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/$applicationId/deployments")({
  validateSearch: (search): { env?: string } => ({
    env: typeof search.env === "string" ? search.env : undefined,
  }),
  component: ApplicationDeploymentsPage,
})

function ApplicationDeploymentsPage() {
  const params = Route.useParams()
  const { projectId, applicationId } = params
  const { env } = Route.useSearch()
  const query = useApplication(projectId, applicationId)
  if (query.isError) return <p role="alert" className="text-sm text-status-danger">{resolveConsoleError(query.error).message}</p>
  if (!query.data) return <p className="text-sm text-muted-foreground">正在加载部署目标…</p>

  const app = query.data
  const targets = app.delivery?.targets ?? []
  const rows = env ? targets.filter((t) => t.env === env) : targets
  const statuses = new Map(app.targetStatuses?.map((s) => [s.env, s]))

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
      {env && (
        <Link to={Route.to} params={params} search={{}} className="inline-block text-sm text-brand hover:underline">查看全部环境</Link>
      )}
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">{env ? `未关联环境「${env}」` : "此应用未配置部署目标。"}</p>
      ) : (
        <div className="divide-y divide-border rounded-lg border border-border bg-card">
          {rows.map((target) => {
            const status = statuses.get(target.env)
            const title = status?.envDisplayName || target.env
            return (
              <section key={target.env} className="space-y-4 p-4 sm:p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-baseline gap-2">
                    <h2 className="text-lg font-semibold wrap-anywhere">{title}</h2>
                    {status?.envDisplayName && status.envDisplayName !== target.env && (
                      <span className="font-mono text-xs text-muted-foreground">{target.env}</span>
                    )}
                  </div>
                  {status?.argoUrl ? (
                    <a
                      href={status.argoUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      aria-label={`在 Argo CD 中打开 ${target.env}`}
                      title="在 Argo CD 中打开"
                      className="inline-flex items-center gap-1 text-sm text-brand hover:underline"
                    >
                      Argo CD<ExternalLink className="size-3.5" aria-hidden="true" />
                    </a>
                  ) : (
                    <span className="text-[13px] text-muted-foreground wrap-anywhere">
                      {status?.argoApplication || (app.reconciling ? "正在关联 Argo CD…" : "暂无 Argo CD 关联")}
                    </span>
                  )}
                </div>
                <dl className="grid grid-cols-2 gap-4 text-sm wrap-anywhere lg:grid-cols-[0.9fr_1.3fr_1.2fr_0.9fr_1.6fr_0.9fr] [&_dt]:mb-1 [&_dt]:text-[13px] [&_dt]:text-muted-foreground">
                  <div><dt>地域</dt><dd>{status?.location || "—"}</dd></div>
                  <div>
                    <dt>命名空间</dt>
                    <dd>{status?.targetNamespace ? (
                      <CopyableCode value={status.targetNamespace} className="text-left [&>span]:whitespace-normal" />
                    ) : "—"}</dd>
                  </div>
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
