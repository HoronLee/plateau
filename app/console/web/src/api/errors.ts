import {
  isServiceErrorReason,
  type ServiceErrorReason,
} from "@plateau/api/plateau/cloudrun/v1/service.errors"
import {
  isApplicationErrorReason,
  type ApplicationErrorReason,
} from "@plateau/api/plateau/devops/v1/application.errors"
import {
  isArtifactErrorReason,
  type ArtifactErrorReason,
} from "@plateau/api/plateau/devops/v1/artifact.errors"
import {
  isEnvErrorReason,
  type EnvErrorReason,
} from "@plateau/api/plateau/devops/v1/env.errors"
import {
  isPipelineErrorReason,
  type PipelineErrorReason,
} from "@plateau/api/plateau/devops/v1/pipeline.errors"
import {
  isPipelineRunErrorReason,
  type PipelineRunErrorReason,
} from "@plateau/api/plateau/devops/v1/pipeline_run.errors"
import {
  isRepoConnErrorReason,
  type RepoConnErrorReason,
} from "@plateau/api/plateau/devops/v1/repo_conn.errors"
import {
  isMembershipErrorReason,
  MembershipErrorReason,
} from "@plateau/api/plateau/resourcemanager/v1/membership.errors"
import {
  isOrganizationErrorReason,
  OrganizationErrorReason,
} from "@plateau/api/plateau/resourcemanager/v1/organization.errors"
import {
  isProjectErrorReason,
  ProjectErrorReason,
} from "@plateau/api/plateau/resourcemanager/v1/project.errors"
import {
  isServiceAccountErrorReason,
  ServiceAccountErrorReason,
} from "@plateau/api/plateau/resourcemanager/v1/service_account.errors"
import { classifyApiError } from "@servora/proto-utils/client"

import { isReauthCircuitOpen } from "./reauth.ts"

export interface ConsoleErrorFeedback {
  message: string
  isUnauthenticated: boolean
  isForbidden: boolean
  reason?: string
}

const organizationMessages: Partial<Record<OrganizationErrorReason, string>> = {
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_NOT_FOUND]:
    "目标组织不存在或你暂无访问权限。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_ALREADY_EXISTS]:
    "该组织 ID 已存在，请更换后重试。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_SLUG_ALREADY_EXISTS]:
    "该组织 ID 已被占用，请更换后重试。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_ETAG_MISMATCH]:
    "组织信息已被更新，请刷新页面后重试。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_INVALID_STATE]:
    "当前组织状态不支持执行该操作。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_FROZEN]:
    "当前组织已冻结，暂不可执行变更操作。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_PERSONAL_IMMUTABLE]:
    "个人空间不支持删除或变更成员结构。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_HAS_ACTIVE_PROJECTS]:
    "该组织下仍存在未删除的项目，请先删除全部项目后再删除组织。",
  [OrganizationErrorReason.ORGANIZATION_ERROR_REASON_DOWNSTREAM_UNAVAILABLE]:
    "授权服务暂时繁忙，请稍后重试。",
}

const projectMessages: Partial<Record<ProjectErrorReason, string>> = {
  [ProjectErrorReason.PROJECT_ERROR_REASON_NOT_FOUND]:
    "目标项目不存在或已被移除。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_ORGANIZATION_NOT_FOUND]:
    "所属父组织不存在。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_ALREADY_EXISTS]:
    "该项目 ID 已存在，请更换后重试。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_SLUG_ALREADY_EXISTS]:
    "该项目 ID 在当前组织内已存在。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_ETAG_MISMATCH]:
    "项目配置已被更新，请刷新后重试。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_INVALID_STATE]:
    "当前项目状态不支持此操作。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_ORGANIZATION_FROZEN]:
    "所属组织已被冻结，无法变更项目资源。",
  [ProjectErrorReason.PROJECT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE]:
    "下游身份或授权服务暂时不可用，请稍后重试。",
}

