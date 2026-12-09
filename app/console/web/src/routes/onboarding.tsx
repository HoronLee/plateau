import { useQueryClient } from "@tanstack/react-query"
import { createFileRoute, useNavigate } from "@tanstack/react-router"
import { Building2, LogOut, UserRound } from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"

import {
  createResourceManagerApi,
  GATEWAY_LOGOUT_PATH,
} from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  useCurrentUserQuery,
  useOrganizationsQuery,
} from "@/api/queries"
import {
  ConsoleBrandMark,
  ThemeModeMenu,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  defaultPersonalOrgName,
  saveRecentContext,
} from "@/lib/resource-names"
import { cn } from "@/lib/utils"

export const Route = createFileRoute("/onboarding")({
  component: OnboardingPage,
})

type OnboardingKind = "personal" | "team"

function OnboardingPage() {
  const navigate = useNavigate()
  const queryClient = useQueryClient()

  const userQuery = useCurrentUserQuery()
  const orgsQuery = useOrganizationsQuery(false)

  const [kind, setKind] = useState<OnboardingKind>("personal")
  const [displayName, setDisplayName] = useState("")
  const [touched, setTouched] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [errorMsg, setErrorMsg] = useState<string | null>(null)

  const suggestedName = defaultPersonalOrgName(
    userQuery.data?.name ||
      userQuery.data?.nickname ||
      userQuery.data?.preferred_username ||
      userQuery.data?.email
  )

  useEffect(() => {
    if (!touched && suggestedName && !displayName) {
      setDisplayName(suggestedName)
    }
  }, [suggestedName, touched, displayName])

  useEffect(() => {
    const existing = orgsQuery.data ?? []
    if (existing.length > 0 && existing[0]?.organizationId) {
      void navigate({
        to: "/orgs/$orgId/projects",
        params: { orgId: existing[0].organizationId },
        replace: true,
      })
    }
  }, [orgsQuery.data, navigate])

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault()
    const finalName = displayName.trim() || suggestedName
    setSubmitting(true)
    setErrorMsg(null)
    try {
      const api = createResourceManagerApi()
      const org =
        kind === "personal"
          ? await api.organizationService.EnsurePersonalOrganization({
              displayName: finalName,
            })
          : await api.organizationService.CreateOrganization({
              organization: {
                displayName: finalName,
              },
            })
      const orgId =
        org.organizationId ||
        (org.name ? OrganizationName.tryParse(org.name)?.organization : undefined) ||
        ""
      saveRecentContext({ orgId, projectId: undefined })
      await queryClient.invalidateQueries({ queryKey: ["organizations"] })
      toast.success(`欢迎进入「${org.displayName ?? finalName}」`)
      await navigate({
        to: "/orgs/$orgId/projects",
        params: { orgId },
        replace: true,
      })
    } catch (err) {
      const feedback = resolveConsoleError(err, "初始化组织失败。")
      setErrorMsg(feedback.message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="flex min-h-dvh flex-col bg-background text-foreground">
      <header className="flex h-12 items-center justify-between border-b border-sidebar-border bg-sidebar px-4 sm:px-6">
        <ConsoleBrandMark />
        <div className="flex items-center gap-2">
          {userQuery.data?.email && (
            <span className="hidden text-[13px] text-muted-foreground sm:inline">
              {userQuery.data.email}
            </span>
          )}
          <ThemeModeMenu />
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => window.location.assign(GATEWAY_LOGOUT_PATH)}
            className="gap-1.5 text-muted-foreground"
          >
            <LogOut className="size-3.5" />
            <span>退出</span>
          </Button>
        </div>
      </header>

      <main className="flex flex-1 items-center justify-center px-4 py-12">
        <div className="w-full max-w-[460px] rounded-lg border border-border bg-card p-6 sm:p-7">
          <div className="space-y-1.5">
            <h1 className="text-[24px] leading-[1.25] font-semibold tracking-[-0.025em] text-foreground">
              创建你的默认组织
            </h1>
            <p className="text-[14px] text-muted-foreground">
              设置初始组织名称以开始使用云平台。
            </p>
          </div>

          <form
            onSubmit={(e) => void handleSubmit(e)}
            className="mt-6 space-y-5"
          >
            <div className="space-y-2">
              <Label>组织类型</Label>
              <div
                role="radiogroup"
                aria-label="选择组织类型"
                className="grid grid-cols-2 gap-2.5"
              >
                <button
                  type="button"
                  role="radio"
                  aria-checked={kind === "personal"}
                  onClick={() => setKind("personal")}
                  className={cn(
                    "flex flex-col items-start gap-1 rounded-md border p-3 text-left transition-colors duration-150 ease-out",
                    kind === "personal"
                      ? "border-brand bg-muted/60 text-foreground"
                      : "border-border bg-card text-muted-foreground hover:border-border-strong hover:text-foreground"
                  )}
                >
                  <span className="inline-flex items-center gap-1.5 text-[14px] font-medium text-foreground">
                    <UserRound className="size-4 text-brand" />
                    个人空间
                  </span>
                  <span className="text-[13px] text-muted-foreground">
                    适合独立开发
                  </span>
                </button>

                <button
                  type="button"
                  role="radio"
                  aria-checked={kind === "team"}
                  onClick={() => setKind("team")}
                  className={cn(
                    "flex flex-col items-start gap-1 rounded-md border p-3 text-left transition-colors duration-150 ease-out",
                    kind === "team"
                      ? "border-brand bg-muted/60 text-foreground"
                      : "border-border bg-card text-muted-foreground hover:border-border-strong hover:text-foreground"
                  )}
                >
                  <span className="inline-flex items-center gap-1.5 text-[14px] font-medium text-foreground">
                    <Building2 className="size-4 text-brand" />
                    团队组织
                  </span>
                  <span className="text-[13px] text-muted-foreground">
                    支持多人协作
                  </span>
                </button>
              </div>
            </div>

            <div className="space-y-1.5">
              <Label htmlFor="onboarding-org-name">组织名称</Label>
              <Input
                id="onboarding-org-name"
                value={displayName}
                onChange={(e) => {
                  setTouched(true)
                  setDisplayName(e.target.value)
                }}
                placeholder={suggestedName}
                maxLength={80}
                required
              />
              <p className="text-[13px] text-muted-foreground">
                留空或直接确认将使用默认名称「{suggestedName}」。
              </p>
            </div>

            {errorMsg && (
              <p
                role="alert"
                className="rounded-md bg-status-danger-bg px-3 py-2 text-[13px] text-status-danger"
              >
                {errorMsg}
              </p>
            )}

            <Button type="submit" className="w-full" disabled={submitting}>
              {submitting ? "正在初始化…" : "创建组织并进入控制台"}
            </Button>
          </form>
        </div>
      </main>
    </div>
  )
}
