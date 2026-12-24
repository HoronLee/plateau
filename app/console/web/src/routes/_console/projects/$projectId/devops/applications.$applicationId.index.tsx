import { createFileRoute, redirect } from "@tanstack/react-router"

export const Route = createFileRoute("/_console/projects/$projectId/devops/applications/$applicationId/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/projects/$projectId/devops/applications/$applicationId/overview", params, replace: true })
  },
})
