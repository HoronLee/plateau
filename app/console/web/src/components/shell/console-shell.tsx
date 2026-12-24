import { Link, useMatches, useNavigate } from "@tanstack/react-router"
import {
  AlertTriangle,
  Building2,
  Check,
  ChevronsUpDown,
  ExternalLink,
  FolderKanban,
  LogOut,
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
import { GlobalNavigation, ModuleNavigation } from "@/components/shell/console-navigation"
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
import { useApplicationNavigation } from "@/features/devops/application-navigation"
import { saveRecentContext } from "@/lib/resource-names"
import { cn } from "@/lib/utils"
import {
  matchConsoleNavigation,
  ORGANIZATION_HOME,
  PROJECT_HOME,
} from "@/modules/registry"

const SIDEBAR_COLLAPSED_KEY = "plateau_console_sidebar_collapsed"

type ShellMenu = "global" | "module" | "palette"

export function ConsoleShell({ children }: { children: ReactNode }) {
  const { fullPath, params, pathname } = useMatches({
    select: (matches) => matches[matches.length - 1],
  })
  const routeProjectId = "projectId" in params ? params.projectId : undefined
  const routeOrgId = "orgId" in params ? params.orgId : undefined
  const applicationId = "applicationId" in params ? params.applicationId : undefined
  const navigate = useNavigate()

  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(() => {
    try {
      return window.localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "1"
    } catch {
      return false
    }
  })
  const [openMenu, setOpenMenu] = useState<ShellMenu | null>(null)
  const [createOrgOpen, setCreateOrgOpen] = useState(false)
  const [createProjectOpen, setCreateProjectOpen] = useState(false)

  const userQuery = useCurrentUserQuery()
  const orgsQuery = useOrganizationsQuery(false)
  const activeProjectQuery = useProjectQuery(routeProjectId)
  const application = useApplicationNavigation(routeProjectId, applicationId, userQuery.data?.sub)

  const resolvedOrgId = routeOrgId ??
    OrganizationName.tryParse(activeProjectQuery.data?.parent ?? "")?.organization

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

  useEffect(() => {
    setOpenMenu(null)
    setCreateProjectOpen(false)
  }, [pathname])

  useEffect(() => {
    if (openMenu !== "module") return
    const desktop = window.matchMedia("(min-width: 48rem)")
    const closeMenu = () => setOpenMenu(null)
    desktop.addEventListener("change", closeMenu)
    return () => desktop.removeEventListener("change", closeMenu)
  }, [openMenu])

  const toggleSidebar = () => {
    const next = !sidebarCollapsed
    setSidebarCollapsed(next)
    try {
      window.localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? "1" : "0")
    } catch {
      // Ignore storage errors.
    }
  }

  const scope = routeProjectId ? "project" : "organization"
  const scopeParams = routeProjectId
    ? { projectId: routeProjectId }
    : resolvedOrgId ? { orgId: resolvedOrgId } : undefined
  const navigation = matchConsoleNavigation(scope, fullPath)
  const menuProps = (menu: ShellMenu) => ({
    open: openMenu === menu,
    onOpenChange: (open: boolean) => {
      if (open) setOpenMenu(menu)
      else setOpenMenu((current) => current === menu ? null : current)
    },
  })

  const user = userQuery.data
  const userDisplayName =
    user?.name ||
    user?.nickname ||
    user?.preferred_username ||
    user?.email ||
    (userQuery.isPending ? "…" : "未命名账号")

  const isOrgFrozen = activeOrg?.state === "ORGANIZATION_STATE_FROZEN"

  const selectOrganization = (orgId: string) => {
    void navigate({ to: ORGANIZATION_HOME, params: { orgId } })
  }
  const selectProject = (projectId: string) => {
    void navigate({ to: PROJECT_HOME, params: { projectId } })
  }

  return (
    <div className="flex min-h-dvh flex-col bg-background text-foreground">
      {/* 48px Global Context Topbar */}
      <header className="sticky top-0 z-30 flex h-12 shrink-0 items-center gap-1 border-b border-sidebar-border bg-sidebar px-1.5 sm:gap-3 sm:px-4">
        <div className="flex min-w-0 flex-1 items-center gap-1 sm:gap-2">
          <GlobalNavigation
            scope={scope}
            params={scopeParams}
            active={navigation?.entry}
            {...menuProps("global")}
          />

          <Link
            {...(resolvedOrgId ? { to: ORGANIZATION_HOME, params: { orgId: resolvedOrgId } } : { to: "/" })}
            aria-label="Plateau Cloud"
            className="inline-flex shrink-0 rounded-md py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring sm:px-1"
          >
            <ConsoleBrandMark compact className="sm:hidden" />
            <ConsoleBrandMark className="hidden whitespace-nowrap sm:inline-flex" />
          </Link>

          {resolvedOrgId && (
            <nav
              aria-label="资源上下文切换"
              className="flex min-w-0 flex-1 items-center gap-0.5 text-sm sm:flex-initial sm:gap-1"
            >
              <span
                aria-hidden="true"
                className="hidden px-0.5 text-muted-foreground/60 select-none sm:inline"
              >
                /
              </span>

              {/* Organization Switcher */}
              <div className="flex min-w-0 flex-1 items-center sm:flex-initial">
                <Link
                  to={ORGANIZATION_HOME}
                  params={{ orgId: resolvedOrgId }}
                  className={cn(
                    "min-w-0 truncate rounded-md px-1 py-1 font-medium transition-colors duration-150 ease-out hover:bg-muted sm:max-w-[200px] sm:px-2",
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
                      className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 ease-out hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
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
                          onSelect={() => selectOrganization(oid)}
                          className="flex items-center gap-2"
                        >
                          <Building2 className="size-4 shrink-0 text-muted-foreground" />
                          <span className="truncate">
                            {org.displayName || oid}
                          </span>
                          <span className="ml-auto shrink-0 text-[13px] text-muted-foreground">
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
                    aria-label={routeProjectId ? `切换项目：${activeProject?.displayName || routeProjectId}` : "选择项目"}
                    className={cn(
                      "inline-flex min-w-0 flex-1 items-center gap-1 rounded-md px-1 py-1 font-medium transition-colors duration-150 ease-out hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring sm:max-w-[220px] sm:flex-initial sm:px-2",
                      routeProjectId
                        ? "text-foreground"
                        : "max-sm:flex-none text-muted-foreground"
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
                          onSelect={() => selectProject(pid)}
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
              {application && (
                <span className="hidden min-w-0 items-center gap-2 text-muted-foreground lg:flex">
                  <span aria-hidden="true">/</span>
                  <span className="max-w-48 truncate text-foreground">{application.label}</span>
                </span>
              )}
            </nav>
          )}
        </div>

        {/* Right Controls: Command Trigger + Theme + User Menu */}
        <div className="flex shrink-0 items-center sm:gap-2">
          <button
            type="button"
            onClick={() => setOpenMenu("palette")}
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
            onClick={() => setOpenMenu("palette")}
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
          <span className="min-w-0 font-medium wrap-anywhere">
            当前组织「{activeOrg?.displayName || resolvedOrgId}」已被平台冻结，全部资源与权限处于只读保护状态。
          </span>
          {activeOrg?.freezeReason && (
            <span className="truncate">
              冻结原因：{activeOrg.freezeReason}
            </span>
          )}
        </div>
      )}

      <div className="flex flex-1 flex-col md:flex-row">
        {scopeParams && navigation && "items" in navigation.entry && (
          <ModuleNavigation
            group={navigation.entry}
            page={navigation.page}
            params={scopeParams}
            application={application}
            collapsed={sidebarCollapsed}
            onToggle={toggleSidebar}
            {...menuProps("module")}
          />
        )}

        {/* Workspace Content Stage */}
        <main className="min-w-0 flex-1 px-4 py-6 sm:px-8 sm:py-7">
          <div className="mx-auto w-full max-w-[1320px] space-y-6">
            {children}
          </div>
        </main>
      </div>

      {/* Global Command Palette & Quick Create Modals */}
      <CommandPalette
        {...menuProps("palette")}
        organizations={orgsQuery.data ?? []}
        projects={projectsQuery.data ?? []}
        activeOrgId={resolvedOrgId}
        activeProjectId={routeProjectId}
        application={application}
        onSelectOrganization={selectOrganization}
        onSelectProject={selectProject}
        onRequestCreateOrg={() => setCreateOrgOpen(true)}
        onRequestCreateProject={isOrgFrozen ? undefined : () => setCreateProjectOpen(true)}
      />

      <CreateOrganizationDialog
        open={createOrgOpen}
        onOpenChange={setCreateOrgOpen}
        onCreated={selectOrganization}
      />

      {resolvedOrgId && !isOrgFrozen && (
        <CreateProjectDialog
          key={resolvedOrgId}
          orgId={resolvedOrgId}
          open={createProjectOpen}
          onOpenChange={setCreateProjectOpen}
          onCreated={selectProject}
        />
      )}
    </div>
  )
}
