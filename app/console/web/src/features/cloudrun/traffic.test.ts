import assert from "node:assert/strict"
import test from "node:test"
import type { Revision, Service, TrafficTarget } from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"

import { desiredTraffic, planTraffic, revisionOptions, rollbackTraffic, trafficByRevision } from "./traffic.ts"

const parent = { project: "demo", location: "east", service: "api" }
const previous = RevisionName.format({ ...parent, revision: "api-00001" })
const latest = RevisionName.format({ ...parent, revision: "api-00002" })
const service: Service = {
  name: ServiceName.format(parent),
  etag: "original",
  latestCreatedRevision: latest,
  trafficStatuses: [{ revision: previous, percent: 100 }],
}
const ready: Revision = {
  name: previous,
  conditions: [{ type: "Ready", status: "CONDITION_STATUS_TRUE" }],
  container: { env: [{ name: "TOKEN", hasSecret: true }] },
}

test("desired traffic defaults to following latest, independent of observed revisions", () => {
  const follow = { latestRevision: true, percent: 100 }
  assert.deepEqual(desiredTraffic(service), [follow])
  assert.deepEqual(desiredTraffic({ ...service, traffic: [] }), [follow])
  const traffic = [follow, { revision: previous, tag: "preview" }]
  assert.deepEqual(desiredTraffic({ ...service, traffic }), [
    follow,
    { revision: previous, tag: "preview", percent: 0 },
  ])
})

test("actual traffic sums by revision and keeps every assigned preview, including 0%", () => {
  const blue = { revision: previous, percent: 30, tag: "blue", uri: "https://blue--api-abcdefghij.run.example.com" }
  const green = { revision: previous, tag: "green", uri: "https://green--api-abcdefghij.run.example.com" }
  const observed = trafficByRevision({
    traffic: [{ latestRevision: true, percent: 100 }],
    trafficStatuses: [
      { revision: previous, percent: 20 }, blue, green,
      { latestRevision: true, revision: latest, percent: 50 },
    ],
  })
  assert.deepEqual(observed.get(previous), { percent: 50, tags: [blue, green] })
  assert.deepEqual(observed.get(latest), { percent: 50, tags: [] })
  assert.equal(trafficByRevision({}).size, 0)
})

test("revision options retain unloaded targets and deduplicate loaded pages within the service", () => {
  const foreign = RevisionName.format({ ...parent, project: "other", revision: "api-00003" })
  const configured = { ...service, traffic: [{ revision: previous, percent: 100 }] }
  const firstPage = { revisions: [{ name: latest }, { name: foreign }] }
  const options = revisionOptions(configured, [firstPage])
  assert.deepEqual([...options.keys()], [latest, previous])
  assert.equal(options.get(previous), undefined)
  const loaded = revisionOptions(configured, [firstPage, { revisions: [{ name: previous }] }])
  assert.deepEqual([...loaded.keys()], [latest, previous])
  assert.equal(loaded.get(previous)?.name, previous)
})

test("a change submits only the desired traffic and opening etag, while equal targets are a no-op", () => {
  const snapshot: Service = { ...service, template: { container: { image: "image" } } }
  const follow = { latestRevision: true, percent: 100 }
  assert.equal(planTraffic(snapshot, [follow]).request, undefined)
  const tagged = [{ ...follow, tag: "1" }]
  assert.deepEqual(planTraffic(snapshot, tagged).request?.service?.traffic, tagged)
  const split = [
    { latestRevision: true, percent: 80 },
    { revision: previous, percent: 20, tag: "blue" },
    { revision: latest, percent: 0, tag: "1-2345678901234" },
  ]
  const plan = planTraffic(snapshot, split)
  assert.deepEqual(plan.request, {
    service: { name: service.name, etag: "original", traffic: split },
    updateMask: "traffic",
  })
  assert.equal(planTraffic({ ...snapshot, traffic: split }, [
    split[2], { ...split[0], tag: "" }, split[1],
  ]).request, undefined)
})

