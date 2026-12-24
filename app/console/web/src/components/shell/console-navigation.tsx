import { Link } from "@tanstack/react-router"
import { ChevronDown, Menu, PanelLeftClose, PanelLeftOpen } from "lucide-react"
import { Fragment, useState } from "react"

import { ConsoleBrandMark } from "@/components/brand/console-brand-mark"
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
  SheetClose,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { ApplicationSwitcher } from "@/features/devops/components/application-switcher"
import { cn } from "@/lib/utils"
import {
  allApplications,
  CONSOLE_MODULE_REGISTRY,
  getEntryTarget,
  getModuleSections,
  type ApplicationNavigation,
  type ConsoleEntry,
  type ConsoleModuleGroup,
  type ConsolePage,
  type ConsoleScope,
} from "@/modules/registry"

type ScopeParams = { projectId: string; applicationId?: string } | { orgId: string }

interface MenuProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

function navigationClass(active: boolean) {
  return cn(
    "relative flex w-full items-center gap-2.5 rounded-md px-2.5 text-sm outline-none transition-colors duration-150 ease-out focus-visible:ring-2 focus-visible:ring-ring",
    active
      ? "bg-card font-medium text-brand before:absolute before:inset-y-1.5 before:left-0 before:w-0.5 before:rounded-sm before:bg-brand dark:bg-muted"
      : "text-muted-foreground hover:bg-muted/70 hover:text-foreground"
  )
}

function groupGlobalEntries(entries: readonly ConsoleEntry[]) {
  const groups: Array<{ category?: string; entries: ConsoleEntry[] }> = []
  for (const entry of entries) {
    const category = "category" in entry ? entry.category : undefined
    const last = groups[groups.length - 1]
    if (last && last.category === category) {
      last.entries.push(entry)
    } else {
      groups.push({ category, entries: [entry] })
    }
  }
  return groups
}

export function GlobalNavigation({
  scope,
  params,
  active,
  ...menu
}: MenuProps & {
  scope: ConsoleScope
  params?: ScopeParams
  active?: ConsoleEntry
}) {
  const groups = groupGlobalEntries(CONSOLE_MODULE_REGISTRY[scope])
  return (
    <Sheet {...menu}>
      <SheetTrigger asChild>
        <Button type="button" variant="ghost" size="icon" aria-label="打开全局导航菜单">
          <Menu className="size-4" />
        </Button>
      </SheetTrigger>
      <SheetContent
        side="left"
        aria-describedby={undefined}
        className="max-w-64 gap-0 bg-sidebar p-0 text-sidebar-foreground sm:max-w-64"
      >
        <SheetHeader className="border-b border-sidebar-border px-4 py-3">
          <SheetTitle className="flex items-center">
            <ConsoleBrandMark />
            <span className="sr-only">全局导航</span>
          </SheetTitle>
        </SheetHeader>
        <nav aria-label="全局导航" className="space-y-1 overflow-y-auto p-3">
          {params && groups.map((group, idx) => (
            <div key={group.category ?? `top-${idx}`} className="space-y-1">
              {group.category && (
                <p className="px-2.5 pt-3 pb-1 text-[12px] font-medium text-muted-foreground">
                  {group.category}
                </p>
              )}
              {group.entries.map((entry) => (
                <SheetClose key={entry.label} asChild>
                  <Link
                    to={getEntryTarget(entry)}
                    params={params}
                    activeOptions={{ exact: true }}
                    aria-current={entry === active ? "location" : undefined}
                    className={cn(navigationClass(entry === active), "h-9")}
                  >
                    <entry.icon className="size-4 shrink-0" aria-hidden="true" />
                    {entry.label}
                  </Link>
                </SheetClose>
              ))}
            </div>
          ))}
        </nav>
      </SheetContent>
    </Sheet>
  )
}

function ModuleItem({
  item,
  active,
  params,
  mode,
}: {
  item: ConsoleModuleGroup["items"][number]
  active: boolean
  params: ScopeParams
  mode: "expanded" | "collapsed" | "mobile"
}) {
  const [hintOpen, setHintOpen] = useState(false)
  const collapsed = mode === "collapsed"
  const reason = "disabledReason" in item ? item.disabledReason : undefined
  const label = reason ? `${item.label}，${reason}` : item.label
  const className = cn(
    navigationClass(active),
    mode === "mobile" ? "h-9" : "h-8",
    collapsed && "justify-center px-0",
    reason && "cursor-not-allowed text-muted-foreground/70 hover:bg-transparent hover:text-muted-foreground/70"
  )
  const content = (
    <>
      <item.icon className="size-4 shrink-0" aria-hidden="true" />
      {!collapsed && <span className="truncate">{item.label}</span>}
      {!collapsed && reason && (
        <span className="ml-auto text-[12px] text-muted-foreground">{reason}</span>
      )}
    </>
  )
  const control = "to" in item ? (
    <Link
      to={item.to}
      params={params}
      aria-current={active ? "page" : undefined}
      aria-label={collapsed ? label : undefined}
      className={className}
    >
      {content}
    </Link>
  ) : (
    <button
      type="button"
      aria-disabled="true"
      aria-label={label}
      className={className}
      onClick={(event) => {
        event.preventDefault()
        if (collapsed) setHintOpen(true)
      }}
    >
      {content}
    </button>
  )

  if (mode === "mobile") {
    return (
      <DropdownMenuItem asChild disabled={!!reason} className="data-disabled:opacity-100">
        {control}
      </DropdownMenuItem>
    )
  }
  if (!collapsed) return control
  return (
    <Tooltip open={hintOpen} onOpenChange={setHintOpen}>
      <TooltipTrigger asChild>{control}</TooltipTrigger>
      <TooltipContent side="right" sideOffset={6}>{label}</TooltipContent>
    </Tooltip>
  )
}