const membershipMessages: Partial<Record<MembershipErrorReason, string>> = {
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_NOT_FOUND]:
    "目标成员绑定记录不存在。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_ALREADY_EXISTS]:
    "该主体已是当前资源的成员，可直接编辑其角色。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_ORGANIZATION_FROZEN]:
    "所属组织已被冻结，暂不可调整成员权限。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_PERSONAL_ORGANIZATION_IMMUTABLE]:
    "个人空间仅限本人使用，如需多人协作请创建团队组织。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_LAST_OWNER_PROTECTED]:
    "团队组织必须至少保留一名所有者，请先指定其他所有者。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_NOT_ORGANIZATION_MEMBER]:
    "该用户须先加入所属组织，才能被授予项目权限。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_OWNER_ROLE_RESTRICTED]:
    "仅组织所有者可授予、调整或移除所有者权限。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_SERVICE_ACCOUNT_NOT_FOUND]:
    "所选服务账号不存在或已被永久删除。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_CROSS_ORGANIZATION_SERVICE_ACCOUNT]:
    "不支持跨组织授权其他租户的服务账号。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_USER_NOT_FOUND]:
    "未找到该邮箱对应的已激活账号，请确认对方已在账号中心完成注册与邮箱验证。",
  [MembershipErrorReason.MEMBERSHIP_ERROR_REASON_DOWNSTREAM_UNAVAILABLE]:
    "身份或授权服务暂时不可用，请稍后重试。",
}

const serviceAccountMessages: Partial<
  Record<ServiceAccountErrorReason, string>
> = {
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_NOT_FOUND]:
    "服务账号不存在或已被删除。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_PROJECT_NOT_FOUND]:
    "所属项目不存在。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_KEY_NOT_FOUND]:
    "指定的密钥不存在或已被吊销。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_ALREADY_EXISTS]:
    "当前项目下已存在同名服务账号 ID。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_ORGANIZATION_FROZEN]:
    "所属组织处于冻结状态，无法变更凭据。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_PROJECT_DELETED]:
    "所属项目已删除，请先恢复项目。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_ETAG_MISMATCH]:
    "服务账号已被并发修改，请刷新后重试。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_KEY_LIMIT_EXCEEDED]:
    "单个服务账号最多同时保留 5 把密钥，请先删除旧密钥后再轮换。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_INVALID_KEY_EXPIRATION]:
    "密钥过期时间必须晚于当前时间。",
  [ServiceAccountErrorReason.SERVICE_ACCOUNT_ERROR_REASON_DOWNSTREAM_UNAVAILABLE]:
    "凭据签发服务暂时繁忙，请稍后重试。",
}

const cloudRunMessages: Record<ServiceErrorReason, string | undefined> = {
  SERVICE_ERROR_REASON_UNSPECIFIED: undefined,
  SERVICE_ERROR_REASON_NOT_FOUND: "未找到该服务。",
  SERVICE_ERROR_REASON_LOCATION_NOT_FOUND: "未找到该区域，请重新选择。",
  SERVICE_ERROR_REASON_REVISION_NOT_FOUND: "未找到该版本，请重新选择。",
  SERVICE_ERROR_REASON_ALREADY_EXISTS: "该区域已有同名服务，请更换服务 ID。",
  SERVICE_ERROR_REASON_ETAG_MISMATCH: "服务已被修改，请重新加载后再确认。",
  SERVICE_ERROR_REASON_CONFLICT: "服务状态发生冲突，请刷新后重试。",
  SERVICE_ERROR_REASON_INVALID_SPEC: "服务配置无效，请检查输入。",
  SERVICE_ERROR_REASON_QUOTA_EXCEEDED: "该区域资源配额不足，请调整规格或更换区域。",
  SERVICE_ERROR_REASON_CLUSTER_UNAVAILABLE: "该区域暂时不可用，请稍后重试。",
  SERVICE_ERROR_REASON_LOG_UNAVAILABLE: "日志服务暂时不可用，请稍后重试。",
}

