import { useNavigate } from "@tanstack/react-router"
import { Command } from "cmdk"
import { AppWindow, Check, ChevronsUpDown, Search } from "lucide-react"
import { useState } from "react"
import type { Application } from "@plateau/api/plateau/devops/v1"

import { resolveConsoleError } from "@/api/errors"
import { Dialog, DialogContent, DialogTitle, DialogTrigger } from "@/components/ui/dialog"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { useApplications } from "@/features/devops/api"
import { applicationMode, applicationModeLabel, extractApplicationId } from "@/features/devops/model"
import { cn } from "@/lib/utils"
import { getApplicationTarget, type ApplicationNavigation, type ConsolePage } from "@/modules/registry"

interface SwitcherProps {
  application: ApplicationNavigation
  page: ConsolePage
}

export function ApplicationSwitcher({ application, page, collapsed }: SwitcherProps & { collapsed?: boolean }) {
  const [open, setOpen] = useState(false)
  const label = `切换应用：${application.label}`
  const trigger = (
    <DialogTrigger asChild>
      <button
        type="button"
        aria-label={label}
        className={cn(
          "flex h-9 w-full min-w-0 items-center gap-2 rounded-md border border-border bg-card px-2.5 text-sm font-medium hover:border-border-strong focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
          collapsed && "justify-center px-0"
        )}
      >
        <AppWindow className="size-4 shrink-0 text-brand" aria-hidden="true" />
        {!collapsed && (
          <>
            <span className="truncate">{application.label}</span>
            <ChevronsUpDown className="ml-auto size-3.5 shrink-0 text-muted-foreground" aria-hidden="true" />
          </>
        )}
      </button>
    </DialogTrigger>
  )
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      {collapsed ? (
        <Tooltip>
          <TooltipTrigger asChild>{trigger}</TooltipTrigger>
          <TooltipContent side="right">{label}</TooltipContent>
        </Tooltip>
      ) : trigger}
      {open && <ApplicationChoices application={application} page={page} onClose={() => setOpen(false)} />}
    </Dialog>
  )
}

function ApplicationChoices({ application, page, onClose }: SwitcherProps & { onClose: () => void }) {
  const { projectId, applicationId } = application.params
  const apps = useApplications(projectId)
  const navigate = useNavigate()
  const [search, setSearch] = useState("")
  const term = search.trim().toLowerCase()
  const recent: Application[] = []
  const others: Application[] = []
  for (const app of apps.data ?? []) {
    const id = extractApplicationId(app.name)
    if (term && !id.includes(term) && !app.displayName?.toLowerCase().includes(term)) continue
    if (!term && application.recent.includes(id)) recent.push(app)
    else others.push(app)
  }
  recent.sort((a, b) => application.recent.indexOf(extractApplicationId(a.name)) - application.recent.indexOf(extractApplicationId(b.name)))

  function option(app: Application) {
    const id = extractApplicationId(app.name)
    const selected = applicationId === id
    return (
      <Command.Item
        key={id}
        value={id}
        className="flex cursor-pointer items-center gap-2 rounded-md px-2.5 py-2 text-sm text-foreground data-[selected=true]:bg-muted"
        onSelect={() => {
          onClose()
          if (!selected) void navigate({ to: getApplicationTarget(page, app), params: { projectId, applicationId: id } })
        }}
      >
        <span className="min-w-0 flex-1 truncate">
          {app.displayName || id}
          {app.displayName && app.displayName !== id && <span className="ml-2 font-mono text-[13px] text-muted-foreground">{id}</span>}
        </span>
        <span className="text-[13px] text-muted-foreground">{applicationModeLabel(applicationMode(app))}</span>
        {selected && <Check aria-label="当前应用" className="size-4 text-brand" />}
      </Command.Item>
    )
  }

  return (
    <DialogContent aria-describedby={undefined} className="gap-0 overflow-hidden p-0 sm:max-w-md">
      <DialogTitle className="sr-only">切换应用</DialogTitle>
      <Command label="切换应用" shouldFilter={false}>
        <div className="flex items-center gap-2 border-b border-border pr-12 pl-4">
          <Search className="size-4 text-muted-foreground" aria-hidden="true" />
          <Command.Input
            value={search}
            onValueChange={setSearch}
            placeholder="搜索应用名称或 ID"
            className="h-12 min-w-0 flex-1 text-sm outline-none"
          />
        </div>
        <Command.List className="max-h-[min(60dvh,380px)] overflow-y-auto p-2 text-[13px] text-muted-foreground [&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:py-1.5">
          {apps.isError ? (
            <p role="alert" className="p-3 text-status-danger">{resolveConsoleError(apps.error).message}</p>
          ) : apps.isPending ? (
            <p className="p-3">正在加载应用…</p>
          ) : (
            <>
              <Command.Empty className="p-4 text-center">没有匹配的应用</Command.Empty>
              {recent.length > 0 && <Command.Group heading="最近访问">{recent.map(option)}</Command.Group>}
              {others.length > 0 && <Command.Group heading={term ? undefined : "其他应用"}>{others.map(option)}</Command.Group>}
            </>
          )}
        </Command.List>
      </Command>
    </DialogContent>
  )
}
