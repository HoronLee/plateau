import { createFileRoute } from "@tanstack/react-router"
import { ServiceList } from "@/features/cloudrun/components/service-list"

export const Route = createFileRoute("/_console/projects/$projectId/cloudrun/")({
  component: CloudRunPage,
})

function CloudRunPage() {
  const { projectId } = Route.useParams()
  return <ServiceList key={projectId} projectId={projectId} />
}
