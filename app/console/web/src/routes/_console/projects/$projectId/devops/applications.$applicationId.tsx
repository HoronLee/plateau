import { createFileRoute, Outlet } from "@tanstack/react-router"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/$applicationId")({
  component: ApplicationLayout,
})

function ApplicationLayout() {
  const { projectId, applicationId } = Route.useParams()
  return <Outlet key={`${projectId}/${applicationId}`} />
}
