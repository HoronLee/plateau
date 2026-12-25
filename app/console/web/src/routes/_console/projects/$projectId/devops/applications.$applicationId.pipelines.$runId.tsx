import { createFileRoute } from "@tanstack/react-router"

import { RunDetailView } from "@/features/devops/components/run-detail"

interface AppRunDetailSearch {
  task?: string
  step?: string
}

function parseAppRunDetailSearch(search: Record<string, unknown>): AppRunDetailSearch {
  const task = typeof search.task === "string" && search.task.trim() ? search.task.trim() : undefined
  const step = typeof search.step === "string" && search.step.trim() ? search.step.trim() : undefined
  return { task, step }
}

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/applications/$applicationId/pipelines/$runId"
)({
  validateSearch: parseAppRunDetailSearch,
  component: ApplicationRunDetailPage,
})

function ApplicationRunDetailPage() {
  const { projectId, applicationId, runId } = Route.useParams()
  const { task, step } = Route.useSearch()
  const navigate = Route.useNavigate()

  return (
    <RunDetailView
      projectId={projectId}
      applicationId={applicationId}
      runId={runId}
      searchTask={task}
      searchStep={step}
      onUpdateSearch={({ task: nextTask, step: nextStep }) =>
        void navigate({ search: { task: nextTask, step: nextStep }, replace: true })
      }
    />
  )
}
