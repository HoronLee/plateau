import { createFileRoute } from "@tanstack/react-router"
import { DeployService } from "@/features/cloudrun/components/deploy-service"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/new")({
  validateSearch: (search): { location?: string } =>
    typeof search.location === "string" ? { location: search.location } : {},
  component: NewServicePage,
})

function NewServicePage() {
  const { projectId } = Route.useParams()
  const { location } = Route.useSearch()
  return <DeployService key={projectId} projectId={projectId} initialLocationId={location} />
}
