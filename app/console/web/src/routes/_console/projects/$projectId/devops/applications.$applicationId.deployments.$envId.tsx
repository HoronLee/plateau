import { createFileRoute } from "@tanstack/react-router"

import { DeploymentDetailView } from "@/features/devops/components/deployment-detail"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/applications/$applicationId/deployments/$envId"
)({
  validateSearch: (search): { from?: "env" } => ({
    from: search.from === "env" ? "env" : undefined,
  }),
  component: ApplicationDeploymentDetailPage,
})

function ApplicationDeploymentDetailPage() {
  const { projectId, applicationId, envId } = Route.useParams()
  const { from } = Route.useSearch()
  return (
    <DeploymentDetailView
      projectId={projectId}
      applicationId={applicationId}
      envId={envId}
      fromEnv={from === "env"}
    />
  )
}