const repoConnMessages: Record<RepoConnErrorReason, string | undefined> = {
  REPO_CONN_ERROR_REASON_UNSPECIFIED: undefined,
  REPO_CONN_ERROR_REASON_NOT_FOUND: "未找到该仓库连接。",
  REPO_CONN_ERROR_REASON_ALREADY_EXISTS: "当前项目已存在同名连接 ID 或相同仓库地址。",
  REPO_CONN_ERROR_REASON_ETAG_MISMATCH: "仓库连接已被更新，请刷新后重试。",
  REPO_CONN_ERROR_REASON_CONFLICT: "仓库连接状态发生冲突，请刷新后重试。",
  REPO_CONN_ERROR_REASON_IN_USE: "该仓库连接仍被应用引用，请先解除关联后再删除。",
  REPO_CONN_ERROR_REASON_INVALID_SPEC: "仓库连接配置无效，请检查仓库地址与凭据格式。",
  REPO_CONN_ERROR_REASON_CLUSTER_UNAVAILABLE: "控制面集群暂时不可用，请稍后重试。",
  REPO_CONN_ERROR_REASON_GIT_AUTH_FAILED: "访问令牌无效或权限不足。",
  REPO_CONN_ERROR_REASON_GIT_UPSTREAM_UNAVAILABLE: "代码托管服务暂时不可达，请稍后重试。",
  REPO_CONN_ERROR_REASON_WEBHOOK_UNSUPPORTED: "当前仓库暂不支持自动配置 Webhook，请手工配置或填写公开 Webhook 地址。",
}

const pipelineMessages: Record<PipelineErrorReason, string | undefined> = {
  PIPELINE_ERROR_REASON_UNSPECIFIED: undefined,
  PIPELINE_ERROR_REASON_NOT_FOUND: "未找到该流水线定义文件。",
  PIPELINE_ERROR_REASON_APPLICATION_NOT_FOUND: "未找到指定的应用。",
  PIPELINE_ERROR_REASON_REPO_CONN_NOT_FOUND: "未找到指定的仓库连接。",
  PIPELINE_ERROR_REASON_INVALID_ARGUMENT: "流水线查询参数无效。",
  PIPELINE_ERROR_REASON_GIT_PROVIDER_UNSUPPORTED: "当前托管平台不支持远端读取 .tekton/ 目录。",
  PIPELINE_ERROR_REASON_GIT_AUTH_FAILED: "读取代码仓库失败，访问令牌无效或权限不足。",
  PIPELINE_ERROR_REASON_GIT_UPSTREAM_UNAVAILABLE: "代码托管服务暂时不可达，请稍后重试。",
  PIPELINE_ERROR_REASON_CLUSTER_UNAVAILABLE: "控制面集群暂时不可用，请稍后重试。",
  PIPELINE_ERROR_REASON_CONFLICT: "流水线空间状态发生冲突，请刷新后重试。",
}

const pipelineRunMessages: Record<PipelineRunErrorReason, string | undefined> = {
  PIPELINE_RUN_ERROR_REASON_UNSPECIFIED: undefined,
  PIPELINE_RUN_ERROR_REASON_NOT_FOUND: "未找到该次执行记录。",
  PIPELINE_RUN_ERROR_REASON_INVALID_ARGUMENT: "执行记录筛选参数无效。",
  PIPELINE_RUN_ERROR_REASON_CLUSTER_UNAVAILABLE: "控制面集群暂时不可用，请稍后重试。",
  PIPELINE_RUN_ERROR_REASON_RESULTS_UNAVAILABLE: "历史执行归档服务暂时不可用，请稍后重试。",
  PIPELINE_RUN_ERROR_REASON_CONFLICT: "执行空间状态发生冲突，请刷新后重试。",
}

