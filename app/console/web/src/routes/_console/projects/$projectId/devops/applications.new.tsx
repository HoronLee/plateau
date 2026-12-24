import { createFileRoute } from "@tanstack/react-router"

import { ApplicationForm } from "@/features/devops/components/application-form"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/new")({
  component: NewApplicationPage,
})

function NewApplicationPage() {
  const { projectId } = Route.useParams()
  return <ApplicationForm key={projectId} projectId={projectId} />
}
