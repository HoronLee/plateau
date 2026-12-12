import type { Revision, Service, UpdateServiceRequest } from "@plateau/api/plateau/cloudrun/v1"
import { ServiceName, ServiceUpdateFields } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import { buildUpdatePatch } from "@servora/proto-utils/crud"

export const serviceIdPattern = /^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$/

export interface ServiceSearch {
  tab?: "overview" | "revisions" | "logs" | "events"
  revision?: string
}

export function serviceSearch({ tab, revision }: Record<string, unknown>): ServiceSearch {
  if (tab === "logs") {
    return { tab, revision: revision === undefined || typeof revision === "string" ? revision : "" }
  }
  return { tab: tab === "revisions" || tab === "events" ? tab : "overview" }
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

export function serviceStatus(resource: Service | Revision) {
  const ready = resource.conditions?.find((condition) => condition.type === "Ready")
  if (ready?.reason === "ClusterUnavailable") return { tone: "danger", label: "区域不可用" } as const
  if (ready?.reason === "ServiceNotFound") return { tone: "danger", label: "服务缺失" } as const
  if (resource.reconciling) return { tone: "warning", label: "部署中" } as const
  if (ready?.status === "CONDITION_STATUS_TRUE") return { tone: "success", label: "就绪" } as const
  if (ready?.status === "CONDITION_STATUS_FALSE") return { tone: "danger", label: "异常" } as const
  return { tone: "neutral", label: "未知" } as const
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
