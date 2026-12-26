import { createFileRoute } from "@tanstack/react-router"
import { useMemo, type ReactNode } from "react"

import { PageHeader } from "@/components/brand/console-brand-mark"
import { RequestError } from "@/features/cloudrun/components/status-badges"
import { useApplications } from "@/features/devops/api"
import { RunControls, RunRefresh } from "@/features/devops/components/run-controls"
import { RunHistory, useRunPage } from "@/features/devops/components/run-history"
import { extractApplicationId } from "@/features/devops/model"
import { projectRunFilters, type ProjectRunFilters } from "@/features/devops/run-filters"

export const Route = createFileRoute("/_console/projects/$projectId/devops/runs/")({
  validateSearch: projectRunFilters,
  component: ProjectRunsPage,
})

function ProjectRunsPage() {
  const { projectId } = Route.useParams()
  const { app, ref, state } = Route.useSearch()
  const applications = useApplications(projectId)
  const options = useMemo(() => {
    const names = new Map<string, string>()
    for (const item of applications.data ?? []) {
      const id = extractApplicationId(item.name)
      if (id) names.set(id, item.displayName || id)
    }
    return names
  }, [applications.data])

  return (
    <ProjectRuns key={JSON.stringify([projectId, app, ref, state])} projectId={projectId}
      filters={{ app, ref, state }} applications={options}>
      {applications.isPending && <p role="status" className="text-sm text-muted-foreground">正在加载应用…</p>}
      {applications.isError && <RequestError error={applications.error} retry={applications.refetch} />}
    </ProjectRuns>
  )
}

function ProjectRuns({ projectId, filters, applications, children }: {
  projectId: string
  filters: ProjectRunFilters
  applications: ReadonlyMap<string, string>
  children: ReactNode
}) {
  const navigate = Route.useNavigate()
  const page = useRunPage(projectId, {
    applicationId: filters.app,
    targetBranch: filters.ref,
    state: filters.state,
  })
  const branches = new Set<string>()
  if (filters.ref) branches.add(filters.ref)
  if (page.query.isSuccess) {
    for (const run of page.query.data.pipelineRuns) {
      if (run.targetBranch) branches.add(run.targetBranch)
    }
  }

  function update(patch: ProjectRunFilters) {
    void navigate({ search: { ...filters, ...patch }, replace: true })
  }

  return (
    <div className="min-w-0 space-y-4">
      <PageHeader title="流水线" action={
        <RunRefresh refreshing={page.query.isFetching} onRefresh={page.query.refetch} />
      } />
      <RunControls label="应用" options={applications} value={filters.app} onSelect={(app) => update({ app })}
        branches={branches} filters={filters} onFilter={update}
        onReset={() => void navigate({ search: {}, replace: true })} />
      {children}
      <RunHistory projectId={projectId} applications={applications} page={page} />
    </div>
  )
}
