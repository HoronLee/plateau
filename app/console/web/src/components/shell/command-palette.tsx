import { Command as CommandPrimitive } from "cmdk"
import {
  Building2,
  ExternalLink,
  FolderKanban,
  KeyRound,
  LayoutDashboard,
  Monitor,
  Moon,
  Plus,
  Search,
  Settings,
  ShieldCheck,
  Sun,
  Users,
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

export interface CommandPaletteProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  organizations: Organization[]
  projects: Project[]
  activeOrgId?: string
  activeProjectId?: string
  onNavigate: (to: string) => void
  onRequestCreateOrg: () => void
  onRequestCreateProject: () => void
}

export function CommandPalette({
  open,
  onOpenChange,
  organizations,
  projects,
  activeOrgId,
  activeProjectId,
  onNavigate,
  onRequestCreateOrg,
  onRequestCreateProject,
}: CommandPaletteProps) {
  const { setMode } = useTheme()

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
          搜索并跳转组织、项目、IAM 与控制台操作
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

            {activeProjectId && (
              <CommandPrimitive.Group
                heading="当前项目导航"
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() => onNavigate(`/projects/${activeProjectId}`))
                  }
                >
                  <LayoutDashboard className="size-4 text-muted-foreground" />
                  <span>项目概览</span>
                </PaletteItem>
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() =>
                      onNavigate(`/projects/${activeProjectId}/iam`)
                    )
                  }
                >
                  <ShieldCheck className="size-4 text-muted-foreground" />
                  <span>成员授权</span>
                </PaletteItem>
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() =>
                      onNavigate(
                        `/projects/${activeProjectId}/service-accounts`
                      )
                    )
                  }
                >
                  <KeyRound className="size-4 text-muted-foreground" />
                  <span>服务账号</span>
                </PaletteItem>
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() =>
                      onNavigate(`/projects/${activeProjectId}/settings`)
                    )
                  }
                >
                  <Settings className="size-4 text-muted-foreground" />
                  <span>项目设置</span>
                </PaletteItem>
              </CommandPrimitive.Group>
            )}

            {activeOrgId && (
              <CommandPrimitive.Group
                heading="当前组织导航"
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() => onNavigate(`/orgs/${activeOrgId}/projects`))
                  }
                >
                  <FolderKanban className="size-4 text-muted-foreground" />
                  <span>组织项目列表</span>
                </PaletteItem>
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() => onNavigate(`/orgs/${activeOrgId}/members`))
                  }
                >
                  <Users className="size-4 text-muted-foreground" />
                  <span>组织成员管理</span>
                </PaletteItem>
                <PaletteItem
                  onSelect={() =>
                    runAndClose(() => onNavigate(`/orgs/${activeOrgId}/settings`))
                  }
                >
                  <Settings className="size-4 text-muted-foreground" />
                  <span>组织设置</span>
                </PaletteItem>
              </CommandPrimitive.Group>
            )}

            {projects.length > 0 && (
              <CommandPrimitive.Group
                heading="切换项目"
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                {projects.map((proj) => {
                  const pid = proj.projectId ?? ""
                  if (!pid) return null
                  return (
                    <PaletteItem
                      key={pid}
                      value={`project ${proj.displayName ?? ""} ${pid}`}
                      onSelect={() =>
                        runAndClose(() => onNavigate(`/projects/${pid}`))
                      }
                    >
                      <FolderKanban className="size-4 text-muted-foreground" />
                      <span className="truncate">
                        {proj.displayName || pid}
                      </span>
                      <span className="ml-auto font-mono text-[13px] text-muted-foreground">
                        {pid}
                      </span>
                    </PaletteItem>
                  )
                })}
              </CommandPrimitive.Group>
            )}

            {organizations.length > 0 && (
              <CommandPrimitive.Group
                heading="切换组织"
                className="px-1 py-1.5 text-[13px] font-medium text-muted-foreground [&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:pb-1"
              >
                {organizations.map((org) => {
                  const oid = org.organizationId ?? ""
                  if (!oid) return null
                  return (
                    <PaletteItem
                      key={oid}
                      value={`organization ${org.displayName ?? ""} ${oid}`}
                      onSelect={() =>
                        runAndClose(() => onNavigate(`/orgs/${oid}/projects`))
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
              {activeOrgId && (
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
