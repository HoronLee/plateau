import assert from "node:assert/strict"
import test from "node:test"

import { availableLocations, locationQuota } from "./quota.ts"

test("只允许当前项目的具体地域，补齐缺失的地域 ID，保留服务端顺序", () => {
  const locations = [
    { name: "invalid" },
    { name: "projects/demo/locations/-" },
    { name: "projects/-/locations/alpha" },
    { name: "projects/demo/locations/other", locationId: "alpha" },
    { name: "projects/other/locations/beta", locationId: "beta" },
    { name: "projects/demo/locations/alpha" },
    { name: "projects/demo/locations/beta", locationId: "beta" },
  ]
  assert.deepEqual(availableLocations(locations, "demo"), [
    { name: "projects/demo/locations/alpha", locationId: "alpha" },
    { name: "projects/demo/locations/beta", locationId: "beta" },
  ])
  assert.deepEqual(availableLocations(locations, "missing"), [])
  assert.deepEqual(availableLocations(locations, "-"), [])
})

test("地域配额按毫核和字节过滤档位，保留零值、地域默认值与已有规格", () => {
  const quota = locationQuota({
    metadata: {
      min_cpu_milli: "500", max_cpu_milli: "1000", default_cpu: "0.75",
      min_memory_bytes: "268435456", max_memory_bytes: "536870912", default_memory: "384Mi",
      default_min_instance_count: "0", max_min_instance_count: "0",
      default_max_instance_count: "2", max_instance_count: "3",
      default_max_concurrency: "12", max_concurrency: "24",
      default_timeout_seconds: "60", max_timeout_seconds: "120",
    },
  }, { cpu: "500m", memory: "320Mi" })
  assert.deepEqual(quota.cpu.options, ["0.5", "1", "0.75", "500m"])
  assert.deepEqual(quota.memory.options, ["256Mi", "512Mi", "384Mi", "320Mi"])
  assert.equal(quota.cpu.defaultValue, "0.75")
  assert.equal(quota.memory.defaultValue, "384Mi")
  assert.deepEqual(quota.minInstanceCount, { min: 0, max: 0, defaultValue: 0 })
  assert.deepEqual(quota.maxInstanceCount, { min: 1, max: 3, defaultValue: 2 })
  assert.deepEqual(quota.maxInstanceRequestConcurrency, { min: 1, max: 24, defaultValue: 12 })
  assert.deepEqual(quota.timeoutSeconds, { min: 1, max: 120, defaultValue: 60 })
  const missing = locationQuota({ metadata: { default_min_instance_count: "", max_concurrency: "bad" } })
  assert.equal(missing.cpu.defaultValue, undefined)
  assert.equal(missing.memory.defaultValue, undefined)
  assert.equal(missing.minInstanceCount.defaultValue, undefined)
  assert.equal(missing.maxInstanceRequestConcurrency.max, undefined)
})
