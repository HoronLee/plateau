import assert from "node:assert/strict"
import test from "node:test"
import { ApiError } from "@servora/proto-utils/errors"

import {
  canManageServices, deploymentStatus, diagnosticSummary, editMetadata, endpointUrl, eventFilter,
  eventSummary, isTemporaryReadError, logSearch, logTarget, replicaCounts, revisionName, serviceIdPattern,
  serviceRows, serviceSearch, serviceStatus,
} from "./service-model.ts"
import { revisionHistory } from "./traffic.ts"

test("服务路由允许单连字符，但不能把预览地址的分隔符当作服务 ID", () => {
  for (const id of ["a", "blue-api", "blue-v2-api", `a-${"b".repeat(28)}`]) assert.match(id, serviceIdPattern)
  for (const id of ["blue--api", "blue---api", `a-${"b".repeat(29)}`]) assert.doesNotMatch(id, serviceIdPattern)
})

test("组织管理员继承项目写权限，普通成员需项目编辑权限，服务账号不能冒充登录用户", () => {
  const member = { actorType: "MEMBER_ACTOR_TYPE_HUMAN" as const, actorId: "u1" }
  assert.equal(canManageServices("u1", "ORGANIZATION_ROLE_ADMIN"), true)
  assert.equal(canManageServices("u1", "ORGANIZATION_ROLE_OWNER"), true)
  assert.equal(canManageServices("u1", "ORGANIZATION_ROLE_MEMBER", { ...member, roles: ["PROJECT_ROLE_VIEWER"] }), false)
  assert.equal(canManageServices("u1", "ORGANIZATION_ROLE_MEMBER", { ...member, roles: ["PROJECT_ROLE_EDITOR"] }), true)
  assert.equal(canManageServices("u1", undefined, { ...member, roles: ["PROJECT_ROLE_ADMIN"] }), true)
  assert.equal(canManageServices("u2", undefined, { ...member, roles: ["PROJECT_ROLE_ADMIN"] }), false)
  assert.equal(canManageServices("u1", undefined, {
    ...member, actorType: "MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT", roles: ["PROJECT_ROLE_ADMIN"],
  }), false)
})

test("缺省日志使用当前服务最新可查版本，跨项目与跨地域条目不参与选择，深链不随发布变化", () => {
  const service = { name: "projects/p/locations/east/services/web" }
  const previous = `${service.name}/revisions/web-001`
  const latest = `${service.name}/revisions/web-003`
  const pages = [{
    revisions: [
      { name: "projects/q/locations/east/services/web/revisions/web-001" },
      { name: "projects/p/locations/west/services/web/revisions/web-001" },
      { name: "projects/p/locations/east/services/api/revisions/web-001" },
      { name: previous },
    ]
  }]
  const history = revisionHistory(service, pages)
  assert.deepEqual([...history.keys()], [previous])
  assert.equal(logTarget(service, history), previous)
  const newer = { ...service, latestDeployment: { revision: latest } }
  assert.equal(logTarget(newer, history), latest)
  assert.equal(logTarget(newer, history, "web-001"), previous)
  assert.equal(logTarget(newer, history, "web-002"), `${service.name}/revisions/web-002`)
  assert.equal(logTarget(newer, history, ""), undefined)
  assert.equal(logTarget(service, new Map()), undefined)
})

test("最新发布未建出版本时只显示诊断，仍可显式查阅旧版日志", () => {
  const name = "projects/p/locations/east/services/web"
  const previous = `${name}/revisions/web-001`
  const history = new Map([[previous, { name: previous }]])
  for (const revision of [undefined, ""]) {
    const service = { name, latestCreatedRevision: previous, latestDeployment: { revision, phase: "DEPLOYMENT_PHASE_STARTING" } } as const
    assert.equal(logTarget(service, history), undefined)
    assert.equal(logTarget(service, history, "web-001"), previous)
  }
})

test("状态轮询只在暂时性故障时保留终端，服务删除或授权失效时停止", () => {
  const request = { service: "RevisionService", method: "GetRevision", message: "unavailable" }
  for (const kind of ["network", "timeout"] as const) {
    assert.equal(isTemporaryReadError(new ApiError({ ...request, kind })), true)
  }
  for (const httpStatus of [401, 403, 404, 429, 503]) {
    const error = new ApiError({ ...request, kind: "http", httpStatus })
    assert.equal(isTemporaryReadError(error), httpStatus === 429 || httpStatus === 503)
  }
})

