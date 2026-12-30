import type {
  DeploymentDiagnostic, DeploymentPhase, Revision, Service, ServiceEvent, UpdateServiceRequest,
} from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceFields, ServiceName, ServiceUpdateFields } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import type { OrganizationRole, ProjectMember } from "@plateau/api/plateau/resourcemanager/v1"
import { buildUpdatePatch } from "@servora/proto-utils/crud"
import { classifyApiError } from "@servora/proto-utils/errors"

export const serviceIdPattern = /^(?!.*--)[a-z]([a-z0-9-]{0,28}[a-z0-9])?$/

export interface ServiceSearch {
  tab?: "overview" | "revisions" | "logs" | "events"
  revision?: string
}

export function logSearch({ revision }: Record<string, unknown>): { revision?: string } {
  return { revision: revision === undefined || typeof revision === "string" ? revision : "" }
}

export function serviceSearch({ tab, revision }: Record<string, unknown>): ServiceSearch {
  if (tab === "logs" || tab === "events") return { tab, ...logSearch({ revision }) }
  return { tab: tab === "revisions" ? tab : "overview" }
}

export function revisionName(serviceName: string, revision?: string) {
  if (!revision || !/^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$/.test(revision)) return
  const parent = ServiceName.tryParse(serviceName)
  if (!parent || ServiceName.containsWildcard(parent) || !revision.startsWith(`${parent.service}-`)) return
  return RevisionName.format({ ...parent, revision })
}

export function belongsToService(serviceName: string | undefined, name: string | undefined): name is string {
  if (!serviceName || !name) return false
  const parts = RevisionName.tryParse(name)
  return parts !== null && revisionName(serviceName, parts.revision) === name
}

export function logTarget(service: Service, history: ReadonlyMap<string, Revision>, revisionId?: string) {
  if (revisionId !== undefined) return revisionName(service.name!, revisionId)
  if (service.latestDeployment && !service.latestDeployment.revision) return
  const latest = service.latestDeployment?.revision || service.latestCreatedRevision
  if (!latest) return history.keys().next().value
  return belongsToService(service.name, latest) ? latest : undefined
}

export function eventFilter(parent: string, revision?: string, level?: string) {
  const clauses = []
  if (revision === "@none") clauses.push("revision_not_created = true")
  else if (revision !== undefined) {
    const name = revisionName(parent, revision)
    if (!name) return null
    clauses.push(`revision = ${JSON.stringify(name)}`)
  }
  if (level === "Warning" || level === "Normal") clauses.push(`type = "${level}"`)
  return clauses.join(" AND ")
}

export function canManageServices(userId: string, role?: OrganizationRole, member?: ProjectMember) {
  if (role === "ORGANIZATION_ROLE_ADMIN" || role === "ORGANIZATION_ROLE_OWNER") return true
  return member?.actorType === "MEMBER_ACTOR_TYPE_HUMAN" && member.actorId === userId &&
    member.roles?.some((role) => role === "PROJECT_ROLE_EDITOR" || role === "PROJECT_ROLE_ADMIN") === true
}

export function serviceRows(services: Service[], projectId: string, region: string, keyword: string) {
  const term = keyword.trim().toLowerCase()
  return services.flatMap((service) => {
    const parts = ServiceName.tryParse(service.name ?? "")
    if (!parts || parts.project !== projectId || ServiceName.containsWildcard(parts)) return []
    if (region !== "-" && parts.location !== region) return []
    const fields = [parts.service, service.displayName, service.template?.container?.image]
    if (term && !fields.some((field) => field?.toLowerCase().includes(term))) return []
    return [{ service, locationId: parts.location, serviceId: parts.service }]
  })
}

export function serviceStatus(service: Service) {
  if (service.servingState === "SERVING_STATE_SERVING") return { tone: "success", label: "服务中" } as const
  const reason = service.conditions?.find((condition) => condition.type === "Ready")?.reason
  if (reason === "ServiceNotFound") return { tone: "danger", label: "服务缺失" } as const
  if (service.servingState === "SERVING_STATE_UNAVAILABLE") return { tone: "danger", label: "暂无可用入口" } as const
  return { tone: "neutral", label: reason === "ClusterUnavailable" ? "区域暂不可达" : "待确认" } as const
}

