import assert from "node:assert/strict"
import test from "node:test"
import type { Service } from "@plateau/api/plateau/cloudrun/v1"
import type { Location } from "@plateau/api/plateau/location/v1"

import { buildServiceRequest, initialServiceDraft, parseDotEnv } from "./form-model.ts"
import { editSearch, repairField } from "./service-model.ts"

const region: Location = { name: "projects/demo/locations/alpha", locationId: "alpha" }

test(".env 只拆分首个等号，忽略空行和注释，遇到冲突整批拒绝且只报告行号", () => {
  assert.deepEqual(parseDotEnv("  # test\r\n\r\n  EMPTY=\nTOKEN=a=b#c\nTEXT= ${HOME} ", []), {
    rows: [
      { name: "EMPTY", value: "" }, { name: "TOKEN", value: "a=b#c" }, { name: "TEXT", value: " ${HOME} " },
    ],
    errors: [],
  })
  const result = parseDotEnv("NEW=ok\nBROKEN\nNEW=private\nTOKEN=private\nPORT=42\n1BAD=yes", [{ name: "TOKEN" }])
  assert.deepEqual(result.rows, [])
  assert.equal(result.errors.length, 5)
  result.errors.forEach((error, index) => {
    assert.ok(error.includes(`第 ${index + 2} 行`))
    assert.doesNotMatch(error, /private|BROKEN/)
  })
})
const image = "registry.example.com/team/demo:1"
const name = "projects/demo/locations/alpha/services/example"
const etag = "original"
const service: Service = {
  name, etag, displayName: "API", description: "Old",
  template: {
    minInstanceCount: 2, maxInstanceCount: 10,
    container: { image, cpu: "500m", memory: "384Mi", command: ["/bin/server"], args: ["hello world"] },
  },
  traffic: [{ revision: "projects/demo/locations/alpha/services/example/revisions/example-1", percent: 100 }],
}

test("仅需合法 ID 和镜像即可创建，未指定的配置交给地域决定", () => {
  const draft = { ...initialServiceDraft(), serviceId: "a", image: ` ${image} ` }
  const result = buildServiceRequest(draft, region)
  assert.deepEqual(result.errors, {})
  assert.deepEqual(result.request, {
    parent: region.name, serviceId: "a", service: { template: { container: { image } } },
  })
  assert.equal(buildServiceRequest(draft, undefined).request, undefined)
  for (const serviceId of ["", "A", "1demo", "trailing-", "a b", "blue--api", "blue---api", "x".repeat(31)]) {
    const invalid = buildServiceRequest({ ...draft, serviceId }, region)
    assert.ok(invalid.errors.serviceId)
    assert.equal(invalid.request, undefined)
  }
  assert.ok(buildServiceRequest({ ...draft, serviceId: "x".repeat(30) }, region).request)
  assert.ok(buildServiceRequest({ ...draft, serviceId: "blue-api" }, region).request)
  for (const invalid of ["  ", "demo image", "a\tb", "x".repeat(1025)]) {
    assert.ok(buildServiceRequest({ ...draft, image: invalid }, region).errors.image)
  }
  assert.ok(buildServiceRequest({ ...draft, displayName: "云".repeat(65) }, region).errors.displayName)
  assert.ok(buildServiceRequest({ ...draft, description: "云".repeat(513) }, region).errors.description)
})

