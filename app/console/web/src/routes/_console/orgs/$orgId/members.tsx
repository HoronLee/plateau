import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { Search, Trash2, UserPlus } from "lucide-react"
import { useMemo, useState, type FormEvent } from "react"
import { toast } from "sonner"
import type {
  OrganizationMember,
  OrganizationRole,
} from "@plateau/api/plateau/resourcemanager/v1"

import { createResourceManagerApi } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useOrganizationMembersQuery,
  useOrganizationQuery,
} from "@/api/queries"
import {
  CopyableCode,
  PageHeader,
  SafeUserAvatar,
} from "@/components/brand/console-brand-mark"
import { CreateOrganizationDialog } from "@/components/shell/create-dialogs"
import { Button } from "@/components/ui/button"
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
import {
  formatDateTime,
  formatOrgRole,
  ORGANIZATION_ROLE_OPTIONS,
} from "@/lib/resource-names"
import { OrganizationMemberUpdateFields } from "@plateau/api/plateau/resourcemanager/v1/membership.crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"

export const Route = createFileRoute("/_console/orgs/$orgId/members")({
  component: OrganizationMembersPage,
})

function OrganizationMembersPage() {
  const { orgId } = Route.useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()

  const orgQuery = useOrganizationQuery(orgId)
  const membersQuery = useOrganizationMembersQuery(orgId)

  const [keyword, setKeyword] = useState("")
  const [inviteOpen, setInviteOpen] = useState(false)
  const [createTeamOrgOpen, setCreateTeamOrgOpen] = useState(false)
  const [inviteEmail, setInviteEmail] = useState("")
  const [inviteRole, setInviteRole] = useState<OrganizationRole>(
    "ORGANIZATION_ROLE_MEMBER"
  )
  const [inviteError, setInviteError] = useState<string | null>(null)
  const [inviting, setInviting] = useState(false)

  const [updatingName, setUpdatingName] = useState<string | null>(null)
  const [removingTarget, setRemovingTarget] =
    useState<OrganizationMember | null>(null)
  const [removing, setRemoving] = useState(false)

  const isPersonal = orgQuery.data?.kind === "ORGANIZATION_KIND_PERSONAL"
  const isFrozen = orgQuery.data?.state === "ORGANIZATION_STATE_FROZEN"

  const filteredMembers = useMemo(() => {
    const items = membersQuery.data ?? []
    const q = keyword.trim().toLowerCase()
    if (!q) return items
    return items.filter(
      (m) =>
        (m.email ?? "").toLowerCase().includes(q) ||
        (m.displayName ?? "").toLowerCase().includes(q) ||
        (m.userId ?? "").toLowerCase().includes(q)
    )
  }, [membersQuery.data, keyword])

  const handleInviteSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const cleanEmail = inviteEmail.trim()
    if (!cleanEmail || !cleanEmail.includes("@")) {
      setInviteError("请输入有效的完整注册邮箱地址。")
      return
    }
    setInviting(true)
    setInviteError(null)
    try {
      const added =
        await createResourceManagerApi().membershipService.AddOrganizationMember(
          {
            parent: OrganizationName.format({ organization: orgId }),
            email: cleanEmail,
            organizationMember: {
              role: inviteRole,
            },
          }
        )
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.organizationMembers(orgId),
      })
      toast.success(
        `已将 ${added.email || cleanEmail} 添加为组织 ${formatOrgRole(added.role)}`
      )
      setInviteEmail("")
      setInviteRole("ORGANIZATION_ROLE_MEMBER")
      setInviteOpen(false)
    } catch (err) {
      setInviteError(resolveConsoleError(err, "添加组织成员失败。").message)
    } finally {
      setInviting(false)
    }
  }

  const handleRoleChange = async (
    member: OrganizationMember,
    nextRole: OrganizationRole
  ) => {
    if (!member.name || member.role === nextRole) return
    setUpdatingName(member.name)
    try {
      await createResourceManagerApi().membershipService.UpdateOrganizationMember(
        {
          organizationMember: {
            name: member.name,
            role: nextRole,
          },
          updateMask: OrganizationMemberUpdateFields.role,
        }
      )
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.organizationMembers(orgId),
      })
      toast.success(
        `已将 ${member.displayName || member.email || member.userId} 的组织角色更新为 ${formatOrgRole(nextRole)}`
      )
    } catch (err) {
      toast.error(resolveConsoleError(err, "更新组织成员角色失败。").message)
    } finally {
      setUpdatingName(null)
    }
  }

  const handleConfirmRemove = async () => {
    if (!removingTarget?.name) return
    setRemoving(true)
    try {
      await createResourceManagerApi().membershipService.RemoveOrganizationMember(
        { name: removingTarget.name }
      )
      await queryClient.invalidateQueries({
        queryKey: consoleQueryKeys.organizationMembers(orgId),
      })
      toast.success(
        `已将 ${removingTarget.displayName || removingTarget.email || removingTarget.userId} 移出组织`
      )
      setRemovingTarget(null)
    } catch (err) {
      toast.error(resolveConsoleError(err, "移除组织成员失败。").message)
    } finally {
      setRemoving(false)
    }
  }

  return (
    <div className="space-y-5">
      <PageHeader
        title="成员与权限"
        description="管理你组织中的成员和权限"
        action={
          !isPersonal && (
            <Button
              type="button"
              disabled={isFrozen}
              onClick={() => {
                setInviteError(null)
                setInviteOpen(true)
              }}
              className="gap-1.5"
            >
              <UserPlus className="size-4" />
              <span>添加成员</span>
            </Button>
          )
        }
      />

      {isPersonal && (
        <div className="flex flex-col items-start justify-between gap-3 rounded-lg border border-border bg-card p-4 sm:flex-row sm:items-center">
          <p className="text-[14px] text-muted-foreground">
            当前为个人空间，成员固定为你本人。如需邀请成员协作，请创建团队组织。
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setCreateTeamOrgOpen(true)}
            className="shrink-0"
          >
            创建团队组织
          </Button>
        </div>
      )}

      <div className="relative w-full sm:max-w-xs">
        <Search
          className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
          aria-hidden="true"
        />
        <Input
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder="搜索成员姓名、邮箱或 ID…"
          className="pl-8"
        />
      </div>

      <div className="overflow-hidden rounded-lg border border-border bg-card">
        <Table>
          <TableHeader className="bg-muted/70">
            <TableRow>
              <TableHead className="pl-4">成员</TableHead>
              <TableHead>用户 ID</TableHead>
              <TableHead>角色</TableHead>
              <TableHead>加入时间</TableHead>
              {!isPersonal && (
                <TableHead className="pr-4 text-right">操作</TableHead>
              )}
            </TableRow>
          </TableHeader>
          <TableBody>
            {membersQuery.isLoading ? (
              <TableRow>
                <TableCell
                  colSpan={isPersonal ? 4 : 5}
                  className="py-8 text-center text-muted-foreground"
                >
                  正在加载组织成员…
                </TableCell>
              </TableRow>
            ) : filteredMembers.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={isPersonal ? 4 : 5}
                  className="py-8 text-center text-muted-foreground"
                >
                  未找到匹配的组织成员。
                </TableCell>
              </TableRow>
            ) : (
              filteredMembers.map((member) => {
                const uid = member.userId ?? ""
                const label = member.displayName || member.email || uid
                return (
                  <TableRow key={member.name ?? uid}>
                    <TableCell className="pl-4">
                      <div className="flex items-center gap-2.5">
                        <SafeUserAvatar
                          src={member.avatarUri}
                          name={label}
                          size="sm"
                        />
                        <div className="min-w-0">
                          <div className="truncate font-medium text-foreground">
                            {member.displayName || member.email || uid}
                          </div>
                          {member.email && member.displayName && (
                            <div className="truncate text-[13px] text-muted-foreground">
                              {member.email}
                            </div>
                          )}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell>
                      <CopyableCode value={uid} />
                    </TableCell>
                    <TableCell>
                      {isPersonal || isFrozen ? (
                        <span className="text-[14px] font-medium text-foreground">
                          {formatOrgRole(member.role)}
                        </span>
                      ) : (
                        <Select
                          value={member.role}
                          disabled={updatingName === member.name}
                          onValueChange={(val) =>
                            void handleRoleChange(
                              member,
                              val as OrganizationRole
                            )
                          }
                        >
                          <SelectTrigger className="h-8 w-40">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            {ORGANIZATION_ROLE_OPTIONS.map((opt) => (
                              <SelectItem key={opt.value} value={opt.value}>
                                {opt.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      )}
                    </TableCell>
                    <TableCell className="text-[13px] text-muted-foreground">
                      {formatDateTime(member.createTime)}
                    </TableCell>
                    {!isPersonal && (
                      <TableCell className="pr-4 text-right">
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          disabled={isFrozen}
                          onClick={() => setRemovingTarget(member)}
                          aria-label="移出组织"
                          className="text-muted-foreground hover:text-status-danger"
                        >
                          <Trash2 className="size-4" />
                        </Button>
                      </TableCell>
                    )}
                  </TableRow>
                )
              })
            )}
          </TableBody>
        </Table>
      </div>

      {/* Add Organization Member by Exact Email Dialog */}
      <Dialog open={inviteOpen} onOpenChange={setInviteOpen}>
        <DialogContent className="sm:max-w-[460px]">
          <DialogHeader>
            <DialogTitle>添加成员</DialogTitle>
            <DialogDescription>
              输入对方已在账号中心完成验证的注册邮箱。
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => void handleInviteSubmit(e)}
            className="space-y-4"
          >
            <div className="space-y-1.5">
              <Label htmlFor="invite-member-email">注册邮箱</Label>
              <Input
                id="invite-member-email"
                type="email"
                placeholder="colleague@example.com"
                value={inviteEmail}
                onChange={(e) => setInviteEmail(e.target.value)}
                required
                autoFocus
              />
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="invite-member-role">角色</Label>
              <Select
                value={inviteRole}
                onValueChange={(val) => setInviteRole(val as OrganizationRole)}
              >
                <SelectTrigger id="invite-member-role" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {ORGANIZATION_ROLE_OPTIONS.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <p className="text-[13px] text-muted-foreground">
                {
                  ORGANIZATION_ROLE_OPTIONS.find(
                    (o) => o.value === inviteRole
                  )?.description
                }
              </p>
            </div>

            {inviteError && (
              <p
                role="alert"
                className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
              >
                {inviteError}
              </p>
            )}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setInviteOpen(false)}
                disabled={inviting}
              >
                取消
              </Button>
              <Button type="submit" disabled={inviting}>
                {inviting ? "添加中…" : "确认添加"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Remove Member Confirmation Dialog */}
      <Dialog
        open={Boolean(removingTarget)}
        onOpenChange={(open) => {
          if (!open) setRemovingTarget(null)
        }}
      >
        <DialogContent className="sm:max-w-[440px]">
          <DialogHeader>
            <DialogTitle>移出成员</DialogTitle>
            <DialogDescription>
              确认将「
              {removingTarget?.displayName ||
                removingTarget?.email ||
                removingTarget?.userId}
              」移出当前组织吗？该成员在此组织下各项目的直接授权也会同步移除。
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => setRemovingTarget(null)}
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
              {removing ? "移除中…" : "确认移出"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <CreateOrganizationDialog
        open={createTeamOrgOpen}
        onOpenChange={setCreateTeamOrgOpen}
        onCreated={(newOrgId) =>
          void navigate({
            to: "/orgs/$orgId/members",
            params: { orgId: newOrgId },
          })
        }
      />
    </div>
  )
}
