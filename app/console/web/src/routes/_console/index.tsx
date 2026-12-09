import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { useEffect } from "react"

import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"

import {
  clearReauthState,
  createResourceManagerApi,
  GATEWAY_LOGOUT_PATH,
} from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import { useOrganizationsQuery } from "@/api/queries"
import { Button } from "@/components/ui/button"
import { readRecentContext } from "@/lib/resource-names"

export const Route = createFileRoute("/_console/")({
  component: ConsoleEntryRedirect,
})

function ConsoleEntryRedirect() {
  const navigate = useNavigate()
  const orgsQuery = useOrganizationsQuery(false)

  useEffect(() => {
    if (!orgsQuery.isSuccess) return
    const orgs = orgsQuery.data
    if (orgs.length === 0) {
      void navigate({ to: "/onboarding", replace: true })
      return
    }

    let cancelled = false
    const recent = readRecentContext()

    const routeToBestTarget = async () => {
      if (recent.projectId) {
        try {
          const proj = await createResourceManagerApi().projectService.GetProject(
            { name: ProjectName.format({ project: recent.projectId }) }
          )
          if (!cancelled && proj.state === "PROJECT_STATE_ACTIVE") {
            await navigate({
              to: "/projects/$projectId",
              params: { projectId: recent.projectId },
              replace: true,
            })
            return
          }
        } catch {
          // Fall back to organization view if recent project is no longer accessible.
        }
      }

      if (cancelled) return
      const matchedOrg =
        orgs.find((item) => item.organizationId === recent.orgId) ?? orgs[0]
      const targetOrgId = matchedOrg?.organizationId
      if (targetOrgId) {
        await navigate({
          to: "/orgs/$orgId/projects",
          params: { orgId: targetOrgId },
          replace: true,
        })
      }
    }

    void routeToBestTarget()
    return () => {
      cancelled = true
    }
  }, [orgsQuery.isSuccess, orgsQuery.data, navigate])

  if (orgsQuery.isError) {
    const feedback = resolveConsoleError(
      orgsQuery.error,
      "加载组织列表失败。"
    )
    return (
      <div className="rounded-lg border border-border bg-card p-6">
        <h1 className="text-[18px] font-semibold text-foreground">
          无法加载云工作台目录
        </h1>
        <p className="mt-1.5 text-[14px] text-muted-foreground">
          {feedback.message}
        </p>
        <div className="mt-4 flex flex-wrap items-center gap-2.5">
          <Button
            type="button"
            variant="outline"
            onClick={() => void orgsQuery.refetch()}
          >
            重试加载
          </Button>
          {feedback.isUnauthenticated && (
            <Button
              type="button"
              onClick={() => {
                clearReauthState()
                window.location.assign(GATEWAY_LOGOUT_PATH)
              }}
            >
              重新登录
            </Button>
          )}
        </div>
      </div>
    )
  }

  return (
    <div className="space-y-3 py-6">
      <div className="h-6 w-48 animate-pulse rounded-md bg-muted" />
      <div className="h-4 w-72 animate-pulse rounded-md bg-muted" />
    </div>
  )
}