test("部署仅更新改动的字段，保留原 etag 和固定流量，清空数组发送空列表", () => {
  const draft = initialServiceDraft(service)
  assert.equal(draft.serviceId, "example")
  assert.equal(draft.cpu, "500m")
  assert.equal(draft.memory, "384Mi")
  assert.deepEqual(buildServiceRequest(draft, region, service), { errors: {} })
  assert.deepEqual(buildServiceRequest({ ...draft, description: "" }, region, service).request, {
    service: { name, etag }, updateMask: "description",
  })
  assert.deepEqual(buildServiceRequest({ ...draft, image: "demo:2" }, region, service).request, {
    service: { name, etag, template: { container: { image: "demo:2" } } },
    updateMask: "template.container.image",
  })
  assert.deepEqual(buildServiceRequest({ ...draft, command: [], args: [] }, region, service).request, {
    service: { name, etag, template: { container: { command: [], args: [] } } },
    updateMask: "template.container.command,template.container.args",
  })
  const args = ["--message", "a b", ""]
  assert.deepEqual(buildServiceRequest({ ...draft, args }, region, service).request, {
    service: { name, etag, template: { container: { args } } }, updateMask: "template.container.args",
  })
  assert.equal(buildServiceRequest({ ...draft, image: "demo:2" }, region, { ...service, etag: "" }).request, undefined)
})

test("修复入口只定位当前配置，手动改端口后仅提交端口及原 etag", () => {
  const field = "template.container.container_port"
  const original: Service = {
    ...service, template: { container: { image, containerPort: 9847 } },
    servingState: "SERVING_STATE_SERVING",
    latestDeployment: {
      phase: "DEPLOYMENT_PHASE_FAILED", diagnostic: {
        reason: "DIAGNOSTIC_REASON_CONNECTION_REFUSED", fieldPath: field, targetPort: 9847, previousReadyPort: 9898,
      }
    },
  }
  const draft = initialServiceDraft(original)
  assert.equal(repairField(editSearch({ field }).field), "containerPort")
  assert.equal(repairField(editSearch({ field: "template.container.liveness_probe.tcp_socket.port" }).field), "livenessProbe-port")
  assert.equal(repairField(editSearch({ field: "registry_auth" }).field), "registryMode")
  assert.equal(repairField(editSearch({ field: "template.container.env" }).field), "env")
  for (const value of ["registryPassword", "description", "constructor", "__proto__", [field]]) {
    assert.deepEqual(editSearch({ field: value }), {})
  }
  assert.equal(draft.containerPort, "9847")
  assert.equal(buildServiceRequest(draft, region, original).request, undefined)
  assert.deepEqual(buildServiceRequest({ ...draft, containerPort: "9898" }, region, original).request, {
    service: { name, etag, template: { container: { containerPort: 9898 } } }, updateMask: field,
  })
})

test("换区重验显式规格和扩缩范围，保留合法零值与协议改动", () => {
  const draft = {
    ...initialServiceDraft(), image, serviceId: "demo", cpu: "2", memory: "2Gi",
    minInstanceCount: "2", maxInstanceCount: "4", maxInstanceRequestConcurrency: "50",
    timeoutSeconds: "120", containerPort: "8081", h2c: true, ingress: "INGRESS_TRAFFIC_INTERNAL_ONLY" as const,
  }
  assert.deepEqual(buildServiceRequest(draft, region).request?.service, {
    ingress: "INGRESS_TRAFFIC_INTERNAL_ONLY",
    template: {
      minInstanceCount: 2, maxInstanceCount: 4, maxInstanceRequestConcurrency: 50, timeoutSeconds: 120,
      container: { image, cpu: "2", memory: "2Gi", containerPort: 8081, protocol: "CONTAINER_PORT_PROTOCOL_H2C" },
    },
  })
  const small = {
    ...region, metadata: {
      max_cpu_milli: "1000", max_memory_bytes: "1073741824", max_min_instance_count: "1",
      default_min_instance_count: "1", default_max_instance_count: "2", max_instance_count: "3",
      max_concurrency: "25", max_timeout_seconds: "90",
    },
  }
  const invalid = buildServiceRequest(draft, small)
  assert.equal(invalid.request, undefined)
  for (const key of ["cpu", "memory", "minInstanceCount", "maxInstanceCount", "maxInstanceRequestConcurrency", "timeoutSeconds"]) {
    assert.ok(invalid.errors[key], key)
  }
  for (const containerPort of ["", "0", "1.1", "65536"]) {
    assert.ok(buildServiceRequest({ ...draft, containerPort }, region).errors.containerPort)
  }
  for (const maxInstanceCount of ["0", "-1", "1", "2.5"]) {
    assert.ok(buildServiceRequest({ ...draft, maxInstanceCount }, region).errors.maxInstanceCount)
  }
  const updated = buildServiceRequest({ ...initialServiceDraft(service), minInstanceCount: "0" }, region, service)
  assert.deepEqual(updated.request, {
    service: { name, etag, template: { minInstanceCount: 0 } }, updateMask: "template.min_instance_count",
  })
})

