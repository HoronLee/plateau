import { createFileRoute } from "@tanstack/react-router"

import { RunDetailView } from "@/features/devops/components/run-detail"

interface RunDetailSearch {
  task?: string
  step?: string
  from?: "runs"
}

function parseRunDetailSearch(search: Record<string, unknown>): RunDetailSearch {
  const task = typeof search.task === "string" && search.task.trim() ? search.task.trim() : undefined
  const step = typeof search.step === "string" && search.step.trim() ? search.step.trim() : undefined
  const from = search.from === "runs" ? "runs" : undefined
  return { task, step, from }
}

export const Route = createFileRoute("/_console/projects/$projectId/devops/runs/$runId")({
  validateSearch: parseRunDetailSearch,
  component: ProjectRunDetailPage,
})

function ProjectRunDetailPage() {
  const { projectId, runId } = Route.useParams()
  const { task, step, from } = Route.useSearch()
  const navigate = Route.useNavigate()

  return (
    <RunDetailView
      projectId={projectId}
      runId={runId}
      searchTask={task}
      searchStep={step}
      fromRuns={from === "runs"}
      onUpdateSearch={(next) => void navigate({ search: next, replace: true })}
    />
  )
}
