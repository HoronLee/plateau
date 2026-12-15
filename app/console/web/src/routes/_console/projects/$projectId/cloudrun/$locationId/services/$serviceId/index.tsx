import { createFileRoute, redirect } from "@tanstack/react-router"
import { ServiceDetail } from "@/features/cloudrun/components/service-detail"
import { serviceSearch } from "@/features/cloudrun/service-model"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/$locationId/services/$serviceId/")({
  validateSearch: serviceSearch,
  beforeLoad: ({ params, search }) => {
    if (search.tab === "logs") {
      throw redirect({
        to: "/projects/$projectId/cloudrun/$locationId/services/$serviceId/logs",
        params, search: { revision: search.revision }, replace: true,
      })
    }
  },
  component: ServiceDetailPage,
})

function ServiceDetailPage() {
  const { serviceName } = Route.useRouteContext()
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return <ServiceDetail key={serviceName} serviceName={serviceName} search={search}
    onChange={(next) => void navigate({ search: next })} />
}
