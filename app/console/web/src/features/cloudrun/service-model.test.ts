import assert from "node:assert/strict"
import test from "node:test"

import { editMetadata, endpointUrl, serviceRows, serviceSearch, serviceStatus } from "./service-model.ts"

test("仅缺省的日志版本可以选用最新版本，非法显式值必须提示重选", () => {
  assert.equal(serviceSearch({ tab: "logs" }).revision, undefined)
  assert.equal(serviceSearch({ tab: "logs", revision: "api-00001" }).revision, "api-00001")
  for (const revision of [123, null, "", ["api-00001", "api-00002"]]) {
    assert.equal(serviceSearch({ tab: "logs", revision }).revision, "")
  }
  assert.deepEqual(serviceSearch({ tab: "revisions", revision: "api-00001" }), { tab: "revisions" })
  assert.deepEqual(serviceSearch({ tab: "unknown" }), { tab: "overview" })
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

test("调谐、局部异常及未知条件均不显示为就绪", () => {
  const ready = { type: "Ready", status: "CONDITION_STATUS_TRUE" } as const
  assert.equal(serviceStatus({ conditions: [ready] }).tone, "success")
  assert.equal(serviceStatus({ reconciling: true, conditions: [ready] }).tone, "warning")
  assert.equal(serviceStatus({}).tone, "neutral")
  for (const reason of ["ClusterUnavailable", "ServiceNotFound"]) {
    assert.equal(serviceStatus({ conditions: [{ type: "Ready", reason }] }).tone, "danger")
  }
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
