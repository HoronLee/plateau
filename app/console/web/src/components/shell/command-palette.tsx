import { useNavigate } from "@tanstack/react-router"
import { Command as CommandPrimitive } from "cmdk"
import {
  Building2,
  ExternalLink,
  FolderKanban,
  Monitor,
  Moon,
  Plus,
  Search,
  Sun,
} from "lucide-react"
import { useEffect } from "react"
import type {
  Organization,
  Project,
} from "@plateau/api/plateau/resourcemanager/v1"

import { resolveAccountCenterUrl } from "@/api/client"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "@/components/ui/dialog"
import { useTheme } from "@/lib/theme"
import { getNavigationCommands, type ApplicationNavigation } from "@/modules/registry"

const projectItems = getNavigationCommands("project")
const organizationItems = getNavigationCommands("organization")

export interface CommandPaletteProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizations: Organization[]
  projects: Project[]
  activeOrgId?: string
  activeProjectId?: string
  application?: ApplicationNavigation
  onSelectOrganization: (orgId: string) => void
  onSelectProject: (projectId: string) => void
  onRequestCreateOrg: () => void
  onRequestCreateProject?: () => void
}

export function CommandPalette({
  open,
  onOpenChange,
  organizations,
  projects,
  activeOrgId,
  activeProjectId,
  application,
  onSelectOrganization,
  onSelectProject,
  onRequestCreateOrg,
  onRequestCreateProject,
}: CommandPaletteProps) {
  const { setMode } = useTheme()
  const navigate = useNavigate()
  const navigationGroups = [
    {
      context: "应用",
      params: application?.params,
      items: application?.sections.flatMap((section) => section.items) ?? [],
    },
    {
      context: "项目",
      params: activeProjectId ? { projectId: activeProjectId } : undefined,
      items: projectItems,
    },
    {
      context: "组织",
      params: activeOrgId ? { orgId: activeOrgId } : undefined,
      items: organizationItems,
    },
  ]
  const otherProjects = projects.filter((project) => project.projectId !== activeProjectId)
  const otherOrganizations = organizations.filter((org) => org.organizationId !== activeOrgId)

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault()
        onOpenChange(!open)
      }
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [open, onOpenChange])

  const runAndClose = (fn: () => void) => {
    onOpenChange(false)
    fn()
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showCloseButton={false}
        className="overflow-hidden p-0 sm:max-w-[540px]"
      >
        <DialogTitle className="sr-only">快速搜索与导航</DialogTitle>
        <DialogDescription className="sr-only">
          搜索组织、项目、模块页面或快捷操作
        </DialogDescription>
        <CommandPrimitive className="flex h-full w-full flex-col overflow-hidden bg-popover text-popover-foreground">
          <div className="flex items-center gap-2 border-b border-border px-3">
            <Search
              className="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
            <CommandPrimitive.Input
              placeholder="搜索项目、组织或快捷操作…"
              className="flex h-11 w-full bg-transparent text-[14px] outline-none placeholder:text-muted-foreground"
            />
          </div>
          <CommandPrimitive.List className="max-h-[360px] overflow-y-auto p-2">
            <CommandPrimitive.Empty className="py-8 text-center text-[13px] text-muted-foreground">
              未找到匹配的导航项或资源。
            </CommandPrimitive.Empty>

            {navigationGroups.map(({ context, params, items }) => params && (
              <CommandPrimitive.Group
                key={context}
                heading={`当前${context}导航`}
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                {items.map((item) => (
                  <PaletteItem
                    key={item.to}
                    value={`${context}${item.label}`}
                    onSelect={() => runAndClose(() => void navigate({ to: item.to, params }))}
                  >
                    <item.icon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                    <span>{item.label}</span>
                  </PaletteItem>
                ))}
              </CommandPrimitive.Group>
            ))}

            {otherProjects.length > 0 && (
              <CommandPrimitive.Group
                heading="切换项目"
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                {otherProjects.map((proj) => {
                  const pid = proj.projectId ?? ""
                  if (!pid) return null
                  return (
                    <PaletteItem
                      key={pid}
                      value={`project ${proj.displayName ?? ""} ${pid}`}
                      onSelect={() =>
                        runAndClose(() => onSelectProject(pid))
                      }
                    >
                      <FolderKanban className="size-4 text-muted-foreground" />
                      <span className="truncate">
                        {proj.displayName || pid}
                      </span>
                      <span className="ml-auto max-w-1/2 truncate font-mono text-[13px] text-muted-foreground">
                        {pid}
                      </span>
                    </PaletteItem>
                  )
                })}
              </CommandPrimitive.Group>
            )}

            {otherOrganizations.length > 0 && (
              <CommandPrimitive.Group
                heading="切换组织"
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                {otherOrganizations.map((org) => {
                  const oid = org.organizationId ?? ""
                  if (!oid) return null
                  return (
                    <PaletteItem
                      key={oid}
                      value={`organization ${org.displayName ?? ""} ${oid}`}
                      onSelect={() =>
                        runAndClose(() => onSelectOrganization(oid))
                      }
                    >
                      <Building2 className="size-4 text-muted-foreground" />
                      <span className="truncate">
                        {org.displayName || oid}
                      </span>
                      <span className="ml-auto text-[13px] text-muted-foreground">
                        {org.kind === "ORGANIZATION_KIND_PERSONAL"
                          ? "个人"
                          : "团队"}
                      </span>
                    </PaletteItem>
                  )
                })}
              </CommandPrimitive.Group>
            )}

            <CommandPrimitive.Group
              heading="快捷操作"
              className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
            >
              {activeOrgId && onRequestCreateProject && (
                <PaletteItem
                  onSelect={() => runAndClose(onRequestCreateProject)}
                >
                  <Plus className="size-4 text-muted-foreground" />
                  <span>在当前组织下创建项目…</span>
                </PaletteItem>
              )}
              <PaletteItem onSelect={() => runAndClose(onRequestCreateOrg)}>
                <Plus className="size-4 text-muted-foreground" />
                <span>创建新团队组织…</span>
              </PaletteItem>
              <PaletteItem
                value="theme light latte 外观切换为亮色（Latte）"
                onSelect={() => runAndClose(() => setMode("light"))}
              >
                <Sun className="size-4 text-muted-foreground" />
                <span>外观切换为亮色（Latte）</span>
              </PaletteItem>
              <PaletteItem
                value="theme dark mocha 外观切换为暗色（Mocha）"
                onSelect={() => runAndClose(() => setMode("dark"))}
              >
                <Moon className="size-4 text-muted-foreground" />
                <span>外观切换为暗色（Mocha）</span>
              </PaletteItem>
              <PaletteItem
                value="theme system auto 外观跟随浏览器"
                onSelect={() => runAndClose(() => setMode("system"))}
              >
                <Monitor className="size-4 text-muted-foreground" />
                <span>外观跟随浏览器</span>
              </PaletteItem>
              <PaletteItem
                onSelect={() =>
                  runAndClose(() => {
                    window.open(
                      resolveAccountCenterUrl(),
                      "_blank",
                      "noopener,noreferrer"
                    )
                  })
                }
              >
                <ExternalLink className="size-4 text-muted-foreground" />
                <span>前往账号中心</span>
              </PaletteItem>
            </CommandPrimitive.Group>
          </CommandPrimitive.List>
        </CommandPrimitive>
      </DialogContent>
    </Dialog>
  )
}

function PaletteItem({
  children,
  onSelect,
  value,
}: {
  children: React.ReactNode
  onSelect: () => void
  value?: string
}) {
  return (
    <CommandPrimitive.Item
      value={value}
      onSelect={onSelect}
      className="flex cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-[14px] text-foreground select-none data-[selected=true]:bg-muted"
    >
      {children}
    </CommandPrimitive.Item>
  )
}
