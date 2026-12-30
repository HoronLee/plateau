import type {
  Container, ContainerPortProtocol, CreateServiceRequest, EnvVar, IngressTraffic, Probe, RegistryAuth,
  RevisionTemplate, Service, UpdateServiceRequest,
} from "@plateau/api/plateau/cloudrun/v1"
import { ServiceName, ServiceUpdateFields } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import type { Location } from "@plateau/api/plateau/location/v1"
import { buildUpdatePatch } from "@servora/proto-utils/crud"

import { locationQuota } from "./quota.ts"
import { serviceIdPattern } from "./service-model.ts"

const reservedNames = new Set(["PORT", "K_SERVICE", "K_REVISION", "K_CONFIGURATION"])

function envNameError(name: string, names: Set<string>) {
  if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name) || name.length > 253) {
    return "限 1 至 253 位字母、数字和下划线，不能以数字开头。"
  }
  if (reservedNames.has(name)) return "此变量名由平台保留。"
  if (names.has(name)) return "变量名重复。"
}

export function parseDotEnv(text: string, existing: { name: string }[]) {
  const names = new Set(existing.map(({ name }) => name))
  const rows: { name: string; value: string }[] = []
  const errors: string[] = []
  text.split(/\r?\n/).forEach((line, index) => {
    if (!line.trim() || line.trimStart().startsWith("#")) return
    const separator = line.indexOf("=")
    const name = line.slice(0, separator).trim()
    const error = separator < 0 ? "缺少等号。" : envNameError(name, names)
    if (error) {
      errors.push(`第 ${index + 1} 行：${error}`)
      return
    }
    names.add(name)
    rows.push({ name, value: line.slice(separator + 1) })
  })
  return { rows: errors.length ? [] : rows, errors }
}

export type EnvDraft = { name: string } & (
  | { value: string }
  | { secretValue: string }
  | { originalName: string }
)

export const probeTimings = [
  { key: "initialDelaySeconds", label: "初始延迟（秒）", min: 0, max: 240 },
  { key: "timeoutSeconds", label: "超时（秒）", min: 1, max: 240 },
  { key: "periodSeconds", label: "周期（秒）", min: 1, max: 240 },
  { key: "failureThreshold", label: "失败阈值", min: 1, max: 10 },
] as const

export type ProbeDraft = {
  kind: "httpGet" | "tcpSocket"
  path?: string
  port?: string
} & Partial<Record<typeof probeTimings[number]["key"], string>>

function initialProbe(probe?: Probe): ProbeDraft | undefined {
  if (!probe) return
  const draft: ProbeDraft = {
    kind: probe.httpGet ? "httpGet" : "tcpSocket",
    path: probe.httpGet?.path,
    port: (probe.httpGet?.port ?? probe.tcpSocket?.port)?.toString(),
  }
  for (const { key } of probeTimings) draft[key] = probe[key]?.toString()
  return draft
}

function probeRequest(draft?: ProbeDraft): Probe | undefined {
  if (!draft) return
  const port = draft.port ? { port: Number(draft.port) } : {}
  const probe: Probe = draft.kind === "httpGet"
    ? { httpGet: { path: draft.path?.trim() || "/", ...port } }
    : { tcpSocket: port }
  for (const { key } of probeTimings) {
    if (draft[key]) probe[key] = Number(draft[key])
  }
  return probe
}

export type ServiceDraft = {
  serviceId: string
  image: string
  displayName: string
  description: string
  registryAuth?: RegistryAuth | null
  command: string[]
  args: string[]
  env: EnvDraft[]
  cpu?: string
  memory?: string
  ingress: IngressTraffic
  containerPort: string
  h2c: boolean
  startupProbe?: ProbeDraft
  livenessProbe?: ProbeDraft
  minInstanceCount?: string
  maxInstanceCount?: string
  maxInstanceRequestConcurrency?: string
  timeoutSeconds?: string
}

