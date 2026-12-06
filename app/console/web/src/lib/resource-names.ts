import type {
  OrganizationRole,
  ProjectRole,
} from "@plateau/api/plateau/resourcemanager/v1"

const RECENT_CONTEXT_KEY = "plateau_console_recent_context"

export interface RecentConsoleContext {
  orgId?: string
  projectId?: string
}

export function orgResourceName(orgId: string): string {
  return `organizations/${orgId}`
}

export function extractOrgId(resourceName?: string | null): string {
  if (!resourceName) return ""
  const match = /^organizations\/([^/]+)$/.exec(resourceName.trim())
  return match ? match[1] : ""
}

export function projectResourceName(projectId: string): string {
  return `projects/${projectId}`
}

export function extractProjectId(resourceName?: string | null): string {
  if (!resourceName) return ""
  const match = /^projects\/([^/]+)$/.exec(resourceName.trim())
  return match ? match[1] : ""
}

export function serviceAccountResourceName(
  projectId: string,
  serviceAccountId: string
): string {
  return `projects/${projectId}/serviceAccounts/${serviceAccountId}`
}

export function normalizeSafeAvatarUrl(raw?: string | null): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (!trimmed) return null
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol === "https:") {
      return parsed.toString()
    }
    if (
      parsed.protocol === "http:" &&
      (parsed.hostname === "localhost" ||
        parsed.hostname === "127.0.0.1" ||
        parsed.hostname === "::1" ||
        parsed.hostname.endsWith(".localhost"))
    ) {
      return parsed.toString()
    }
  } catch {
    return null
  }
  return null
}

export function extractInitial(label?: string | null, fallback = "P"): string {
  const cleaned = (label ?? "").trim()
  if (!cleaned) return fallback
  const codePoint = Array.from(cleaned)[0]
  return codePoint ? codePoint.toUpperCase() : fallback
}

export function defaultPersonalOrgName(userDisplay?: string | null): string {
  const base = (userDisplay ?? "").trim()
  if (!base) return "Personal Organization"
  const short = base.includes("@") ? base.split("@", 1)[0] : base
  return `${short || "My"}'s Organization`
}

export function readRecentContext(): RecentConsoleContext {
  if (typeof window === "undefined") return {}
  try {
    const raw = window.localStorage.getItem(RECENT_CONTEXT_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Partial<RecentConsoleContext>
    return {
      orgId: typeof parsed.orgId === "string" ? parsed.orgId : undefined,
      projectId:
        typeof parsed.projectId === "string" ? parsed.projectId : undefined,
    }
  } catch {
    return {}
  }
}

export function saveRecentContext(next: RecentConsoleContext): void {
  if (typeof window === "undefined") return
  try {
    const current = readRecentContext()
    const merged: RecentConsoleContext = {
      orgId: next.orgId ?? current.orgId,
      projectId:
        "projectId" in next ? next.projectId : current.projectId,
    }
    window.localStorage.setItem(RECENT_CONTEXT_KEY, JSON.stringify(merged))
  } catch {
    // Ignore storage write errors.
  }
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return "—"
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return "—"
  return new Intl.DateTimeFormat("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(date)
}

export const ORGANIZATION_ROLE_OPTIONS: ReadonlyArray<{
  value: OrganizationRole
  label: string
  description: string
}> = [
  {
    value: "ORGANIZATION_ROLE_OWNER",
    label: "所有者",
    description: "管理组织信息、成员与全部项目",
  },
  {
    value: "ORGANIZATION_ROLE_ADMIN",
    label: "管理员",
    description: "管理非所有者成员与全部项目",
  },
  {
    value: "ORGANIZATION_ROLE_MEMBER",
    label: "成员",
    description: "查看组织目录，按项目授权访问资源",
  },
]

export const PROJECT_ROLE_OPTIONS: ReadonlyArray<{
  value: ProjectRole
  label: string
  description: string
}> = [
  {
    value: "PROJECT_ROLE_ADMIN",
    label: "管理员",
    description: "管理项目信息、成员权限、服务账号与资源",
  },
  {
    value: "PROJECT_ROLE_EDITOR",
    label: "编辑者",
    description: "查看并修改项目内的服务与资源配置",
  },
  {
    value: "PROJECT_ROLE_VIEWER",
    label: "查看者",
    description: "只读查看项目信息与资源状态",
  },
]

export function formatOrgRole(role?: OrganizationRole): string {
  switch (role) {
    case "ORGANIZATION_ROLE_OWNER":
      return "所有者"
    case "ORGANIZATION_ROLE_ADMIN":
      return "管理员"
    case "ORGANIZATION_ROLE_MEMBER":
      return "成员"
    default:
      return "未知"
  }
}

export function formatProjectRole(role?: ProjectRole): string {
  switch (role) {
    case "PROJECT_ROLE_ADMIN":
      return "管理员"
    case "PROJECT_ROLE_EDITOR":
      return "编辑者"
    case "PROJECT_ROLE_VIEWER":
      return "查看者"
    default:
      return "未知"
  }
}
