import { createFileRoute } from "@tanstack/react-router"
import { DeployService } from "@/features/cloudrun/components/deploy-service"
import { editSearch, repairField } from "@/features/cloudrun/service-model"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/edit")({
  validateSearch: editSearch,
  component: EditServicePage,
})

function EditServicePage() {
  const { serviceName } = Route.useRouteContext()
  const { projectId, locationId } = Route.useParams()
  const { field } = Route.useSearch()
  return <DeployService key={serviceName} projectId={projectId} initialLocationId={locationId}
    serviceName={serviceName} focusField={repairField(field)} />
}
