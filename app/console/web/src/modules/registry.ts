import {
  Cloud,
  FolderKanban,
  KeyRound,
  LayoutDashboard,
  Settings,
  ShieldCheck,
  Users,
  type LucideIcon,
} from "lucide-react"

export type ConsoleScope = "organization" | "project"

export interface ConsoleNavItem {
  id: string
  label: string
  icon: LucideIcon
  buildHref: (scopeId: string) => string
  exact?: boolean
}

export interface ConsoleModuleGroup {
  id: string
  title?: string
  scope: ConsoleScope
  pinnedByDefault: boolean
  items: ReadonlyArray<ConsoleNavItem>
}

/**
 * Declarative module registry decoupling the Console App Shell from individual PCP cloud products.
 * Future products (PCR Cloud Run, PCS Cloud SQL, PCE Compute, PCN Network, PKE Kubernetes) register
 * new project-scoped groups here without modifying shell layout or topbar switching logic.
 */
export const CONSOLE_MODULE_REGISTRY: ReadonlyArray<ConsoleModuleGroup> = [
  {
    id: "org-directory",
    scope: "organization",
    pinnedByDefault: true,
    items: [
      {
        id: "org-projects",
        label: "项目",
        icon: FolderKanban,
        buildHref: (orgId) => `/orgs/${orgId}/projects`,
      },
      {
        id: "org-members",
        label: "成员与权限",
        icon: Users,
        buildHref: (orgId) => `/orgs/${orgId}/members`,
      },
      {
        id: "org-settings",
        label: "组织设置",
        icon: Settings,
        buildHref: (orgId) => `/orgs/${orgId}/settings`,
      },
    ],
  },
  {
    id: "project-overview",
    scope: "project",
    pinnedByDefault: true,
    items: [
      {
        id: "proj-overview",
        label: "概览",
        icon: LayoutDashboard,
        buildHref: (projectId) => `/projects/${projectId}`,
        exact: true,
      },
    ],
  },
  {
    id: "project-serverless",
    title: "无服务器",
    scope: "project",
    pinnedByDefault: true,
    items: [
      {
        id: "proj-cloudrun",
        label: "Cloud Run",
        icon: Cloud,
        buildHref: (projectId) => `/projects/${projectId}/cloudrun`,
      },
    ],
  },
  {
    id: "project-iam",
    title: "IAM 与管理",
    scope: "project",
    pinnedByDefault: true,
    items: [
      {
        id: "proj-iam-members",
        label: "成员授权",
        icon: ShieldCheck,
        buildHref: (projectId) => `/projects/${projectId}/iam`,
      },
      {
        id: "proj-service-accounts",
        label: "服务账号",
        icon: KeyRound,
        buildHref: (projectId) => `/projects/${projectId}/service-accounts`,
      },
      {
        id: "proj-settings",
        label: "项目设置",
        icon: Settings,
        buildHref: (projectId) => `/projects/${projectId}/settings`,
      },
    ],
  },
]

export function getModulesForScope(
  scope: ConsoleScope
): ReadonlyArray<ConsoleModuleGroup> {
  return CONSOLE_MODULE_REGISTRY.filter((group) => group.scope === scope)
}

export function isConsoleNavActive(
  pathname: string,
  targetHref: string,
  exact = false
): boolean {
  const cleanCurrent =
    pathname.length > 1 && pathname.endsWith("/")
      ? pathname.slice(0, -1)
      : pathname
  const cleanTarget =
    targetHref.length > 1 && targetHref.endsWith("/")
      ? targetHref.slice(0, -1)
      : targetHref
  if (exact) {
    return cleanCurrent === cleanTarget
  }
  return (
    cleanCurrent === cleanTarget || cleanCurrent.startsWith(`${cleanTarget}/`)
  )
}
