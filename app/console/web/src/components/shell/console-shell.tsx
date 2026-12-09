import { Link, useLocation, useNavigate } from "@tanstack/react-router"
import {
  AlertTriangle,
  Building2,
  Check,
  ChevronsUpDown,
  ExternalLink,
  FolderKanban,
  LogOut,
  Menu,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  Search,
} from "lucide-react"
import { useEffect, useState, type ReactNode } from "react"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"

import {
  GATEWAY_LOGOUT_PATH,
  resolveAccountCenterUrl,
} from "@/api/client"
import {
  useCurrentUserQuery,
  useOrganizationQuery,
  useOrganizationsQuery,
  useProjectQuery,
  useProjectsQuery,
} from "@/api/queries"
import {
  ConsoleBrandMark,
  SafeUserAvatar,
  ThemeModeMenu,
} from "@/components/brand/console-brand-mark"
import { CommandPalette } from "@/components/shell/command-palette"
import {
  CreateOrganizationDialog,
  CreateProjectDialog,
} from "@/components/shell/create-dialogs"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { saveRecentContext } from "@/lib/resource-names"
import { cn } from "@/lib/utils"
import {
  getModulesForScope,
  isConsoleNavActive,
  type ConsoleScope,
} from "@/modules/registry"

const SIDEBAR_COLLAPSED_KEY = "plateau_console_sidebar_collapsed"

function parseActiveIds(pathname: string): {
  orgId?: string
  projectId?: string
} {
  const orgMatch = /^\/orgs\/([^/]+)/.exec(pathname)
  if (orgMatch) {
    return { orgId: decodeURIComponent(orgMatch[1]) }
  }
  const projMatch = /^\/projects\/([^/]+)/.exec(pathname)
  if (projMatch) {
    return { projectId: decodeURIComponent(projMatch[1]) }
  }
  return {}
}

