import { createFileRoute, redirect } from "@tanstack/react-router"

export const Route = createFileRoute("/_console/projects/$projectId/devops/")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: "/projects/$projectId/devops/applications", params, replace: true })
  },
})
