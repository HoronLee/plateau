import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute } from "@tanstack/react-router"
import { Bot, Pencil, Plus, Search, Trash2, UserRound } from "lucide-react"
import { useMemo, useState, type FormEvent } from "react"
import { toast } from "sonner"
import type {
  MemberActorType,
  ProjectMember,
  ProjectRole,
} from "@plateau/api/plateau/resourcemanager/v1"

import { createResourceManagerApi } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useOrganizationMembersQuery,
  useOrganizationQuery,
  useOrgServiceAccountsQuery,
  useProjectMembersQuery,
  useProjectQuery,
  useProjectsQuery,
} from "@/api/queries"
import {
  CopyableCode,
  PageHeader,
  SafeUserAvatar,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { buildUpdatePatch } from "@horonlee/plateau-utils/crud"
import { ProjectMemberUpdateFields } from "@plateau/api/plateau/resourcemanager/v1/membership.crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import {
  formatDateTime,
  formatProjectRole,
  PROJECT_ROLE_OPTIONS,
} from "@/lib/resource-names"
import { cn } from "@/lib/utils"

export const Route = createFileRoute("/_console/projects/$projectId/iam")({
  component: ProjectIamPage,
})

function ProjectIamPage() {
  const { projectId } = Route.useParams()
  const queryClient = useQueryClient()

  const projectQuery = useProjectQuery(projectId)
  const parentOrgId = projectQuery.data?.parent
    ? OrganizationName.tryParse(projectQuery.data.parent)?.organization
    : undefined
  const orgQuery = useOrganizationQuery(parentOrgId)
  const membersQuery = useProjectMembersQuery(projectId)

  const orgMembersQuery = useOrganizationMembersQuery(parentOrgId)
  const orgProjectsQuery = useProjectsQuery(parentOrgId, false)
  const orgServiceAccountsQuery = useOrgServiceAccountsQuery(
    parentOrgId,
    orgProjectsQuery.data
  )

  const isFrozen = orgQuery.data?.state === "ORGANIZATION_STATE_FROZEN"

  const [keyword, setKeyword] = useState("")
  const [actorFilter, setActorFilter] = useState<"all" | "human" | "sa">("all")

  const [grantOpen, setGrantOpen] = useState(false)
  const [grantActorType, setGrantActorType] = useState<MemberActorType>(
    "MEMBER_ACTOR_TYPE_HUMAN"
  )
  const [selectedHumanId, setSelectedHumanId] = useState("")
  const [selectedSaId, setSelectedSaId] = useState("")
  const [selectedRoles, setSelectedRoles] = useState<ProjectRole[]>([
    "PROJECT_ROLE_VIEWER",
  ])
  const [grantError, setGrantError] = useState<string | null>(null)
  const [granting, setGranting] = useState(false)

  const [editingMember, setEditingMember] = useState<ProjectMember | null>(null)
  const [editingRoles, setEditingRoles] = useState<ProjectRole[]>([])
  const [editError, setEditError] = useState<string | null>(null)
  const [savingEdit, setSavingEdit] = useState(false)

  const [removingMember, setRemovingMember] = useState<ProjectMember | null>(
    null
  )
  const [removing, setRemoving] = useState(false)

  const existingHumanIds = useMemo(() => {
    return new Set(
      (membersQuery.data ?? [])
        .filter((m) => m.actorType === "MEMBER_ACTOR_TYPE_HUMAN")
        .map((m) => m.actorId ?? "")
    )
  }, [membersQuery.data])

  const existingSaIds = useMemo(() => {
    return new Set(
      (membersQuery.data ?? [])
        .filter((m) => m.actorType === "MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT")
        .map((m) => m.actorId ?? "")
    )
  }, [membersQuery.data])

  const availableOrgHumans = useMemo(() => {
    return (orgMembersQuery.data ?? []).filter(
      (m) => m.userId && !existingHumanIds.has(m.userId)
    )
  }, [orgMembersQuery.data, existingHumanIds])

  const availableOrgServiceAccounts = useMemo(() => {
    return (orgServiceAccountsQuery.data ?? []).filter(
      (sa) => sa.serviceAccountId && !existingSaIds.has(sa.serviceAccountId)
    )
  }, [orgServiceAccountsQuery.data, existingSaIds])

  const filteredMembers = useMemo(() => {
    const items = membersQuery.data ?? []
    const byType = items.filter((m) => {
      if (actorFilter === "human") {
        return m.actorType === "MEMBER_ACTOR_TYPE_HUMAN"
      }
      if (actorFilter === "sa") {
        return m.actorType === "MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT"
      }
      return true
    })
    const q = keyword.trim().toLowerCase()
    if (!q) return byType
    return byType.filter(
      (m) =>
        (m.displayName ?? "").toLowerCase().includes(q) ||
        (m.email ?? "").toLowerCase().includes(q) ||
        (m.accountId ?? "").toLowerCase().includes(q) ||
        (m.actorId ?? "").toLowerCase().includes(q)
    )
  }, [membersQuery.data, actorFilter, keyword])

  const toggleRoleInList = (
    list: ProjectRole[],
    role: ProjectRole
  ): ProjectRole[] => {
    if (list.includes(role)) {
      return list.filter((r) => r !== role)
    }
    return [...list, role]
  }

  const handleGrantSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const actorId =
      grantActorType === "MEMBER_ACTOR_TYPE_HUMAN"
        ? selectedHumanId.trim()
        : selectedSaId.trim()
    if (!actorId) {
      setGrantError(
        grantActorType === "MEMBER_ACTOR_TYPE_HUMAN"
          ? "请选择要授权的组织成员。"
          : "请选择要授权的同组织服务账号。"
      )
      return
    }
    if (selectedRoles.length === 0) {
      setGrantError("请至少勾选一个项目角色。")
      return
    }
    setGranting(true)
    setGrantError(null)
    try {
      await createResourceManagerApi().membershipService.AddProjectMember({
        parent: ProjectName.format({ project: projectId }),
        projectMember: {
          actorType: grantActorType,
          actorId,
          roles: selectedRoles,
        },
      })
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.projectMembers(projectId),
      })
      toast.success("已授予项目访问权限")
      setGrantOpen(false)
      setSelectedHumanId("")
      setSelectedSaId("")
      setSelectedRoles(["PROJECT_ROLE_VIEWER"])
    } catch (err) {
      setGrantError(resolveConsoleError(err, "授予项目权限失败。").message)
    } finally {
      setGranting(false)
    }
  }

  const handleSaveRoles = async (event: FormEvent) => {
    event.preventDefault()
    if (!editingMember?.name) return
    if (editingRoles.length === 0) {
      setEditError("至少需要保留一个项目角色；如需撤销全部权限请直接移除成员。")
      return
    }
    const patch = buildUpdatePatch(
      ProjectMemberUpdateFields,
      { roles: editingMember.roles ?? [] },
      { roles: editingRoles }
    )
    if (!patch.hasChanges) {
      setEditingMember(null)
      return
    }
    setSavingEdit(true)
    setEditError(null)
    try {
      await createResourceManagerApi().membershipService.UpdateProjectMember({
        projectMember: {
          name: editingMember.name,
          actorType: editingMember.actorType,
          actorId: editingMember.actorId,
          ...patch.body,
        },
        updateMask: patch.updateMask,
      })
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.projectMembers(projectId),
      })
      toast.success("已更新项目角色绑定")
      setEditingMember(null)
    } catch (err) {
      setEditError(resolveConsoleError(err, "更新项目角色失败。").message)
    } finally {
      setSavingEdit(false)
    }
  }

  const handleConfirmRemove = async () => {
    if (!removingMember?.name) return
    setRemoving(true)
    try {
      await createResourceManagerApi().membershipService.RemoveProjectMember({
        name: removingMember.name,
      })
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.projectMembers(projectId),
      })
      toast.success("已移除该主体的项目直接授权")
      setRemovingMember(null)
    } catch (err) {
      toast.error(resolveConsoleError(err, "移除项目成员失败。").message)
    } finally {
      setRemoving(false)
    }
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="成员授权"
        description="管理你项目中的成员与访问权限"
        action={
          <Button
            type="button"
            disabled={isFrozen}
            onClick={() => {
              setGrantError(null)
              setGrantOpen(true)
            }}
            className="gap-1.5"
          >
            <Plus className="size-4" />
            <span>添加授权</span>
          </Button>
        }
      />

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="relative w-full sm:max-w-xs">
          <Search
            className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
            aria-hidden="true"
          />
          <Input
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            placeholder="搜索成员名称、邮箱或服务账号 ID…"
            className="pl-8"
          />
        </div>

        <Tabs
          value={actorFilter}
          onValueChange={(val) => setActorFilter(val as "all" | "human" | "sa")}
        >
          <TabsList>
            <TabsTrigger value="all">全部</TabsTrigger>
            <TabsTrigger value="human">成员</TabsTrigger>
            <TabsTrigger value="sa">服务账号</TabsTrigger>
          </TabsList>
        </Tabs>
      </div>

      <div className="overflow-hidden rounded-lg border border-border bg-card">
        <Table>
          <TableHeader className="bg-muted/70">
            <TableRow>
              <TableHead className="pl-4">成员</TableHead>
              <TableHead>类型</TableHead>
              <TableHead>ID</TableHead>
              <TableHead>角色</TableHead>
              <TableHead>更新时间</TableHead>
              <TableHead className="pr-4 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {membersQuery.isLoading ? (
              <TableRow>
                <TableCell
                  colSpan={6}
                  className="py-8 text-center text-muted-foreground"
                >
                  加载中…
                </TableCell>
              </TableRow>
            ) : filteredMembers.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={6}
                  className="py-8 text-center text-muted-foreground"
                >
                  暂无直接授权记录，组织所有者与管理员默认拥有全部项目的管理权限。
                </TableCell>
              </TableRow>
            ) : (
              filteredMembers.map((member) => {
                const isSa =
                  member.actorType === "MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT"
                const aid = member.actorId ?? ""
                const title = isSa
                  ? member.displayName || member.accountId || aid
                  : member.displayName || member.email || aid
                const subtitle = isSa
                  ? member.accountId
                    ? `sa_${aid}`
                    : undefined
                  : member.displayName && member.email
                    ? member.email
                    : undefined

                return (
                  <TableRow key={member.name ?? `${member.actorType}-${aid}`}>
                    <TableCell className="pl-4">
                      <div className="flex items-center gap-2.5">
                        {isSa ? (
                          <span className="inline-flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-muted text-brand">
                            <Bot className="size-4" aria-hidden="true" />
                          </span>
                        ) : (
                          <SafeUserAvatar
                            src={member.avatarUri}
                            name={title}
                            size="sm"
                          />
                        )}
                        <div className="min-w-0">
                          <div className="truncate font-medium text-foreground">
                            {title}
                          </div>
                          {subtitle && (
                            <div
                              className={cn(
                                "truncate text-[13px] text-muted-foreground",
                                isSa && "font-mono"
                              )}
                            >
                              {subtitle}
                            </div>
                          )}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className="text-[13px] text-muted-foreground">
                      {isSa ? "服务账号" : "成员"}
                    </TableCell>
                    <TableCell>
                      <CopyableCode
                        value={aid}
                        displayValue={
                          isSa && member.accountId
                            ? member.accountId
                            : aid
                        }
                      />
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-wrap gap-1.5">
                        {(member.roles ?? []).map((r) => (
                          <span
                            key={r}
                            className="inline-flex items-center rounded-sm border border-border bg-muted px-2 py-0.5 text-[13px] font-medium text-foreground"
                          >
                            {formatProjectRole(r)}
                          </span>
                        ))}
                      </div>
                    </TableCell>
                    <TableCell className="text-[13px] text-muted-foreground">
                      {formatDateTime(member.updateTime || member.createTime)}
                    </TableCell>
                    <TableCell className="pr-4 text-right">
                      <div className="inline-flex items-center gap-1">
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          disabled={isFrozen}
                          onClick={() => {
                            setEditError(null)
                            setEditingMember(member)
                            setEditingRoles([...(member.roles ?? [])])
                          }}
                          aria-label="编辑项目角色"
                        >
                          <Pencil className="size-3.5" />
                        </Button>
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          disabled={isFrozen}
                          onClick={() => setRemovingMember(member)}
                          aria-label="移除项目授权"
                          className="text-muted-foreground hover:text-status-danger"
                        >
                          <Trash2 className="size-4" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>

      {/* Grant Project Access Dialog */}
      <Dialog open={grantOpen} onOpenChange={setGrantOpen}>
        <DialogContent className="sm:max-w-[480px]">
          <DialogHeader>
            <DialogTitle>添加项目授权</DialogTitle>
            <DialogDescription>
              选择组织成员或同组织下的服务账号并分配项目角色。
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => void handleGrantSubmit(e)}
            className="space-y-4"
          >
            <div className="space-y-2">
              <Label>授权对象</Label>
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => setGrantActorType("MEMBER_ACTOR_TYPE_HUMAN")}
                  className={cn(
                    "flex items-center gap-2 rounded-md border px-3 py-2 text-[14px] transition-colors duration-150 ease-out",
                    grantActorType === "MEMBER_ACTOR_TYPE_HUMAN"
                      ? "border-brand bg-muted font-medium text-foreground"
                      : "border-border text-muted-foreground hover:text-foreground"
                  )}
                >
                  <UserRound className="size-4 text-brand" />
                  <span>组织成员</span>
                </button>
                <button
                  type="button"
                  onClick={() =>
                    setGrantActorType("MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT")
                  }
                  className={cn(
                    "flex items-center gap-2 rounded-md border px-3 py-2 text-[14px] transition-colors duration-150 ease-out",
                    grantActorType === "MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT"
                      ? "border-brand bg-muted font-medium text-foreground"
                      : "border-border text-muted-foreground hover:text-foreground"
                  )}
                >
                  <Bot className="size-4 text-brand" />
                  <span>服务账号</span>
                </button>
              </div>
            </div>

            {grantActorType === "MEMBER_ACTOR_TYPE_HUMAN" ? (
              <div className="space-y-1.5">
                <Label>选择成员</Label>
                {availableOrgHumans.length === 0 ? (
                  <p className="rounded-md border border-border bg-muted/50 px-3 py-2.5 text-[13px] text-muted-foreground">
                    暂无其他可授权的组织成员，请先在组织「成员与权限」中添加成员。
                  </p>
                ) : (
                  <Select
                    value={selectedHumanId}
                    onValueChange={setSelectedHumanId}
                  >
                    <SelectTrigger className="w-full">
                      <SelectValue placeholder="选择组织成员…" />
                    </SelectTrigger>
                    <SelectContent>
                      {availableOrgHumans.map((om) => {
                        const uid = om.userId ?? ""
                        const text = om.email
                          ? `${om.displayName ? `${om.displayName} · ${om.email}` : om.email}`
                          : uid
                        return (
                          <SelectItem key={uid} value={uid}>
                            {text}
                          </SelectItem>
                        )
                      })}
                    </SelectContent>
                  </Select>
                )}
              </div>
            ) : (
              <div className="space-y-1.5">
                <Label>选择服务账号</Label>
                {availableOrgServiceAccounts.length === 0 ? (
                  <p className="rounded-md border border-border bg-muted/50 px-3 py-2.5 text-[13px] text-muted-foreground">
                    同组织内暂无可添加的服务账号，请先在「服务账号」页面创建。
                  </p>
                ) : (
                  <Select value={selectedSaId} onValueChange={setSelectedSaId}>
                    <SelectTrigger className="w-full">
                      <SelectValue placeholder="选择同组织下的服务账号…" />
                    </SelectTrigger>
                    <SelectContent>
                      {availableOrgServiceAccounts.map((sa) => {
                        const sid = sa.serviceAccountId ?? ""
                        const label = `${sa.displayName || sa.accountId} · ${sa.accountId}`
                        return (
                          <SelectItem key={sid} value={sid}>
                            {label}
                          </SelectItem>
                        )
                      })}
                    </SelectContent>
                  </Select>
                )}
              </div>
            )}

            <div className="space-y-2">
              <Label>分配角色</Label>
              <div className="divide-y divide-border rounded-md border border-border">
                {PROJECT_ROLE_OPTIONS.map((opt) => {
                  const checked = selectedRoles.includes(opt.value)
                  return (
                    <label
                      key={opt.value}
                      className="flex cursor-pointer items-start gap-3 p-3 hover:bg-muted/40"
                    >
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() =>
                          setSelectedRoles((prev) =>
                            toggleRoleInList(prev, opt.value)
                          )
                        }
                        className="mt-0.5"
                      />
                      <div className="space-y-0.5">
                        <div className="text-[14px] font-medium text-foreground">
                          {opt.label}
                        </div>
                        <div className="text-[13px] text-muted-foreground">
                          {opt.description}
                        </div>
                      </div>
                    </label>
                  )
                })}
              </div>
            </div>

            {grantError && (
              <p
                role="alert"
                className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
              >
                {grantError}
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setGrantOpen(false)}
                disabled={granting}
              >
                取消
              </Button>
              <Button type="submit" disabled={granting}>
                {granting ? "授权中…" : "确认授权"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Edit Project Member Roles Dialog */}
      <Dialog
        open={Boolean(editingMember)}
        onOpenChange={(open) => {
          if (!open) setEditingMember(null)
        }}
      >
        <DialogContent className="sm:max-w-[460px]">
          <DialogHeader>
            <DialogTitle>编辑项目成员角色</DialogTitle>
            <DialogDescription>
              调整「
              {editingMember?.displayName ||
                editingMember?.email ||
                editingMember?.accountId ||
                editingMember?.actorId}
              」在当前项目中的角色集合。
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={(e) => void handleSaveRoles(e)} className="space-y-4">
            <div className="divide-y divide-border rounded-md border border-border">
              {PROJECT_ROLE_OPTIONS.map((opt) => {
                const checked = editingRoles.includes(opt.value)
                return (
                  <label
                    key={opt.value}
                    className="flex cursor-pointer items-start gap-3 p-3 hover:bg-muted/40"
                  >
                    <Checkbox
                      checked={checked}
                      onCheckedChange={() =>
                        setEditingRoles((prev) =>
                          toggleRoleInList(prev, opt.value)
                        )
                      }
                      className="mt-0.5"
                    />
                    <div className="space-y-0.5">
                      <div className="text-[14px] font-medium text-foreground">
                        {opt.label}
                      </div>
                      <div className="text-[13px] text-muted-foreground">
                        {opt.description}
                      </div>
                    </div>
                  </label>
                )
              })}
            </div>

            {editError && (
              <p
                role="alert"
                className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
              >
                {editError}
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setEditingMember(null)}
                disabled={savingEdit}
              >
                取消
              </Button>
              <Button type="submit" disabled={savingEdit}>
                {savingEdit ? "保存中…" : "保存角色"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Remove Project Member Confirmation */}
      <Dialog
        open={Boolean(removingMember)}
        onOpenChange={(open) => {
          if (!open) setRemovingMember(null)
        }}
      >
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>移除项目访问授权</DialogTitle>
            <DialogDescription>
              确认移除「
              {removingMember?.displayName ||
                removingMember?.email ||
                removingMember?.accountId ||
                removingMember?.actorId}
              」在此项目的直接角色绑定吗？
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setRemovingMember(null)}
              disabled={removing}
            >
              取消
            </Button>
            <Button
              type="button"
              variant="destructive"
              onClick={() => void handleConfirmRemove()}
              disabled={removing}
            >
              {removing ? "移除中…" : "确认移除"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
