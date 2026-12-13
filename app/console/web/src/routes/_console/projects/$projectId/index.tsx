import { createFileRoute, Link } from "@tanstack/react-router"
import { ArrowRight } from "lucide-react"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"

import { useOrganizationQuery, useProjectQuery } from "@/api/queries"
import { CopyableCode } from "@/components/brand/console-brand-mark"
import {
  getEntryTarget,
  ORGANIZATION_HOME,
  PROJECT_QUICK_ACCESS,
} from "@/modules/registry"

export const Route = createFileRoute("/_console/projects/$projectId/")({
  component: ProjectOverviewPage,
})

function ProjectOverviewPage() {
  const { projectId } = Route.useParams()
  const projectQuery = useProjectQuery(projectId)
  const parentOrgId = OrganizationName.tryParse(projectQuery.data?.parent ?? "")?.organization
  const orgQuery = useOrganizationQuery(parentOrgId)

  return (
    <div className="mx-auto max-w-2xl space-y-8 pt-8 sm:space-y-10 sm:pt-16 lg:pt-20">
      <header className="text-center">
        <h1 className="text-2xl leading-tight font-semibold text-balance">欢迎使用 Plateau Cloud</h1>
        <p className="mt-5 text-lg font-medium wrap-anywhere">
          {projectQuery.data?.displayName || projectId}
        </p>
        <dl className="mt-3 flex flex-wrap items-center justify-center gap-x-6 gap-y-2 text-[13px]">
          <div className="flex min-w-0 items-center gap-2">
            <dt className="shrink-0 text-muted-foreground">项目 ID</dt>
            <dd className="min-w-0">
              <CopyableCode
                key={projectId}
                value={projectId}
                className="align-middle [&>span]:break-all [&>span]:whitespace-normal"
              />
            </dd>
          </div>
          <div className="flex min-w-0 items-center gap-2">
            <dt className="shrink-0 text-muted-foreground">所属组织</dt>
            <dd className="min-w-0 wrap-anywhere">
              {parentOrgId ? (
                <Link
                  to={ORGANIZATION_HOME}
                  params={{ orgId: parentOrgId }}
                  className="text-brand underline-offset-4 hover:underline"
                >
                  {orgQuery.data?.displayName || parentOrgId}
                </Link>
              ) : "—"}
            </dd>
          </div>
        </dl>
      </header>

      <section aria-labelledby="quick-access" className="space-y-4 border-t border-border pt-6">
        <h2 id="quick-access" className="text-center text-lg font-semibold">快速访问</h2>
        <nav aria-labelledby="quick-access" className="grid gap-3 sm:grid-cols-2">
          {PROJECT_QUICK_ACCESS.map((entry) => (
            <Link
              key={entry.label}
              to={getEntryTarget(entry)}
              params={{ projectId }}
              className="group flex items-center gap-3 rounded-lg border border-border bg-card p-4 font-medium transition-colors duration-150 ease-out hover:border-border-strong hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring"
            >
              <entry.icon className="size-4 shrink-0 text-brand" aria-hidden="true" />
              {entry.label}
              <ArrowRight className="ml-auto size-4 text-muted-foreground group-hover:text-brand" aria-hidden="true" />
            </Link>
          ))}
        </nav>
      </section>
    </div>
  )
}