export function ConsoleShell({ children }: { children: ReactNode }) {
  const location = useLocation()
  const navigate = useNavigate()

  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(() => {
    try {
      return window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "1"
    } catch {
      return false
    }
  })
  const [mobileNavOpen, setMobileNavOpen] = useState(false)
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [createOrgOpen, setCreateOrgOpen] = useState(false)
  const [createProjectOpen, setCreateProjectOpen] = useState(false)

  const { orgId: routeOrgId, projectId: routeProjectId } = parseActiveIds(
    location.pathname
  )

  const userQuery = useCurrentUserQuery()
  const orgsQuery = useOrganizationsQuery(false)
  const activeProjectQuery = useProjectQuery(routeProjectId)

  const parentResource = activeProjectQuery.data?.parent
  const resolvedOrgId =
    routeOrgId ||
    (parentResource
      ? OrganizationName.tryParse(parentResource)?.organization
      : undefined) ||
    orgsQuery.data?.[0]?.organizationId

  const activeOrgQuery = useOrganizationQuery(resolvedOrgId)
  const projectsQuery = useProjectsQuery(resolvedOrgId, false)

  const activeOrg =
    activeOrgQuery.data ??
    orgsQuery.data?.find((item) => item.organizationId === resolvedOrgId)
  const activeProject = activeProjectQuery.data

  useEffect(() => {
    if (resolvedOrgId) {
      saveRecentContext({
        orgId: resolvedOrgId,
        projectId: routeProjectId,
      })
    }
  }, [resolvedOrgId, routeProjectId])

  const toggleSidebar = () => {
    setSidebarCollapsed((prev) => {
      const next = !prev
      try {
        window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? "1" : "0")
      } catch {
        // Ignore storage errors.
      }
      return next
    })
  }

  const scope: ConsoleScope = routeProjectId ? "project" : "organization"
  const scopeTargetId = routeProjectId ?? resolvedOrgId ?? ""
  const moduleGroups = getModulesForScope(scope)

  const user = userQuery.data
  const userDisplayName =
    user?.name || user?.nickname || user?.preferred_username || user?.email || "用户"

  const isOrgFrozen = activeOrg?.state === "ORGANIZATION_STATE_FROZEN"

  const navigateToPath = (to: string) => {
    setMobileNavOpen(false)
    void navigate({ to })
  }

  return (
    <div className="flex min-h-dvh flex-col bg-background text-foreground">
      {/* 48px Global Context Topbar */}
      <header className="sticky top-0 z-30 flex h-12 shrink-0 items-center justify-between border-b border-sidebar-border bg-sidebar px-3 sm:px-4">
        <div className="flex min-w-0 items-center gap-1.5 sm:gap-2">
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="md:hidden"
            onClick={() => setMobileNavOpen(true)}
            aria-label="打开导航菜单"
          >
            <Menu className="size-4" />
          </Button>

          {resolvedOrgId ? (
            <Link
              to="/orgs/$orgId/projects"
              params={{ orgId: resolvedOrgId }}
              className="rounded-md px-1 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <ConsoleBrandMark compact={false} />
            </Link>
          ) : (
            <Link
              to="/"
              className="rounded-md px-1 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <ConsoleBrandMark compact={false} />
            </Link>
          )}

          {/* Vercel-style Slash Context Breadcrumb Switcher */}
          {resolvedOrgId && (
            <nav
              aria-label="资源上下文切换"
              className="flex min-w-0 items-center gap-1 text-[14px]"
            >
              <span
                aria-hidden="true"
                className="px-0.5 text-muted-foreground/60 select-none"
              >
                /
              </span>

              {/* Organization Switcher */}
              <div className="flex min-w-0 items-center">
                <Link
                  to="/orgs/$orgId/projects"
                  params={{ orgId: resolvedOrgId }}
                  className={cn(
                    "max-w-[140px] truncate rounded-md px-2 py-1 text-[14px] font-medium transition-colors duration-150 ease-out hover:bg-muted sm:max-w-[200px]",
                    !routeProjectId ? "text-foreground" : "text-muted-foreground"
                  )}
                >
                  {activeOrg?.displayName || resolvedOrgId}
                </Link>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <button
                      type="button"
                      aria-label="切换组织"
                      className="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 ease-out hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <ChevronsUpDown className="size-3.5" />
                    </button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="start" className="w-64">
                    <DropdownMenuLabel className="text-[13px] font-medium text-muted-foreground">
                      切换组织
                    </DropdownMenuLabel>
                    {(orgsQuery.data ?? []).map((org) => {
                      const oid = org.organizationId ?? ""
                      if (!oid) return null
                      const selected = oid === resolvedOrgId
                      return (
                        <DropdownMenuItem
                          key={oid}
                          onSelect={() => navigateToPath(`/orgs/${oid}/projects`)}
                          className="flex items-center gap-2"
                        >
                          <Building2 className="size-4 shrink-0 text-muted-foreground" />
                          <span className="truncate">
                            {org.displayName || oid}
                          </span>
                          <span className="ml-auto text-[13px] text-muted-foreground">
                            {org.kind === "ORGANIZATION_KIND_PERSONAL"
                              ? "个人"
                              : "团队"}
                          </span>
                          {selected && (
                            <Check className="size-3.5 shrink-0 text-brand" />
                          )}
                        </DropdownMenuItem>
                      )
                    })}
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      onSelect={() => setCreateOrgOpen(true)}
                      className="gap-2 text-brand"
                    >
                      <Plus className="size-4" />
                      <span>新建团队组织…</span>
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>

              {/* Project Switcher */}
              <span
                aria-hidden="true"
                className="px-0.5 text-muted-foreground/60 select-none"
              >
                /
              </span>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <button
                    type="button"
                    className={cn(
                      "inline-flex max-w-[160px] items-center gap-1 rounded-md px-2 py-1 text-[14px] font-medium transition-colors duration-150 ease-out hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring sm:max-w-[220px]",
                      routeProjectId
                        ? "text-foreground"
                        : "text-muted-foreground"
                    )}
                  >
                    <span className="truncate">
                      {routeProjectId
                        ? activeProject?.displayName || routeProjectId
                        : "选择项目"}
                    </span>
                    <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
                  </button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-64">
                  <DropdownMenuLabel className="text-[13px] font-medium text-muted-foreground">
                    当前组织下属项目
                  </DropdownMenuLabel>
                  {(projectsQuery.data ?? []).length === 0 ? (
                    <div className="px-2 py-3 text-[13px] text-muted-foreground">
                      暂无项目
                    </div>
                  ) : (
                    (projectsQuery.data ?? []).map((proj) => {
                      const pid = proj.projectId ?? ""
                      if (!pid) return null
                      const selected = pid === routeProjectId
                      return (
                        <DropdownMenuItem
                          key={pid}
                          onSelect={() => navigateToPath(`/projects/${pid}`)}
                          className="flex items-center gap-2"
                        >
                          <FolderKanban className="size-4 shrink-0 text-muted-foreground" />
                          <span className="truncate">
                            {proj.displayName || pid}
                          </span>
                          {selected && (
                            <Check className="ml-auto size-3.5 shrink-0 text-brand" />
                          )}
                        </DropdownMenuItem>
                      )
                    })
                  )}
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    disabled={isOrgFrozen}
                    onSelect={() => setCreateProjectOpen(true)}
                    className="gap-2 text-brand"
                  >
                    <Plus className="size-4" />
                    <span>创建新项目…</span>
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </nav>
          )}
        </div>

        {/* Right Controls: Command Trigger + Theme + User Menu */}
        <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
          <button
            type="button"
            onClick={() => setPaletteOpen(true)}
            className="hidden h-8 w-52 items-center gap-2 rounded-md border border-border bg-background px-2.5 text-[13px] text-muted-foreground transition-colors duration-150 ease-out hover:border-border-strong hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring lg:inline-flex"
          >
            <Search className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="truncate">搜索跳转…</span>
            <kbd className="ml-auto rounded-sm border border-border bg-muted px-1.5 py-0.2 font-mono text-[13px] text-muted-foreground">
              ⌘K
            </kbd>
          </button>

          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="lg:hidden"
            onClick={() => setPaletteOpen(true)}
            aria-label="打开搜索与命令面板"
          >
            <Search className="size-4" />
          </Button>

          <ThemeModeMenu />

          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button
                type="button"
                aria-label="打开个人账号菜单"
                className="inline-flex items-center gap-2 rounded-md p-0.5 outline-none transition-colors duration-150 ease-out hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
              >
                <SafeUserAvatar
                  src={user?.picture}
                  name={userDisplayName}
                  size="sm"
                />
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-60">
              <div className="px-2.5 py-2">
                <p className="truncate text-[14px] font-medium text-foreground">
                  {userDisplayName}
                </p>
                {user?.email && (
                  <p className="truncate text-[13px] text-muted-foreground">
                    {user.email}
                  </p>
                )}
              </div>
              <DropdownMenuSeparator />
              <DropdownMenuItem asChild>
                <a
                  href={resolveAccountCenterUrl()}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="flex cursor-pointer items-center gap-2"
                >
                  <ExternalLink className="size-4 text-muted-foreground" />
                  <span>账号与安全设置</span>
                </a>
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onSelect={() => {
                  window.location.assign(GATEWAY_LOGOUT_PATH)
                }}
                className="gap-2 text-status-danger focus:text-status-danger"
              >
                <LogOut className="size-4" />
                <span>退出登录</span>
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </header>

      {/* Organization Frozen Read-Only Banner */}
      {isOrgFrozen && (
        <div
          role="status"
          className="flex items-center gap-2.5 border-b border-border bg-status-warning-bg px-4 py-2 text-[13px] text-status-warning"
        >
          <AlertTriangle className="size-4 shrink-0" aria-hidden="true" />
          <span className="font-medium">
            当前组织「{activeOrg?.displayName || resolvedOrgId}」已被平台冻结，全部资源与权限处于只读保护状态。
          </span>
          {activeOrg?.freezeReason && (
            <span className="truncate">
              冻结原因：{activeOrg.freezeReason}
            </span>
          )}
        </div>
      )}

      {/* Main Layout Body: Single-Column Collapsible Sidebar + Fluid Workspace */}
      <div className="flex flex-1">
        {scopeTargetId && (
          <aside
            className={cn(
              "hidden shrink-0 flex-col border-r border-sidebar-border bg-sidebar transition-[width] duration-150 ease-out md:flex",
              sidebarCollapsed ? "w-14" : "w-56"
            )}
          >
            <nav
              aria-label="控制台侧边导航"
              className="flex-1 space-y-5 overflow-y-auto px-2.5 py-4"
            >
              {moduleGroups.map((group) => (
                <div key={group.id} className="space-y-1">
                  {group.title && !sidebarCollapsed && (
                    <div className="px-2.5 pb-1 text-[13px] font-medium text-muted-foreground">
                      {group.title}
                    </div>
                  )}
                  {group.items.map((item) => {
                    const href = item.buildHref(scopeTargetId)
                    const active = isConsoleNavActive(
                      location.pathname,
                      href,
                      item.exact
                    )
                    const Icon = item.icon
                    const linkNode = (
                      <Link
                        key={item.id}
                        to={href}
                        className={cn(
                          "relative flex h-8 items-center gap-2.5 rounded-md px-2.5 text-[14px] transition-colors duration-150 ease-out",
                          active
                            ? "bg-card font-medium text-brand dark:bg-muted"
                            : "text-muted-foreground hover:bg-muted/70 hover:text-foreground",
                          sidebarCollapsed && "justify-center px-0"
                        )}
                      >
                        {active && (
                          <span
                            aria-hidden="true"
                            className="absolute top-1.5 bottom-1.5 left-0 w-0.5 rounded-full bg-brand"
                          />
                        )}
                        <Icon className="size-4 shrink-0" aria-hidden="true" />
                        {!sidebarCollapsed && (
                          <span className="truncate">{item.label}</span>
                        )}
                      </Link>
                    )

                    if (sidebarCollapsed) {
                      return (
                        <Tooltip key={item.id}>
                          <TooltipTrigger asChild>{linkNode}</TooltipTrigger>
                          <TooltipContent side="right">
                            {item.label}
                          </TooltipContent>
                        </Tooltip>
                      )
                    }
                    return linkNode
                  })}
                </div>
              ))}
            </nav>

            <div className="border-t border-sidebar-border p-2">
              <button
                type="button"
                onClick={toggleSidebar}
                className="inline-flex size-8 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 ease-out hover:bg-muted hover:text-foreground"
                aria-label={sidebarCollapsed ? "展开侧边栏" : "收起侧边栏"}
              >
                {sidebarCollapsed ? (
                  <PanelLeftOpen className="size-4 shrink-0" />
                ) : (
                  <PanelLeftClose className="size-4 shrink-0" />
                )}
              </button>
            </div>
          </aside>
        )}

        {/* Mobile Drawer Navigation */}
        <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
          <SheetContent
            side="left"
            className="w-64 bg-sidebar p-0 text-sidebar-foreground"
          >
            <SheetHeader className="border-b border-sidebar-border px-4 py-3 text-left">
              <SheetTitle>
                <ConsoleBrandMark />
              </SheetTitle>
            </SheetHeader>
            {scopeTargetId && (
              <nav className="space-y-4 p-3">
                {moduleGroups.map((group) => (
                  <div key={group.id} className="space-y-1">
                    {group.title && (
                      <div className="px-2.5 pb-1 text-[13px] font-medium text-muted-foreground">
                        {group.title}
                      </div>
                    )}
                    {group.items.map((item) => {
                      const href = item.buildHref(scopeTargetId)
                      const active = isConsoleNavActive(
                        location.pathname,
                        href,
                        item.exact
                      )
                      const Icon = item.icon
                      return (
                        <Link
                          key={item.id}
                          to={href}
                          onClick={() => setMobileNavOpen(false)}
                          className={cn(
                            "flex h-9 items-center gap-2.5 rounded-md px-2.5 text-[14px]",
                            active
                              ? "bg-card font-medium text-brand dark:bg-muted"
                              : "text-muted-foreground hover:bg-muted hover:text-foreground"
                          )}
                        >
                          <Icon className="size-4 shrink-0" />
                          <span>{item.label}</span>
                        </Link>
                      )
                    })}
                  </div>
                ))}
              </nav>
            )}
          </SheetContent>
        </Sheet>

        {/* Workspace Content Stage */}
        <main className="min-w-0 flex-1 px-4 py-6 sm:px-8 sm:py-7">
          <div className="mx-auto w-full max-w-[1320px] space-y-6">
            {children}
          </div>
        </main>
      </div>

      {/* Global Command Palette & Quick Create Modals */}
      <CommandPalette
        open={paletteOpen}
        onOpenChange={setPaletteOpen}
        organizations={orgsQuery.data ?? []}
        projects={projectsQuery.data ?? []}
        activeOrgId={resolvedOrgId}
        activeProjectId={routeProjectId}
        onNavigate={navigateToPath}
        onRequestCreateOrg={() => setCreateOrgOpen(true)}
        onRequestCreateProject={() => setCreateProjectOpen(true)}
      />

      <CreateOrganizationDialog
        open={createOrgOpen}
        onOpenChange={setCreateOrgOpen}
        onCreated={(newOrgId) => navigateToPath(`/orgs/${newOrgId}/projects`)}
      />

      {resolvedOrgId && (
        <CreateProjectDialog
          orgId={resolvedOrgId}
          open={createProjectOpen}
          onOpenChange={setCreateProjectOpen}
          onCreated={(newProjId) => navigateToPath(`/projects/${newProjId}`)}
        />
      )}
    </div>
  )
}
