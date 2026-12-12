import { createFileRoute, Link } from "@tanstack/react-router"
import { ArrowRight, Cloud, KeyRound, Settings, ShieldCheck } from "lucide-react"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"

import {
  useOrganizationQuery,
  useProjectMembersQuery,
  useProjectQuery,
  useServiceAccountsQuery,
} from "@/api/queries"
import {
  CopyableCode,
  PageHeader,
  StatusIndicator,
} from "@/components/brand/console-brand-mark"
import { Button } from "@/components/ui/button"
import { formatDateTime } from "@/lib/resource-names"

export const Route = createFileRoute("/_console/projects/$projectId/")({
  component: ProjectOverviewPage,
})

function ProjectOverviewPage() {
  const { projectId } = Route.useParams()
  const projectQuery = useProjectQuery(projectId)
  const parentOrgId = projectQuery.data?.parent
    ? OrganizationName.tryParse(projectQuery.data.parent)?.organization
    : undefined
  const orgQuery = useOrganizationQuery(parentOrgId)
  const membersQuery = useProjectMembersQuery(projectId)
  const serviceAccountsQuery = useServiceAccountsQuery(projectId)

  const project = projectQuery.data

  if (projectQuery.isLoading) {
    return (
      <div className="space-y-4">
        <div className="h-8 w-56 animate-pulse rounded-md bg-muted" />
        <div className="h-28 w-full animate-pulse rounded-lg bg-muted" />
      </div>
    )
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title={project?.displayName || projectId}
        description={project?.description || "查看项目概览与快捷入口"}
        action={
          <Button asChild variant="outline">
            <Link
              to="/projects/$projectId/service-accounts"
              params={{ projectId }}
            >
              管理服务账号
            </Link>
          </Button>
        }
      />

      {/* Flat 1px Divided Metadata Summary Strip */}
      <section
        aria-label="项目基础信息"
        className="grid grid-cols-1 divide-y divide-border rounded-lg border border-border bg-card sm:grid-cols-2 sm:divide-x sm:divide-y-0 lg:grid-cols-4"
      >
        <div className="space-y-1.5 p-4">
          <div className="text-[13px] text-muted-foreground">项目 ID</div>
          <div>
            <CopyableCode value={projectId} />
          </div>
        </div>

        <div className="space-y-1.5 p-4">
          <div className="text-[13px] text-muted-foreground">所属组织</div>
          <div className="flex items-center gap-2 text-[14px] font-medium">
            {parentOrgId ? (
              <Link
                to="/orgs/$orgId/projects"
                params={{ orgId: parentOrgId }}
                className="truncate text-brand underline-offset-4 hover:underline"
              >
                {orgQuery.data?.displayName || parentOrgId}
              </Link>
            ) : (
              <span>—</span>
            )}
          </div>
        </div>

        <div className="space-y-1.5 p-4">
          <div className="text-[13px] text-muted-foreground">运行状态</div>
          <div className="flex items-center gap-2">
            {project?.state === "PROJECT_STATE_DELETED" ? (
              <StatusIndicator tone="warning" label="已停用" />
            ) : (
              <StatusIndicator tone="success" label="正常" />
            )}
            <span className="text-[13px] text-muted-foreground">
              创建于 {formatDateTime(project?.createTime)}
            </span>
          </div>
        </div>

        <div className="space-y-1.5 p-4">
          <div className="text-[13px] text-muted-foreground">
            直属成员 / 服务账号
          </div>
          <div className="text-[18px] font-semibold text-foreground">
            {membersQuery.data?.length ?? 0} 名成员 ·{" "}
            {serviceAccountsQuery.data?.length ?? 0} 个服务账号
          </div>
        </div>
      </section>

      {/* Direct Action Rows (No Card-in-Card Nesting) */}
      <section className="space-y-3">
        <h2 className="text-[18px] font-semibold tracking-[-0.015em] text-foreground">
          快捷入口
        </h2>

        <div className="divide-y divide-border overflow-hidden rounded-lg border border-border bg-card">
          <Link
            to="/projects/$projectId/cloudrun"
            params={{ projectId }}
            className="flex items-center gap-3 p-4 transition-colors duration-150 hover:bg-muted/60"
          >
            <Cloud className="mt-0.5 size-5 shrink-0 self-start text-brand" aria-hidden="true" />
            <div className="flex-1 space-y-0.5">
              <div className="text-sm font-medium">Cloud Run</div>
              <p className="text-[13px] text-muted-foreground">部署容器、分配流量与查看日志</p>
            </div>
            <ArrowRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          </Link>
          <Link
            to="/projects/$projectId/iam"
            params={{ projectId }}
            className="flex items-center justify-between gap-4 p-4 transition-colors duration-150 ease-out hover:bg-muted/60"
          >
            <div className="flex items-start gap-3">
              <ShieldCheck
                className="mt-0.5 size-5 shrink-0 text-brand"
                aria-hidden="true"
              />
              <div className="space-y-0.5">
                <div className="text-[14px] font-medium text-foreground">
                  成员授权
                </div>
                <p className="text-[13px] text-muted-foreground">
                  管理你项目中的成员与服务账号权限
                </p>
              </div>
            </div>
            <ArrowRight
              className="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </Link>

          <Link
            to="/projects/$projectId/service-accounts"
            params={{ projectId }}
            className="flex items-center justify-between gap-4 p-4 transition-colors duration-150 ease-out hover:bg-muted/60"
          >
            <div className="flex items-start gap-3">
              <KeyRound
                className="mt-0.5 size-5 shrink-0 text-brand"
                aria-hidden="true"
              />
              <div className="space-y-0.5">
                <div className="text-[14px] font-medium text-foreground">
                  服务账号
                </div>
                <p className="text-[13px] text-muted-foreground">
                  管理用于自动化调用的服务账号与访问密钥
                </p>
              </div>
            </div>
            <ArrowRight
              className="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </Link>

          <Link
            to="/projects/$projectId/settings"
            params={{ projectId }}
            className="flex items-center justify-between gap-4 p-4 transition-colors duration-150 ease-out hover:bg-muted/60"
          >
            <div className="flex items-start gap-3">
              <Settings
                className="mt-0.5 size-5 shrink-0 text-brand"
                aria-hidden="true"
              />
              <div className="space-y-0.5">
                <div className="text-[14px] font-medium text-foreground">
                  项目设置
                </div>
                <p className="text-[13px] text-muted-foreground">
                  维护你项目的信息
                </p>
              </div>
            </div>
            <ArrowRight
              className="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </Link>
        </div>
      </section>
    </div>
  )
}