const envMessages: Record<EnvErrorReason, string | undefined> = {
  ENV_ERROR_REASON_UNSPECIFIED: undefined,
  ENV_ERROR_REASON_NOT_FOUND: "未找到该环境。",
  ENV_ERROR_REASON_LOCATION_NOT_FOUND: "所选地域不存在或未启用 DevOps。",
  ENV_ERROR_REASON_ALREADY_EXISTS: "当前项目已存在同名环境 ID，请更换后重试。",
  ENV_ERROR_REASON_ETAG_MISMATCH: "环境配置已被更新，请刷新后重试。",
  ENV_ERROR_REASON_CONFLICT: "环境状态发生冲突，请刷新后重试。",
  ENV_ERROR_REASON_IN_USE: "该环境仍被应用引用，请先在应用设置中解除关联后再删除。",
  ENV_ERROR_REASON_INVALID_SPEC: "环境配置无效，请检查输入。",
  ENV_ERROR_REASON_CLUSTER_UNAVAILABLE: "控制面集群暂时不可用，请稍后重试。",
}

const applicationMessages: Record<ApplicationErrorReason, string | undefined> = {
  APPLICATION_ERROR_REASON_UNSPECIFIED: undefined,
  APPLICATION_ERROR_REASON_NOT_FOUND: "未找到该应用。",
  APPLICATION_ERROR_REASON_ENV_NOT_FOUND: "所引用的部署环境不存在，请刷新后重新选择。",
  APPLICATION_ERROR_REASON_CONN_NOT_FOUND: "所引用的仓库连接不存在，请刷新后重新选择。",
  APPLICATION_ERROR_REASON_ALREADY_EXISTS: "当前项目已存在同名应用 ID，请更换后重试。",
  APPLICATION_ERROR_REASON_ETAG_MISMATCH: "应用配置已被更新，请刷新后重试。",
  APPLICATION_ERROR_REASON_CONFLICT: "应用状态发生冲突，请刷新后重试。",
  APPLICATION_ERROR_REASON_INVALID_SPEC: "应用配置无效，请检查源码、制品或部署目标设置。",
  APPLICATION_ERROR_REASON_CLUSTER_UNAVAILABLE: "控制面集群暂时不可用，请稍后重试。",
}

const artifactMessages: Record<ArtifactErrorReason, string | undefined> = {
  ARTIFACT_ERROR_REASON_UNSPECIFIED: undefined,
  ARTIFACT_ERROR_REASON_NOT_FOUND: "未找到该制品记录。",
  ARTIFACT_ERROR_REASON_APPLICATION_NOT_FOUND: "未找到指定的应用。",
  ARTIFACT_ERROR_REASON_INVALID_ARGUMENT: "制品查询参数无效。",
  ARTIFACT_ERROR_REASON_CLUSTER_UNAVAILABLE: "控制面集群暂时不可用，请稍后重试。",
  ARTIFACT_ERROR_REASON_REGISTRY_UNAVAILABLE: "镜像库服务暂时不可用，请稍后重试。",
  ARTIFACT_ERROR_REASON_CONFLICT: "制品空间状态发生冲突，请刷新后重试。",
}

const GIT_UPSTREAM_REASONS: ReadonlySet<string> = new Set([
  "REPO_CONN_ERROR_REASON_GIT_AUTH_FAILED",
  "REPO_CONN_ERROR_REASON_GIT_UPSTREAM_UNAVAILABLE",
  "PIPELINE_ERROR_REASON_GIT_AUTH_FAILED",
  "PIPELINE_ERROR_REASON_GIT_UPSTREAM_UNAVAILABLE",
])

// Git 托管平台返回的原因（如缺少的令牌权限）直接附在提示后，便于定位。
function withGitUpstreamDetail(reason: string, message: string, detail?: string): string {
  const trimmed = detail?.trim()
  if (!trimmed || !GIT_UPSTREAM_REASONS.has(reason)) return message
  return `${message.replace(/。$/, "")}：${trimmed}`
}