test("rollback pins a ready historical revision and keeps tagged targets as previews", () => {
  const snapshot: Service = {
    ...service,
    traffic: [
      { latestRevision: true, tag: "next", percent: 40 },
      { revision: previous, tag: "stable", percent: 30 },
      { revision: latest, percent: 30 },
    ],
  }
  const targets = rollbackTraffic(snapshot, ready)
  assert.ok(targets)
  assert.deepEqual(planTraffic(snapshot, targets).request, {
    updateMask: "traffic",
    service: {
      name: service.name,
      etag: "original",
      traffic: [
        { revision: previous, percent: 100 },
        { latestRevision: true, tag: "next", percent: 0 },
        { revision: previous, tag: "stable", percent: 0 },
      ],
    },
  })
  assert.equal(snapshot.traffic?.[0].percent, 40)
  const unavailable: Revision[] = [
    { ...ready, name: latest },
    { ...ready, name: RevisionName.format({ ...parent, location: "west", revision: "api-00001" }) },
    { ...ready, reconciling: true },
    { name: previous },
    { name: previous, conditions: [{ type: "Active", status: "CONDITION_STATUS_TRUE" }] },
    { name: previous, conditions: [{ type: "Ready", status: "CONDITION_STATUS_FALSE" }] },
    { name: previous, conditions: [{ type: "Ready", status: "CONDITION_STATUS_UNKNOWN" }] },
  ]
  for (const revision of unavailable) assert.equal(rollbackTraffic(snapshot, revision), undefined)
})

for (const env of [undefined, [{ name: "TOKEN", value: "plain" }]]) {
  const change = env ? "converts the secret to a plain variable" : "removes the last secret"
  const current: Service = { ...service, template: { container: { image: "api:2", env } } }
  const preview = { revision: ready.name, percent: 0, tag: "preview" }

  test(`a historical revision supports a 50/50 split and a 0% Tag when the latest template ${change}`, () => {
    for (const traffic of [
      [{ latestRevision: true, percent: 50 }, { revision: ready.name, percent: 50 }],
      [{ latestRevision: true, percent: 100 }, preview],
    ]) {
      assert.deepEqual(planTraffic(current, traffic), {
        total: 100,
        request: { service: { name: service.name, etag: "original", traffic }, updateMask: "traffic" },
      })
    }
  })

  test(`rollback only changes traffic when the latest template ${change}`, () => {
    const snapshot = { ...current, traffic: [{ latestRevision: true, percent: 100 }, preview] }
    const targets = rollbackTraffic(snapshot, ready)
    assert.ok(targets)
    assert.deepEqual(planTraffic(snapshot, targets).request, {
      service: { name: service.name, etag: "original", traffic: [{ revision: previous, percent: 100 }, preview] },
      updateMask: "traffic",
    })
  })
}

test("invalid traffic identifies the first field to fix and produces no write", () => {
  const fixed = { revision: previous, percent: 100 }
  const cases: [TrafficTarget[], string, number][] = [
    [[{ percent: 100 }], "revision", 0],
    [[{ ...fixed, latestRevision: true }], "revision", 0],
    [[{ ...fixed, latestRevision: false }], "revision", 0],
    [[{ percent: 100, latestRevision: false }], "revision", 0],
    [[{ ...fixed, revision: "api-00001" }], "revision", 0],
    [[{ ...fixed, percent: 90 }], "percent", 0],
    [[{ ...fixed, percent: 99.5 }, { revision: latest, percent: 0.5 }], "percent", 0],
    [[{ ...fixed, percent: 101 }, { revision: latest, percent: -1 }], "percent", 0],
    [[{ ...fixed, percent: -1 }, { revision: latest, percent: 101 }], "percent", 0],
    [[fixed, { revision: latest, percent: NaN }], "percent", 1],
    [[{ ...fixed, tag: "preview" }, { revision: latest, percent: 0, tag: "preview" }], "tag", 1],
  ]
  for (const tag of ["-x", "x-", "Blue", "abc_def", "a--b", "a---b", "a b", "1234567890123456"]) {
    cases.push([[{ ...fixed, tag }], "tag", 0])
  }
  for (const parts of [
    { project: "another" }, { location: "west" }, { service: "worker" },
    { revision: "-" }, { revision: "worker-00001" },
  ]) {
    const revision = RevisionName.format({ ...parent, revision: "api-00001", ...parts })
    cases.push([[{ ...fixed, revision }], "revision", 0])
  }
  for (const [targets, field, index] of cases) {
    const plan = planTraffic(service, targets)
    assert.equal(plan.request, undefined)
    assert.equal(plan.issue?.field, field)
    assert.equal(plan.issue?.index, index)
  }
  assert.equal(planTraffic({ ...service, etag: "" }, [fixed]).request, undefined)
  const wildcard = ServiceName.format({ ...parent, location: "-" })
  assert.equal(planTraffic({ name: wildcard, etag: "original" }, [
    { latestRevision: true, percent: 100, tag: "blue" },
  ]).request, undefined)
})
