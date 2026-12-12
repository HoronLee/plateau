import { createFileRoute } from "@tanstack/react-router"
import { DeployService } from "@/features/cloudrun/components/deploy-service"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit")({
  component: EditServicePage,
})

function EditServicePage() {
  const { serviceName } = Route.useRouteContext()
  const { projectId, locationId } = Route.useParams()
  return <DeployService key={serviceName} projectId={projectId} initialLocationId={locationId} serviceName={serviceName} />
}
