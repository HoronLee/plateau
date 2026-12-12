import { createFileRoute, notFound } from "@tanstack/react-router"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import { serviceIdPattern } from "@/features/cloudrun/service-model"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId")({
  beforeLoad: ({ params }) => {
    const { projectId: project, locationId: location, serviceId: service } = params
    const parts = { project, location, service }
    if (ServiceName.containsWildcard(parts) || !serviceIdPattern.test(service)) {
      throw notFound()
    }
    return { serviceName: ServiceName.format(parts) }
  },
})
