import {
  AppWindow,
  Box,
  Boxes,
  Building2,
  Cloud,
  FolderKanban,
  GitBranch,
  KeyRound,
  Layers,
  LayoutDashboard,
  ListChecks,
  Package,
  PlayCircle,
  Rocket,
  Settings,
  ShieldCheck,
  Users,
  type LucideIcon,
} from "lucide-react"

import type { FileRoutesByTo } from "@/routeTree.gen"

export type ConsoleScope = "organization" | "project"

export const ORGANIZATION_HOME = "/orgs/$orgId/projects"
export const PROJECT_HOME = "/projects/$projectId"

interface NavLabel {
  label: string
  icon: LucideIcon
}

export interface ConsolePage extends NavLabel {
  to: Extract<keyof FileRoutesByTo, `/orgs/$orgId${string}` | `/projects/$projectId${string}`>
}

export type ConsoleNavItem = ConsolePage | (NavLabel & { disabledReason: string })

export interface ConsoleNavSection {
  id: string
  label?: string
  items: readonly ConsoleNavItem[]
}

export interface ConsoleModuleGroup extends NavLabel {
  category?: string
  quickAccess?: boolean
  sections?: readonly ConsoleNavSection[]
  items: readonly [defaultPage: ConsolePage, ...rest: ConsoleNavItem[]]
}

export type ConsoleEntry = ConsolePage | ConsoleModuleGroup

const DEVOPS_SECTIONS: readonly ConsoleNavSection[] = [
  {
    id: "workspace",
    items: [
      { label: "应用工作台", icon: AppWindow, to: "/projects/$projectId/devops" },
      { label: "仓库连接", icon: GitBranch, to: "/projects/$projectId/devops/repositories" },
    ],
  },
  {
    id: "ci",
    label: "持续集成 CI",
    items: [
      { label: "流水线运行", icon: PlayCircle, disabledReason: "即将支持" },
      { label: "构建缓存与制品", icon: Package, disabledReason: "即将支持" },
    ],
  },
  {
    id: "cd",
    label: "持续部署 CD",
    items: [
      { label: "部署环境", icon: Rocket, disabledReason: "即将支持" },
    ],
  },
]

const DEVOPS_ITEMS = DEVOPS_SECTIONS.flatMap((section) => section.items) as unknown as readonly [
  defaultPage: ConsolePage,
  ...rest: ConsoleNavItem[],
]

export const CONSOLE_MODULE_REGISTRY: Record<ConsoleScope, readonly ConsoleEntry[]> = {
  organization: [
    {
      label: "组织管理",
      icon: Building2,
      items: [
        { label: "项目", icon: FolderKanban, to: ORGANIZATION_HOME },
        { label: "成员与权限", icon: Users, to: "/orgs/$orgId/members" },
        { label: "组织设置", icon: Settings, to: "/orgs/$orgId/settings" },
      ],
    },
  ],
  project: [
    { label: "概览", icon: LayoutDashboard, to: PROJECT_HOME },
    {
      label: "DevOps",
      icon: Layers,
      quickAccess: true,
      sections: DEVOPS_SECTIONS,
      items: DEVOPS_ITEMS,
    },
    {
      label: "Cloud Run",
      icon: Cloud,
      category: "计算",
      quickAccess: true,
      items: [
        { label: "服务", icon: Box, to: "/projects/$projectId/cloudrun" },
        { label: "作业", icon: ListChecks, disabledReason: "即将支持" },
        { label: "工作器池", icon: Boxes, disabledReason: "即将支持" },
      ],
    },
    {
      label: "IAM 与管理",
      icon: ShieldCheck,
      category: "管理",
      quickAccess: true,
      items: [
        { label: "成员授权", icon: Users, to: "/projects/$projectId/iam" },
        { label: "服务账号", icon: KeyRound, to: "/projects/$projectId/service-accounts" },
        { label: "项目设置", icon: Settings, to: "/projects/$projectId/settings" },
      ],
    },
  ],
}

export const PROJECT_QUICK_ACCESS = CONSOLE_MODULE_REGISTRY.project.filter(
  (entry): entry is ConsoleModuleGroup => "items" in entry && !!entry.quickAccess
)

export function getEntryTarget(entry: ConsoleEntry) {
  return "items" in entry ? entry.items[0].to : entry.to
}

export function getModuleSections(group: ConsoleModuleGroup): readonly ConsoleNavSection[] {
  return group.sections ?? [{ id: "default", items: group.items }]
}

export function matchConsoleNavigation(scope: ConsoleScope, fullPath: string) {
  let bestMatch: { entry: ConsoleEntry; page: ConsolePage; score: number } | undefined
  for (const entry of CONSOLE_MODULE_REGISTRY[scope]) {
    if ("items" in entry) {
      for (const item of entry.items) {
        if ("to" in item && isConsoleNavActive(fullPath, item.to)) {
          const score = item.to.length
          if (!bestMatch || score > bestMatch.score) {
            bestMatch = { entry, page: item, score }
          }
        }
      }
    } else if (isConsoleNavActive(fullPath, entry.to, true)) {
      const score = entry.to.length
      if (!bestMatch || score > bestMatch.score) {
        bestMatch = { entry, page: entry, score }
      }
    }
  }
  return bestMatch ? { entry: bestMatch.entry, page: bestMatch.page } : undefined
}

export function getNavigationCommands(scope: ConsoleScope) {
  return CONSOLE_MODULE_REGISTRY[scope].flatMap<ConsolePage>((entry) => {
    if ("to" in entry) return [entry]
    const [first, ...rest] = entry.items
    return [
      { label: `${entry.label} · ${first.label}`, icon: entry.icon, to: first.to },
      ...rest.filter((item): item is ConsolePage => "to" in item),
    ]
  })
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