export function ModuleNavigation({
  group,
  page,
  params,
  application,
  collapsed,
  onToggle,
  ...menu
}: MenuProps & {
  group: ConsoleModuleGroup
  page: ConsolePage
  params: ScopeParams
  application?: ApplicationNavigation
  collapsed: boolean
  onToggle: () => void
}) {
  const toggleLabel = collapsed ? "展开侧边栏" : "收起侧边栏"
  const sections = application?.sections ?? getModuleSections(group)
  const pageParams = application?.params ?? params

  return (
    <>
      <aside
        className={cn(
          "hidden shrink-0 border-r border-sidebar-border bg-sidebar md:block",
          collapsed ? "w-14" : "w-56"
        )}
      >
        <div className="sticky top-12 flex h-[calc(100dvh-3rem)] flex-col overflow-y-auto">
          <div className={cn(
            "flex h-12 shrink-0 items-center border-b border-sidebar-border",
            collapsed ? "justify-center" : "justify-between pr-2 pl-5"
          )}>
            {!collapsed && (
              <div className="flex min-w-0 items-center gap-2.5 font-medium">
                <group.icon className="size-4 shrink-0" aria-hidden="true" />
                <span className="truncate">{group.label}</span>
              </div>
            )}
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={toggleLabel}
                  aria-expanded={!collapsed}
                  onClick={onToggle}
                  className="text-muted-foreground aria-expanded:bg-transparent"
                >
                  {collapsed ? <PanelLeftOpen /> : <PanelLeftClose />}
                </Button>
              </TooltipTrigger>
              <TooltipContent side="right">{toggleLabel}</TooltipContent>
            </Tooltip>
          </div>
          <nav aria-label={group.label} className="flex flex-1 flex-col gap-1 px-2.5 py-3">
            {application && (
              <div className="mb-2 space-y-2 border-b border-sidebar-border pb-3">
                <ModuleItem item={allApplications} active={false} params={params} mode={collapsed ? "collapsed" : "expanded"} />
                <ApplicationSwitcher application={application} page={page} collapsed={collapsed} />
              </div>
            )}
            {sections.map((section, idx) => (
              <div key={section.id} className={cn("space-y-1", section.bottom && "mt-auto border-t border-sidebar-border pt-2")}>
                {section.label && !collapsed && (
                  <p className="px-2.5 pt-3 pb-1 text-[13px] font-medium text-muted-foreground">
                    {section.label}
                  </p>
                )}
                {idx > 0 && collapsed && !section.bottom && (
                  <div className="my-2 border-t border-sidebar-border" />
                )}
                {section.items.map((item) => (
                  <ModuleItem
                    key={item.label}
                    item={item}
                    active={item === page}
                    params={pageParams}
                    mode={collapsed ? "collapsed" : "expanded"}
                  />
                ))}
              </div>
            ))}
          </nav>
        </div>
      </aside>

      <div className="flex h-11 shrink-0 items-center border-b border-sidebar-border bg-sidebar px-2 md:hidden">
        <DropdownMenu modal={false} {...menu}>
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="ghost" className="gap-2 px-2">
              <group.icon className="size-4" aria-hidden="true" />
              {group.label}
              <ChevronDown className="size-4 text-muted-foreground" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent aria-label={group.label} className="w-56 border border-border ring-0 md:hidden">
            {application && (
              <>
                <ModuleItem item={allApplications} active={false} params={params} mode="mobile" />
                <DropdownMenuSeparator />
              </>
            )}
            {sections.map((section, idx) => (
              <Fragment key={section.id}>
                {idx > 0 && <DropdownMenuSeparator />}
                {section.label && (
                  <DropdownMenuLabel className="text-[12px] font-medium text-muted-foreground">
                    {section.label}
                  </DropdownMenuLabel>
                )}
                {section.items.map((item) => (
                  <ModuleItem key={item.label} item={item} active={item === page} params={pageParams} mode="mobile" />
                ))}
              </Fragment>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
        {application && (
          <div className="min-w-0 max-w-[45%]">
            <ApplicationSwitcher application={application} page={page} />
          </div>
        )}
        <span className="px-1 text-muted-foreground/60" aria-hidden="true">/</span>
        <span className="shrink-0 px-2 text-[13px] text-muted-foreground">{page.label}</span>
      </div>
    </>
  )
}