export function deploymentStatus(phase?: DeploymentPhase) {
  switch (phase) {
    case "DEPLOYMENT_PHASE_STARTING": return { tone: "warning", label: "启动中" } as const
    case "DEPLOYMENT_PHASE_WAITING_FOR_READINESS": return { tone: "warning", label: "等待就绪" } as const
    case "DEPLOYMENT_PHASE_READY": return { tone: "success", label: "就绪" } as const
    case "DEPLOYMENT_PHASE_SCALED_TO_ZERO": return { tone: "neutral", label: "已缩零" } as const
    case "DEPLOYMENT_PHASE_FAILED": return { tone: "danger", label: "失败" } as const
    default: return { tone: "neutral", label: "待确认" } as const
  }
}

export function isDeploying(phase?: DeploymentPhase) {
  return phase === "DEPLOYMENT_PHASE_STARTING" || phase === "DEPLOYMENT_PHASE_WAITING_FOR_READINESS"
}

export function isTemporaryReadError(error: unknown) {
  const { kind, httpStatus, isTimeout, isForbidden, isUnauthenticated } = classifyApiError(error)
  if (isForbidden || isUnauthenticated) return false
  return kind === "network" || isTimeout || httpStatus === 408 || httpStatus === 429 || (httpStatus ?? 0) >= 500
}

export function replicaCounts(revision: Revision) {
  return revision.replicaCountsKnown ? `${revision.actualReplicas ?? 0} / ${revision.desiredReplicas ?? 0}` : "待确认"
}

const repairFields = new Map<string, string>([
  [ServiceFields.registryAuth, "registryMode"],
  [ServiceFields.templateContainerImage, "image"],
  [ServiceFields.templateContainerCommand, "command"],
  [ServiceFields.templateContainerArgs, "args"],
  [ServiceFields.templateContainerEnv, "env"],
  [ServiceFields.templateContainerMemory, "memory"],
  [ServiceFields.templateContainerCpu, "cpu"],
  [ServiceFields.templateContainerContainerPort, "containerPort"],
  [ServiceFields.templateContainerStartupProbe, "startupProbe"],
  [ServiceFields.templateContainerStartupProbeHttpGetPort, "startupProbe-port"],
  [ServiceFields.templateContainerStartupProbeTcpSocketPort, "startupProbe-port"],
  [ServiceFields.templateContainerLivenessProbe, "livenessProbe"],
  [ServiceFields.templateContainerLivenessProbeHttpGetPort, "livenessProbe-port"],
  [ServiceFields.templateContainerLivenessProbeTcpSocketPort, "livenessProbe-port"],
])

export function editSearch({ field }: Record<string, unknown>): { field?: string } {
  return typeof field === "string" && repairFields.has(field) ? { field } : {}
}

export function repairField(fieldPath?: string) {
  return fieldPath ? repairFields.get(fieldPath) : undefined
}

