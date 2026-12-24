import { useEffect, useState } from "react"

import { useApplication } from "@/features/devops/api"
import { getApplicationSections, type ApplicationNavigation } from "@/modules/registry"

function recentIds(key: string): string[] {
  try {
    const ids = JSON.parse(sessionStorage.getItem(key) ?? "[]")
    return Array.isArray(ids) ? ids.filter((id) => typeof id === "string") : []
  } catch {
    return []
  }
}

export function useApplicationNavigation(
  projectId?: string,
  applicationId?: string,
  userId?: string
): ApplicationNavigation | undefined {
  const app = useApplication(projectId, applicationId)
  const key = projectId && userId ? `plateau_console_apps:${userId}:${projectId}` : undefined
  const [history, setHistory] = useState<{ key: string; ids: string[] }>()
  const resolved = app.isSuccess
  useEffect(() => {
    if (!key || !applicationId || !resolved) return
    const ids = [applicationId, ...recentIds(key).filter((id) => id !== applicationId).slice(0, 4)]
    setHistory({ key, ids })
    try {
      sessionStorage.setItem(key, JSON.stringify(ids))
    } catch {
      // Navigation is still available when browser storage is disabled.
    }
  }, [key, applicationId, resolved])

  if (!projectId || !applicationId) return
  return {
    params: { projectId, applicationId },
    label: app.data?.displayName || applicationId,
    sections: getApplicationSections(app.data),
    recent: history && history.key === key ? history.ids : [],
  }
}