export function resolveConsoleError(
  error: unknown,
  fallback = "请求未成功，请稍后重试。"
): ConsoleErrorFeedback {
  const classified = classifyApiError(error)

  if (classified.kind === "cancelled") {
    return {
      message: "请求已取消。",
      isUnauthenticated: false,
      isForbidden: false,
    }
  }
  if (classified.isTimeout) {
    return {
      message: "请求响应超时，请检查网络连接后重试。",
      isUnauthenticated: false,
      isForbidden: false,
      reason: classified.reason,
    }
  }
  if (classified.kind === "network") {
    return {
      message: "网络连接异常，无法访问云控制面。",
      isUnauthenticated: false,
      isForbidden: false,
    }
  }
  if (classified.isUnauthenticated) {
    return {
      message: isReauthCircuitOpen()
        ? "当前浏览器会话令牌未能通过云控制面校验，请点击「重新登录」清理旧会话后重试。"
        : "登录会话已过期，正在为您重新验证身份…",
      isUnauthenticated: true,
      isForbidden: false,
      reason: classified.reason,
    }
  }
  const { reason } = classified
  if (isServiceErrorReason(reason)) {
    let message = cloudRunMessages[reason] ?? fallback
    if (reason === "SERVICE_ERROR_REASON_INVALID_SPEC") {
      if (classified.method === "ListRevisionLogs" || classified.method === "WatchRevisionLogs") {
        message = "日志筛选条件或翻页位置无效，请重新查询。"
      } else if (classified.method === "ListServiceEvents") {
        message = "事件筛选条件无效，请重新选择版本和级别。"
      }
    } else if (reason === "SERVICE_ERROR_REASON_CONFLICT" && classified.method === "WatchRevisionLogs") {
      message = "当前版本无法继续追踪，请刷新版本状态或回看历史日志。"
    }
    return {
      message,
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (classified.httpStatus === 429 || reason === "RATE_LIMITED") {
    return {
      message: "请求过于频繁，请稍候片刻再试。",
      isUnauthenticated: false,
      isForbidden: false,
      reason: classified.reason,
    }
  }

  if (isOrganizationErrorReason(reason) && organizationMessages[reason]) {
    return {
      message: organizationMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isProjectErrorReason(reason) && projectMessages[reason]) {
    return {
      message: projectMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isMembershipErrorReason(reason) && membershipMessages[reason]) {
    return {
      message: membershipMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isRepoConnErrorReason(reason) && repoConnMessages[reason]) {
    return {
      message: withGitUpstreamDetail(reason, repoConnMessages[reason], classified.serverMessage),
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isPipelineErrorReason(reason) && pipelineMessages[reason]) {
    return {
      message: withGitUpstreamDetail(reason, pipelineMessages[reason], classified.serverMessage),
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isPipelineRunErrorReason(reason) && pipelineRunMessages[reason]) {
    return {
      message: pipelineRunMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isEnvErrorReason(reason) && envMessages[reason]) {
    return {
      message: envMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isApplicationErrorReason(reason) && applicationMessages[reason]) {
    return {
      message: applicationMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isArtifactErrorReason(reason) && artifactMessages[reason]) {
    return {
      message: artifactMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }
  if (isServiceAccountErrorReason(reason) && serviceAccountMessages[reason]) {
    return {
      message: serviceAccountMessages[reason],
      isUnauthenticated: false,
      isForbidden: classified.isForbidden,
      reason,
    }
  }

  if (classified.isForbidden) {
    return {
      message: "你当前的权限不足以执行此操作。",
      isUnauthenticated: false,
      isForbidden: true,
      reason,
    }
  }
  if (
    classified.service !== "ServiceService" &&
    classified.service !== "RevisionService" &&
    classified.serverMessage &&
    (classified.isCrudError || classified.httpStatus === 400)
  ) {
    return {
      message: classified.isCrudError ? `输入参数不合法：${classified.serverMessage}` : classified.serverMessage,
      isUnauthenticated: false,
      isForbidden: false,
      reason,
    }
  }

  return {
    message: fallback,
    isUnauthenticated: false,
    isForbidden: false,
    reason,
  }
}