test("环境变量整组替换，只允许同名旧密钥保留，改名和新增密钥均须填值", () => {
  const original = {
    ...service, template: { container: { image, env: [{ name: "TOKEN", hasSecret: true }, { name: "PLAIN", value: "x" }] } },
  }
  const draft = initialServiceDraft(original)
  assert.deepEqual(buildServiceRequest(draft, region, original), { errors: {} })
  assert.deepEqual(buildServiceRequest({ ...draft, image: "demo:2" }, region, original).request?.service?.template, {
    container: { image: "demo:2" },
  })
  const env = [draft.env[0], { name: "PLAIN", value: "" }, { name: "NEW", secretValue: " a " }]
  const retained = buildServiceRequest({ ...draft, env }, region, original)
  assert.deepEqual(retained.request, {
    service: {
      name, etag, template: {
        container: {
          env: [
            { name: "TOKEN", retainSecret: true }, { name: "PLAIN", value: "" }, { name: "NEW", secretValue: " a " },
          ]
        }
      }
    },
    updateMask: "template.container.env",
  })
  const renamed = buildServiceRequest({ ...draft, env: [{ ...draft.env[0], name: "RENAMED" }] }, region, original)
  assert.ok(renamed.errors["env-0-name"])
  assert.equal(renamed.request, undefined)
  for (const invalid of [
    [draft.env[0], draft.env[0]], [{ name: "KEY", secretValue: "" }],
    ...["", "PORT", "K_SERVICE", "K_CONFIGURATION", "K_REVISION", "A-B", "0a", "a".repeat(254)].map((name) => [{ name, value: "" }]),
  ]) {
    assert.equal(buildServiceRequest({ ...draft, env: invalid }, region, original).request, undefined)
  }
  assert.equal(buildServiceRequest(draft, region).request, undefined)
  const fresh = [{ name: "TOKEN", secretValue: "new" }]
  assert.deepEqual(buildServiceRequest({ ...draft, env: fresh }, region).request?.service?.template?.container?.env, fresh)
})

test("删除最后一个密钥、改为普通变量或仅轮换密钥时只更新新部署的环境变量", () => {
  const original = { ...service, template: { container: { image, env: [{ name: "TOKEN", hasSecret: true }] } } }
  const draft = initialServiceDraft(original)
  for (const env of [[], [{ name: "TOKEN", value: "plain" }], [{ name: "TOKEN", secretValue: "new" }]]) {
    assert.deepEqual(buildServiceRequest({ ...draft, env }, region, original), {
      errors: {},
      request: { service: { name, etag, template: { container: { env } } }, updateMask: "template.container.env" },
    })
  }
})

test("部署可同时删除、改名、保留、转为普通变量和轮换密钥", () => {
  const original = {
    ...service, template: {
      container: {
        image, env: [
          { name: "KEEP", hasSecret: true }, { name: "ROTATE", hasSecret: true },
          { name: "REMOVE", hasSecret: true }, { name: "OLD_NAME", hasSecret: true },
          { name: "TO_PLAIN", hasSecret: true }, { name: "PLAIN", value: "x" },
        ]
      }
    },
  }
  const draft = initialServiceDraft(original)
  const env = [
    { name: "NEW_NAME", secretValue: "new" }, draft.env[0],
    { name: "TO_PLAIN", value: "" }, { name: "ROTATE", secretValue: "replacement" },
  ]
  assert.deepEqual(buildServiceRequest({ ...draft, env }, region, original), {
    errors: {},
    request: {
      service: {
        name, etag, template: {
          container: {
            env: [
              { name: "NEW_NAME", secretValue: "new" }, { name: "KEEP", retainSecret: true },
              { name: "TO_PLAIN", value: "" }, { name: "ROTATE", secretValue: "replacement" },
            ]
          }
        }
      },
      updateMask: "template.container.env",
    },
  })
})

