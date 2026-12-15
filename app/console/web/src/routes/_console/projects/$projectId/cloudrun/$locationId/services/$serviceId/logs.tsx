import { createFileRoute } from "@tanstack/react-router"
import { ServiceLogs } from "@/features/cloudrun/components/service-logs"
import { logSearch } from "@/features/cloudrun/service-model"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/logs")({
  validateSearch: logSearch,
  component: ServiceLogsPage,
})

function ServiceLogsPage() {
  const { serviceName } = Route.useRouteContext()
  const { revision } = Route.useSearch()
  const navigate = Route.useNavigate()
  return <ServiceLogs key={serviceName} serviceName={serviceName} revisionId={revision}
    onRevisionChange={(revision) => void navigate({ search: { revision } })} />
}
