import { createFileRoute } from "@tanstack/react-router"

import { useApplication } from "@/features/devops/api"
import { ApplicationForm } from "@/features/devops/components/application-form"

export const Route = createFileRoute(
  "/_console/projects/$projectId/devops/applications/$applicationId/settings"
)({
  component: ApplicationSettingsPage,
})

function ApplicationSettingsPage() {
  const { projectId, applicationId } = Route.useParams()
  const application = useApplication(projectId, applicationId)
  return (
    <ApplicationForm
      key={`${projectId}/${applicationId}`}
      projectId={projectId}
      applicationQuery={application}
    />
  )
}
