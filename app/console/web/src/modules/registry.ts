import {
  ArrowLeft,
  AppWindow,
  Box,
  Boxes,
  Building2,
  Cloud,
  FolderKanban,
  Globe,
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

import type { Application } from "@plateau/api/plateau/devops/v1"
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
  bottom?: boolean
  items: readonly ConsoleNavItem[]
}

export interface ConsoleModuleGroup extends NavLabel {
  category?: string
  quickAccess?: boolean
  sections?: readonly ConsoleNavSection[]
  items: readonly [defaultPage: ConsolePage, ...rest: ConsoleNavItem[]]
}

export type ConsoleEntry = ConsolePage | ConsoleModuleGroup

const applications = { label: "应用", icon: AppWindow, to: "/projects/$projectId/devops/applications" } as const
export const allApplications = { label: "全部应用", icon: ArrowLeft, to: applications.to } as const
const runs = { label: "流水线", icon: PlayCircle, to: "/projects/$projectId/devops/runs" } as const
const artifacts = { label: "制品", icon: Package, to: "/projects/$projectId/devops/artifacts" } as const
const environments = { label: "环境", icon: Globe, to: "/projects/$projectId/devops/environments" } as const
const settings = { label: "设置", icon: Settings, to: "/projects/$projectId/devops/settings/repositories" } as const

const devops: ConsoleModuleGroup = {
  label: "DevOps",
  icon: Layers,
  quickAccess: true,
  items: [applications, runs, artifacts, environments, settings],
  sections: [
    { id: "project", items: [applications, runs, artifacts, environments] },
    { id: "settings", bottom: true, items: [settings] },
  ],
}

const overview = {
  label: "概览",
  icon: LayoutDashboard,
  to: "/projects/$projectId/devops/applications/$applicationId/overview",
} as const

interface ApplicationPage extends ConsolePage {
  available?: (app: Application) => boolean
}

interface ApplicationSection extends ConsoleNavSection {
  items: readonly ApplicationPage[]
  available?: (app: Application) => boolean
}

const applicationSections: readonly ApplicationSection[] = [
  { id: "overview", items: [overview] },
  {
    id: "ci",
    label: "持续集成",
    items: [
      {
        label: "流水线",
        icon: PlayCircle,
        to: "/projects/$projectId/devops/applications/$applicationId/pipelines",
        available: (app) => Boolean(app.source?.connRef),
      },
      {
        label: "制品",
        icon: Package,
        to: "/projects/$projectId/devops/applications/$applicationId/artifacts",
        available: (app) => Boolean(app.artifact?.repo || app.source?.connRef),
      },
    ],
  },
  {
    id: "cd",
    label: "持续部署",
    available: (app) => Boolean(app.delivery?.targets?.length),
    items: [
      { label: "部署", icon: Rocket, to: "/projects/$projectId/devops/applications/$applicationId/deployments" },
    ],
  },
  {
    id: "settings",
    bottom: true,
    items: [
      { label: "应用设置", icon: Settings, to: "/projects/$projectId/devops/applications/$applicationId/settings" },
    ],
  },
]

export function getApplicationSections(app?: Application): ApplicationSection[] {
  return applicationSections.flatMap((section) => {
    if (section.available && (!app || !section.available(app))) {
      return []
    }
    const items = section.items.filter((item) => !item.available || (app && item.available(app)))
    return items.length > 0 ? [{ ...section, items }] : []
  })
}

export function getApplicationTarget(page: ConsolePage, app: Application) {
  for (const section of applicationSections) {
    const matched = section.items.find((item) => item === page || item.to === page.to)
    if (!matched) continue
    const sectionOk = !section.available || section.available(app)
    const itemOk = !matched.available || matched.available(app)
    return sectionOk && itemOk ? matched.to : overview.to
  }
  return overview.to
}

export interface ApplicationNavigation {
  params: { projectId: string; applicationId: string }
  label: string
  recent: readonly string[]
  sections: readonly ApplicationSection[]
}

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
    devops,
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
  // Match the file route template, not the pathname: /applications/new is a project page.
  if (scope === "project") {
    for (const section of applicationSections) {
      const page = section.items.find((item) => isConsoleNavActive(fullPath, item.to))
      if (page) return { entry: devops, page }
    }
  }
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
      ...rest.filter((item): item is ConsolePage => "to" in item).map((item) =>
        item === settings ? { ...item, label: "DevOps · 设置 · 仓库连接" } : item
      ),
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