export function initialServiceDraft(service?: Service): ServiceDraft {
  const template = service?.template
  const container = template?.container
  return {
    serviceId: service?.name ? ServiceName.tryParse(service.name)?.service ?? "" : "",
    image: container?.image ?? "",
    displayName: service?.displayName ?? "",
    description: service?.description ?? "",
    command: container?.command ?? [],
    args: container?.args ?? [],
    env: (container?.env ?? []).map(({ name = "", hasSecret, value }) =>
      hasSecret ? { name, originalName: name } : { name, value: value ?? "" }
    ),
    cpu: container?.cpu,
    memory: container?.memory,
    ingress: service?.ingress === "INGRESS_TRAFFIC_INTERNAL_ONLY" ? service.ingress : "INGRESS_TRAFFIC_ALL",
    containerPort: String(container?.containerPort ?? 8080),
    h2c: container?.protocol === "CONTAINER_PORT_PROTOCOL_H2C",
    startupProbe: initialProbe(container?.startupProbe),
    livenessProbe: initialProbe(container?.livenessProbe),
    minInstanceCount: template?.minInstanceCount?.toString(),
    maxInstanceCount: template?.maxInstanceCount?.toString(),
    maxInstanceRequestConcurrency: template?.maxInstanceRequestConcurrency?.toString(),
    timeoutSeconds: template?.timeoutSeconds?.toString(),
  }
}

function integerError(value: string, min: number, max?: number) {
  const number = Number(value)
  if (!/^\d+$/.test(value) || number < min || number > (max ?? 2147483647)) {
    return max === undefined ? `请输入不小于 ${min} 的整数。` : `请输入 ${min} 至 ${max} 之间的整数。`
  }
}

function optionalNumber(value?: string) {
  return value ? Number(value) : undefined
}

function requestFields(draft: ServiceDraft) {
  const protocol: ContainerPortProtocol = draft.h2c ? "CONTAINER_PORT_PROTOCOL_H2C" : "CONTAINER_PORT_PROTOCOL_HTTP1"
  const auth = draft.registryAuth
  const server = auth?.server?.trim()
  return {
    displayName: draft.displayName,
    description: draft.description,
    ingress: draft.ingress,
    ...(auth !== undefined && {
      registryAuth: auth && {
        ...(server && { server }), username: auth.username?.trim(), password: auth.password,
      },
    }),
    templateMinInstanceCount: optionalNumber(draft.minInstanceCount),
    templateMaxInstanceCount: optionalNumber(draft.maxInstanceCount),
    templateMaxInstanceRequestConcurrency: optionalNumber(draft.maxInstanceRequestConcurrency),
    templateTimeoutSeconds: optionalNumber(draft.timeoutSeconds),
    templateContainerImage: draft.image.trim(),
    templateContainerCommand: draft.command,
    templateContainerArgs: draft.args,
    templateContainerEnv: draft.env.map((row): EnvVar => {
      const { name } = row
      if ("originalName" in row) return { name, retainSecret: true }
      if ("secretValue" in row) return { name, secretValue: row.secretValue }
      return { name, value: row.value }
    }),
    templateContainerCpu: draft.cpu,
    templateContainerMemory: draft.memory,
    templateContainerContainerPort: Number(draft.containerPort),
    templateContainerProtocol: protocol,
    templateContainerStartupProbe: probeRequest(draft.startupProbe),
    templateContainerLivenessProbe: probeRequest(draft.livenessProbe),
  }
}