test("凭据可独立或混合清除，保持时省略，替换时仅裁剪用户名和仓库地址", () => {
  const original = { ...service, hasRegistryAuth: true }
  const draft = initialServiceDraft(original)
  assert.deepEqual(buildServiceRequest(draft, region, original), { errors: {} })
  const clear = { ...draft, registryAuth: null }
  assert.deepEqual(buildServiceRequest(clear, region, original).request, {
    service: { name, etag }, updateMask: "registry_auth",
  })
  assert.deepEqual(buildServiceRequest({ ...clear, displayName: "New" }, region, original).request, {
    service: { name, etag, displayName: "New" }, updateMask: "display_name,registry_auth",
  })
  const registryAuth = { username: " me ", password: " spaced ", server: "  " }
  assert.deepEqual(buildServiceRequest({ ...draft, registryAuth }, region, original).request, {
    service: { name, etag, registryAuth: { username: "me", password: " spaced " } }, updateMask: "registry_auth",
  })
  for (const invalid of [{ username: " " }, { username: "a".repeat(257) }, { password: "" }, { server: "a".repeat(254) }]) {
    const result = buildServiceRequest({ ...draft, registryAuth: { ...registryAuth, ...invalid } }, region, original)
    assert.equal(result.request, undefined)
    assert.doesNotMatch(JSON.stringify(result.errors), /spaced/)
  }
})

test("探针按父字段换类型或删除，校验探针端口、HTTP 路径和可选整数", () => {
  const original = {
    ...service, template: {
      container: {
        image, startupProbe: { httpGet: { path: "/ready", port: 8080 } }, livenessProbe: { tcpSocket: { port: 9000 } },
      }
    },
  }
  const draft = initialServiceDraft(original)
  assert.deepEqual(buildServiceRequest(draft, region, original), { errors: {} })
  assert.deepEqual(buildServiceRequest({ ...draft, startupProbe: undefined }, region, original).request, {
    service: { name, etag }, updateMask: "template.container.startup_probe",
  })
  const startupProbe = { kind: "tcpSocket" as const, initialDelaySeconds: "0", path: "/discarded" }
  assert.deepEqual(buildServiceRequest({ ...draft, startupProbe, livenessProbe: undefined }, region, original).request, {
    service: { name, etag, template: { container: { startupProbe: { tcpSocket: {}, initialDelaySeconds: 0 } } } },
    updateMask: "template.container.startup_probe,template.container.liveness_probe",
  })
  assert.deepEqual(buildServiceRequest({ ...draft, livenessProbe: { kind: "httpGet" } }, region, original)
    .request?.service?.template?.container?.livenessProbe, { httpGet: { path: "/" } })
  for (const invalid of [
    { path: "bad" }, { path: `/${"x".repeat(1024)}` }, { port: "0" }, { port: "65536" },
    { initialDelaySeconds: "-1" }, { initialDelaySeconds: "241" }, { periodSeconds: "0" },
    { timeoutSeconds: "241" }, { periodSeconds: "0.5" }, { failureThreshold: "0" }, { failureThreshold: "11" },
  ]) {
    const result = buildServiceRequest({ ...draft, startupProbe: { kind: "httpGet", ...invalid } }, region, original)
    assert.equal(result.request, undefined)
    assert.ok(Object.keys(result.errors).some((key) => key.startsWith("startupProbe")))
  }
})
