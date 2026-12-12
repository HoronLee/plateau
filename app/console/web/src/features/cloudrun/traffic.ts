import type {
  ListRevisionsResponse,
  Revision,
  Service,
  TrafficTarget,
  TrafficTargetStatus,
  UpdateServiceRequest,
} from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName, ServiceUpdateFields } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import { makeUpdateMask } from "@servora/proto-utils/crud"

export function desiredTraffic(service: Service): TrafficTarget[] {
  if (!service.traffic?.length) return [{ latestRevision: true, percent: 100 }]
  return service.traffic.map((target) => ({ ...target, percent: target.percent ?? 0 }))
}

export function trafficByRevision(service: Service) {
  const allocations = new Map<string, { percent: number; tags: TrafficTargetStatus[] }>()
  for (const status of service.trafficStatuses ?? []) {
    const name = status.revision ?? ""
    const allocation = allocations.get(name) ?? { percent: 0, tags: [] }
    allocation.percent += status.percent ?? 0
    if (status.tag) allocation.tags.push(status)
    allocations.set(name, allocation)
  }
  return allocations
}

function trafficSignature(targets: TrafficTarget[]) {
  return targets
    .map(({ revision, percent, tag }) => JSON.stringify([revision, percent, tag || ""]))
    .sort()
    .join("\n")
}

function belongsToService(service: Service, name?: string): name is string {
  const parts = RevisionName.tryParse(name ?? "")
  return parts !== null && !RevisionName.containsWildcard(parts) &&
    ServiceName.format(parts) === service.name && parts.revision.startsWith(`${parts.service}-`)
}

export function revisionOptions(service: Service, pages: ListRevisionsResponse[] = []) {
  const options = new Map<string, Revision | undefined>()
  for (const page of pages) {
    for (const revision of page.revisions ?? []) {
      if (belongsToService(service, revision.name)) options.set(revision.name, revision)
    }
  }
  for (const { revision } of service.traffic ?? []) {
    if (belongsToService(service, revision) && !options.has(revision)) options.set(revision, undefined)
  }
  return options
}

export function canRollback(service: Service, revision: Revision) {
  return revision.name !== service.latestCreatedRevision && !revision.reconciling &&
    belongsToService(service, revision.name) &&
    revision.conditions?.some(({ type, status }) => type === "Ready" && status === "CONDITION_STATUS_TRUE") === true
}

export function rollbackTraffic(service: Service, revision: Revision): TrafficTarget[] | undefined {
  if (!canRollback(service, revision)) return
  const previews = desiredTraffic(service)
    .filter((target) => target.tag)
    .map((target) => ({ ...target, percent: 0 }))
  return [{ revision: revision.name, percent: 100 }, ...previews]
}

type TrafficPlan = {
  total: number
  issue?: { index: number; field: "revision" | "percent" | "tag"; message: string }
  request?: UpdateServiceRequest
}

export function planTraffic(service: Service, targets: TrafficTarget[]): TrafficPlan {
  const total = targets.reduce((sum, target) => sum + (target.percent ?? 0), 0)
  const parent = ServiceName.tryParse(service.name ?? "")
  if (!parent || ServiceName.containsWildcard(parent) || !service.etag) {
    return { total, issue: { index: 0, field: "revision", message: "服务信息不完整，请刷新后重试。" } }
  }
  const tags = new Set<string>()
  for (const [index, { latestRevision, revision, percent, tag }] of targets.entries()) {
    const validTarget = latestRevision === undefined
      ? belongsToService(service, revision)
      : latestRevision && revision === undefined
    if (!validTarget) {
      return { total, issue: { index, field: "revision", message: "请选择本服务的版本或跟随最新版本。" } }
    }
    if (percent === undefined || !Number.isInteger(percent) || percent < 0 || percent > 100) {
      return { total, issue: { index, field: "percent", message: "流量比例须为 0 到 100 的整数。" } }
    }
    if (!tag) continue
    if (!/^[a-z0-9]([a-z0-9-]{0,13}[a-z0-9])?$/.test(tag) || tag.includes("---")) {
      return { total, issue: { index, field: "tag", message: "Tag 限 15 位小写字母、数字和连字符，连字符不能在首尾或连续出现三次。" } }
    }
    if (tags.has(tag)) {
      return { total, issue: { index, field: "tag", message: "Tag 不能重复。" } }
    }
    tags.add(tag)
  }
  if (total !== 100) {
    return { total, issue: { index: 0, field: "percent", message: "流量比例总和须为 100%。" } }
  }
  if (trafficSignature(targets) === trafficSignature(desiredTraffic(service))) return { total }
  const traffic = targets.map(({ revision, percent, tag }) => ({
    ...(revision ? { revision } : { latestRevision: true }),
    percent,
    ...(tag && { tag }),
  }))
  return {
    total,
    request: {
      service: { name: service.name, etag: service.etag, traffic },
      updateMask: makeUpdateMask(ServiceUpdateFields, { traffic: true }),
    },
  }
}