export function diagnosticSummary(diagnostic?: DeploymentDiagnostic) {
  if (!diagnostic) return ""
  const { reason, targetPort, previousReadyPort, exitCode, restartCount, memoryLimit, message } = diagnostic
  const field = repairField(diagnostic.fieldPath)
  switch (reason) {
    case "DIAGNOSTIC_REASON_CONNECTION_REFUSED": {
      const port = field?.startsWith("startupProbe") ? "启动探针端口" :
        field?.startsWith("livenessProbe") ? "存活探针端口" : "容器端口"
      const previous = previousReadyPort && previousReadyPort !== targetPort ? `上一就绪版本使用 ${previousReadyPort}。` : ""
      return `无法连接配置的${port}${targetPort ? ` ${targetPort}` : ""}。请核对应用监听端口。${previous}`
    }
    case "DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED": {
      const check = field?.startsWith("startupProbe") ? "启动检查" :
        field?.startsWith("livenessProbe") ? "存活检查" : "就绪检查"
      if (message && /^HTTP [1-5]\d\d$/.test(message)) {
        return `${check}未通过，返回 ${message}。请核对健康检查路径和应用响应。`
      }
      const port = field?.startsWith("startupProbe") ? "启动探针端口" :
        field?.startsWith("livenessProbe") ? "存活探针端口" : "容器端口"
      const previous = previousReadyPort && previousReadyPort !== targetPort ? `上一就绪版本使用 ${previousReadyPort}。` : ""
      const head = message === "timeout" ? `容器未能在规定时间内通过${check}` : `${check}未通过`
      return `${head}。请确认应用已启动并监听配置的${port}${targetPort ? ` ${targetPort}` : ""}。${previous}`
    }
    case "DIAGNOSTIC_REASON_IMAGE_PULL_FAILED":
      return "镜像拉取失败，应用尚未启动。请核对镜像地址、标签和私有仓库凭据。"
    case "DIAGNOSTIC_REASON_CONFIGURATION_ERROR":
      if (field === "command" || field === "args") return "启动命令无法执行。请核对镜像中的可执行文件和入口参数。"
      if (field === "env") return "环境变量配置异常。请检查引用的受管密钥是否可用。"
      if (field === "registryMode") return "镜像仓库凭据不可用。请检查拉取凭据并重新部署。"
      return "容器配置异常。请核对启动命令、环境变量和受管密钥。"
    case "DIAGNOSTIC_REASON_CONTAINER_EXITED": {
      const code = exitCode === undefined ? "" : `，退出码 ${exitCode}`
      const retries = restartCount === undefined ? "" : `，已重启 ${restartCount} 次`
      return `应用容器已退出${code}${retries}。请检查启动命令和退出前的应用日志。`
    }
    case "DIAGNOSTIC_REASON_OUT_OF_MEMORY":
      return `容器因内存不足被终止${memoryLimit ? `，内存限制为 ${memoryLimit}` : ""}。请降低内存用量或提高内存限制。`
    case "DIAGNOSTIC_REASON_SCHEDULING_FAILED":
      return "实例调度失败。请检查所在区域的可用资源，或降低 CPU 和内存配置。"
    case "DIAGNOSTIC_REASON_ROUTE_NOT_READY":
      return "入口路由尚未就绪。请核对流量目标和版本状态，稍后刷新。"
    default: return ""
  }
}

export function eventSummary(event: ServiceEvent) {
  const summary = diagnosticSummary(event.diagnostic)
  if (summary) return summary
  if (event.internalProbe) return "就绪检查未通过。请检查应用是否已启动，并监听配置的容器端口。"
  switch (event.reason) {
    case "Created": return "容器已创建。"
    case "Started": return "容器已启动。"
    case "Scheduled": return "实例已分配到节点。"
    case "Pulling": return "正在拉取容器镜像。"
    case "Pulled": return "容器镜像已就绪。"
    case "CreationFailed": return "版本创建受阻。请检查部署配置和技术详情。"
    case "Unhealthy": return "健康检查未通过。请核对探针设置和应用状态。"
    case "FailedScheduling": return "实例调度失败。请检查所在区域的可用资源。"
    case "BackOff": return "平台正在等待重试。请查看技术详情。"
    default: return event.type === "Warning" ? "平台报告了警告，请查看技术详情。" : "平台事件"
  }
}

export function endpointUrl(uri?: string) {
  if (uri && /^https?:\/\//i.test(uri) && URL.canParse(uri)) return uri
}

export function editMetadata(
  service: Service,
  fields: Pick<Service, "displayName" | "description" | "ingress">
): UpdateServiceRequest | undefined {
  const patch = buildUpdatePatch(ServiceUpdateFields, {
    displayName: service.displayName ?? "",
    description: service.description,
    ingress: service.ingress,
  }, fields, { clearableFields: ["description"] })
  if (!patch.hasChanges) return
  return {
    service: { name: service.name, etag: service.etag, ...patch.body },
    updateMask: patch.updateMask,
  }
}