export function buildServiceRequest(
  draft: ServiceDraft,
  location?: Location,
  original?: Service,
  quota = locationQuota(location, original?.template?.container)
): {
  errors: Record<string, string>
  request?: CreateServiceRequest | UpdateServiceRequest
} {
  const errors: Record<string, string> = {}
  const { serviceId, displayName, description } = draft
  const image = draft.image.trim()
  const parent = location?.name
  const initial = initialServiceDraft(original)
  if (original && (!original.etag || !original.template?.container || serviceId !== initial.serviceId)) {
    errors.service = "服务信息不完整或已变更，请重新加载。"
  }
  if (!original && !parent) errors.location = "请选择可用的部署区域。"
  if (!image || /\s/.test(image) || [...image].length > 1024) {
    errors.image = "请输入不含空白字符的镜像地址，最长 1024 个字符。"
  }
  if (draft.registryAuth) {
    const { server, username, password } = draft.registryAuth
    if (server && [...server.trim()].length > 253) errors.registryServer = "仓库地址最多 253 个字符。"
    if (!username?.trim() || [...username.trim()].length > 256) errors.registryUsername = "请输入用户名，最多 256 个字符。"
    if (!password) errors.registryPassword = "请输入密码。"
  }
  if (!serviceIdPattern.test(serviceId)) {
    errors.serviceId = "限 1 至 30 位小写字母、数字和连字符，以字母开头，连字符不能连续或位于末尾。"
  }
  if ([...displayName].length > 64) errors.displayName = "显示名称最多 64 个字符。"
  if ([...description].length > 512) errors.description = "描述最多 512 个字符。"
  for (const key of ["minInstanceCount", "maxInstanceCount", "maxInstanceRequestConcurrency", "timeoutSeconds"] as const) {
    const value = draft[key]
    if (value === undefined) continue
    const error = integerError(value, quota[key].min, quota[key].max)
    if (error) errors[key] = error
  }
  const min = optionalNumber(draft.minInstanceCount) ?? quota.minInstanceCount.defaultValue
  const max = optionalNumber(draft.maxInstanceCount) ?? quota.maxInstanceCount.defaultValue
  if (!errors.minInstanceCount && !errors.maxInstanceCount && min !== undefined && max !== undefined && max < min) {
    errors.maxInstanceCount = "最大实例数不能小于最小实例数。"
  }
  const portError = integerError(draft.containerPort, 1, 65535)
  if (portError) errors.containerPort = portError
  for (const key of ["cpu", "memory"] as const) {
    const value = draft[key]
    if (value !== undefined && !quota[key].options.includes(value)) errors[key] = "请重新选择此区域的可用规格。"
  }
  for (const field of ["startupProbe", "livenessProbe"] as const) {
    const probe = draft[field]
    if (!probe) continue
    const path = probe.path?.trim() || "/"
    if (probe.kind === "httpGet" && (!path.startsWith("/") || [...path].length > 1024)) {
      errors[`${field}-path`] = "路径须以 / 开头，最多 1024 个字符。"
    }
    const portError = probe.port && integerError(probe.port, 1, 65535)
    if (portError) errors[`${field}-port`] = portError
    for (const { key, min, max } of probeTimings) {
      const value = probe[key]
      const error = value && integerError(value, min, max)
      if (error) errors[`${field}-${key}`] = error
    }
  }
  const names = new Set<string>()
  const secrets = new Set(initial.env.filter((row) => "originalName" in row).map((row) => row.name))
  draft.env.forEach((row, index) => {
    const error = envNameError(row.name, names)
    if (error) errors[`env-${index}-name`] = error
    names.add(row.name)
    if ("originalName" in row && (row.originalName !== row.name || !secrets.has(row.name))) {
      errors[`env-${index}-name`] = "仅可保留同名密钥，改名后请重新填写。"
    }
    if ("secretValue" in row && !row.secretValue) errors[`env-${index}-value`] = "请填写密钥值。"
  })
  if (Object.keys(errors).length) return { errors }

  const { body, hasChanges, updateMask } = buildUpdatePatch(
    ServiceUpdateFields,
    { ...requestFields(initial), registryAuth: original?.hasRegistryAuth || undefined },
    requestFields(draft),
    { clearableFields: ["description", "registryAuth", "templateContainerStartupProbe", "templateContainerLivenessProbe"] }
  )
  if (!hasChanges) return { errors }

  const service: Service = {}
  const template: RevisionTemplate = {}
  const container: Container = {}
  if (body.displayName !== undefined) service.displayName = body.displayName
  if (body.description !== undefined) service.description = body.description
  if (body.ingress) service.ingress = body.ingress
  if (body.registryAuth) service.registryAuth = body.registryAuth
  if (body.templateMinInstanceCount !== undefined) template.minInstanceCount = body.templateMinInstanceCount
  if (body.templateMaxInstanceCount !== undefined) template.maxInstanceCount = body.templateMaxInstanceCount
  if (body.templateMaxInstanceRequestConcurrency !== undefined) {
    template.maxInstanceRequestConcurrency = body.templateMaxInstanceRequestConcurrency
  }
  if (body.templateTimeoutSeconds !== undefined) template.timeoutSeconds = body.templateTimeoutSeconds
  if (body.templateContainerImage !== undefined) container.image = body.templateContainerImage
  if (body.templateContainerCommand) container.command = body.templateContainerCommand
  if (body.templateContainerArgs) container.args = body.templateContainerArgs
  if (body.templateContainerEnv) container.env = body.templateContainerEnv
  if (body.templateContainerCpu) container.cpu = body.templateContainerCpu
  if (body.templateContainerMemory) container.memory = body.templateContainerMemory
  if (body.templateContainerContainerPort) container.containerPort = body.templateContainerContainerPort
  if (body.templateContainerProtocol) container.protocol = body.templateContainerProtocol
  if (body.templateContainerStartupProbe) container.startupProbe = body.templateContainerStartupProbe
  if (body.templateContainerLivenessProbe) container.livenessProbe = body.templateContainerLivenessProbe
  if (Object.keys(container).length) template.container = container
  if (Object.keys(template).length) service.template = template
  if (original) {
    return { errors, request: { service: { name: original.name, etag: original.etag, ...service }, updateMask } }
  }
  return { errors, request: { parent, serviceId, service } }
}