test("故障只显示可核实的退出与内存信息，入口异常与镜像失败分别给出建议", () => {
  assert.match(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_CONTAINER_EXITED", exitCode: 0, restartCount: 2 }), /退出码 0，已重启 2 次/)
  assert.doesNotMatch(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_CONTAINER_EXITED" }), /退出码|已重启/)
  assert.match(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_OUT_OF_MEMORY", memoryLimit: "512Mi" }), /512Mi/)
  assert.match(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_IMAGE_PULL_FAILED" }), /尚未启动.*镜像地址/)
  assert.match(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_CONFIGURATION_ERROR", fieldPath: "template.container.env" }), /受管密钥/)
  assert.match(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_SCHEDULING_FAILED" }), /区域.*可用资源/)
  assert.match(diagnosticSummary({ reason: "DIAGNOSTIC_REASON_ROUTE_NOT_READY" }), /入口路由.*流量目标/)
})

test("仅缺省的日志版本可以选用最新版本，非法显式值必须提示重选", () => {
  assert.equal(serviceSearch({ tab: "logs" }).revision, undefined)
  assert.equal(serviceSearch({ tab: "logs", revision: "api-00001" }).revision, "api-00001")
  for (const revision of [123, null, "", ["api-00001", "api-00002"]]) {
    assert.equal(serviceSearch({ tab: "logs", revision }).revision, "")
  }
  assert.deepEqual(serviceSearch({ tab: "revisions", revision: "api-00001" }), { tab: "revisions" })
  assert.deepEqual(serviceSearch({ tab: "unknown" }), { tab: "overview" })
})

test("日志与事件深链锁定同一服务的指定版本，未加载的旧版也可定位", () => {
  const parent = "projects/p/locations/east/services/web"
  const name = `${parent}/revisions/web-001`
  assert.equal(revisionName(parent, "web-001"), name)
  assert.equal(logSearch({ revision: "web-001" }).revision, "web-001")
  assert.equal(logSearch({}).revision, undefined)
  assert.equal(serviceSearch({ tab: "events", revision: "web-001" }).revision, "web-001")
  assert.equal(eventFilter(parent, "web-001", "Warning"), `revision = "${name}" AND type = "Warning"`)
  assert.equal(eventFilter(parent, "@none", "Normal"), 'revision_not_created = true AND type = "Normal"')
  assert.equal(eventFilter(parent, undefined, "Warning"), 'type = "Warning"')
  assert.equal(eventFilter(parent), "")
  for (const raw of [null, 1, [], "", "-", "../web-001", "other-001", "web-", "web-a\"", "web-001/logs", name]) {
    const { revision } = logSearch({ revision: raw })
    assert.notEqual(revision, undefined)
    assert.equal(revisionName(parent, revision), undefined)
    assert.equal(eventFilter(parent, revision), null)
  }
})

test("实例已知时才显示零，版本阶段不从实例数推断", () => {
  assert.equal(replicaCounts({ actualReplicas: 0 }), "待确认")
  assert.equal(replicaCounts({ replicaCountsKnown: true, desiredReplicas: 1 }), "0 / 1")
  assert.equal(replicaCounts({ replicaCountsKnown: true }), "0 / 0")
  assert.equal(deploymentStatus("DEPLOYMENT_PHASE_STARTING").label, "启动中")
  assert.equal(deploymentStatus("DEPLOYMENT_PHASE_WAITING_FOR_READINESS").label, "等待就绪")
  assert.equal(deploymentStatus("DEPLOYMENT_PHASE_SCALED_TO_ZERO").label, "已缩零")
  assert.equal(deploymentStatus("DEPLOYMENT_PHASE_FAILED").label, "失败")
  assert.equal(deploymentStatus(undefined).label, "待确认")
})

test("列表仅筛选已加载的本项目服务，跨地域同名和缺少模板的行不丢失", () => {
  const services = [
    { name: "projects/demo/locations/east/services/api", template: { container: { image: "org/web:V2" } } },
    { name: "projects/demo/locations/west/services/api", displayName: "预览" },
    { name: "projects/other/locations/east/services/api" },
    { name: "projects/demo/locations/-/services/api" },
  ]
  assert.deepEqual(serviceRows(services, "demo", "-", "API").map((row) => row.locationId), ["east", "west"])
  assert.equal(serviceRows(services, "demo", "-", " v2 ")[0].service, services[0])
  assert.equal(serviceRows(services, "demo", "-", "预览")[0].service, services[1])
  assert.deepEqual(serviceRows(services, "demo", "west", "web"), [])
})

test("旧版仍承接流量时，即使新部署受阻也显示服务中，未观测入口时不猜测", () => {
  assert.equal(serviceStatus({
    servingState: "SERVING_STATE_SERVING", reconciling: true,
    latestDeployment: { phase: "DEPLOYMENT_PHASE_FAILED" },
    conditions: [{ type: "Ready", status: "CONDITION_STATUS_FALSE" }],
  }).label, "服务中")
  assert.equal(serviceStatus({ servingState: "SERVING_STATE_UNAVAILABLE" }).tone, "danger")
  assert.equal(serviceStatus({ servingState: "SERVING_STATE_UNKNOWN" }).tone, "neutral")
  assert.equal(serviceStatus({ conditions: [{ type: "Ready", status: "CONDITION_STATUS_TRUE" }] }).tone, "neutral")
  assert.equal(serviceStatus({ conditions: [{ type: "Ready", reason: "ClusterUnavailable" }] }).tone, "neutral")
  assert.equal(serviceStatus({ conditions: [{ type: "Ready", reason: "ServiceNotFound" }] }).tone, "danger")
})

test("事件摘要只使用已核实的探测证据，技术详情中的内网地址不会被当作配置", () => {
  const probe = {
    type: "Warning", internalProbe: true, reason: "Unhealthy",
    message: 'Readiness probe failed: Get "http://192.168.194.61:8012/": context deadline exceeded',
    diagnostic: { reason: "DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED", message: "timeout" },
  } as const
  assert.equal(eventSummary(probe), "容器未能在规定时间内通过就绪检查。请确认应用已启动并监听配置的容器端口。")
  assert.doesNotMatch(eventSummary({ ...probe, diagnostic: undefined }), /192\.168|8012|拒绝|无法连接/)
  const portTimeout = {
    reason: "DIAGNOSTIC_REASON_HEALTH_CHECK_FAILED",
    fieldPath: "template.container.container_port",
    message: "timeout",
    targetPort: 9847,
    previousReadyPort: 9898,
  } as const
  assert.equal(
    diagnosticSummary(portTimeout),
    "容器未能在规定时间内通过就绪检查。请确认应用已启动并监听配置的容器端口 9847。上一就绪版本使用 9898。"
  )
  const unhealthy = eventSummary({ ...probe, diagnostic: { ...probe.diagnostic, message: "HTTP 503" } })
  assert.match(unhealthy, /就绪检查未通过.*503/)
  assert.doesNotMatch(unhealthy, /拒绝|8012|192\.168/)
  const refused = {
    reason: "DIAGNOSTIC_REASON_CONNECTION_REFUSED", fieldPath: "template.container.container_port",
    targetPort: 9847, previousReadyPort: 9898,
  } as const
  assert.equal(diagnosticSummary(refused), "无法连接配置的容器端口 9847。请核对应用监听端口。上一就绪版本使用 9898。")
  assert.equal(eventSummary({ ...probe, diagnostic: refused }), diagnosticSummary(refused))
  assert.match(diagnosticSummary({ ...refused, fieldPath: "template.container.startup_probe.http_get.port" }), /启动探针端口 9847/)
})

test("端点仅接受绝对 HTTP(S) 地址", () => {
  for (const value of ["", "//example.org", "javascript:alert(1)", "https://", "https:relative", "http:/local", "data:text/html,hi"]) {
    assert.equal(endpointUrl(value), undefined)
  }
  assert.equal(endpointUrl("https://example.org"), "https://example.org")
  assert.equal(endpointUrl("http://example.internal:8080/api"), "http://example.internal:8080/api")
})

test("轻量编辑保留原 etag，清空描述只发送掩码，不发送模板或流量", () => {
  const service = {
    name: "projects/demo/locations/east/services/api", etag: "v1", description: "先前描述",
    template: { container: { image: "org/api" } }, traffic: [{ latestRevision: true, percent: 100 }],
  }
  assert.equal(editMetadata(service, { displayName: "", description: "先前描述" }), undefined)
  assert.deepEqual(editMetadata(service, { displayName: "", description: "", ingress: "INGRESS_TRAFFIC_ALL" }), {
    service: { name: service.name, etag: "v1", ingress: "INGRESS_TRAFFIC_ALL" },
    updateMask: "description,ingress",
  })
})
