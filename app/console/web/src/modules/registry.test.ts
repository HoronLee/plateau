import assert from "node:assert/strict"
import test from "node:test"

import { getModulesForScope, isConsoleNavActive } from "./registry.ts"

test("getModulesForScope filters groups cleanly by organization vs project scope", () => {
  const orgGroups = getModulesForScope("organization")
  assert.equal(orgGroups.length, 1)
  assert.equal(orgGroups[0]?.id, "org-directory")
  assert.deepEqual(
    orgGroups[0]?.items.map((item) => item.buildHref("org_123")),
    [
      "/orgs/org_123/projects",
      "/orgs/org_123/members",
      "/orgs/org_123/settings",
    ]
  )

  const projectGroups = getModulesForScope("project")
  assert.deepEqual(projectGroups.map((group) => group.id), [
    "project-overview",
    "project-serverless",
    "project-iam",
  ])
  const serverless = projectGroups[1]
  assert.equal(serverless.title, "无服务器")
  const cloudRun = serverless.items[0]
  assert.equal(cloudRun.label, "Cloud Run")
  assert.equal(cloudRun.buildHref("demo"), "/projects/demo/cloudrun")
  assert.ok(isConsoleNavActive("/projects/demo/cloudrun/new", cloudRun.buildHref("demo"), cloudRun.exact))
})

test("isConsoleNavActive distinguishes exact overview route from prefix child routes", () => {
  assert.equal(
    isConsoleNavActive("/projects/demo", "/projects/demo", true),
    true
  )
  assert.equal(
    isConsoleNavActive("/projects/demo/", "/projects/demo", true),
    true
  )
  assert.equal(
    isConsoleNavActive("/projects/demo/iam", "/projects/demo", true),
    false
  )
  assert.equal(
    isConsoleNavActive("/projects/demo/iam", "/projects/demo/iam", false),
    true
  )
  assert.equal(
    isConsoleNavActive(
      "/projects/demo/service-accounts/keys",
      "/projects/demo/service-accounts",
      false
    ),
    true
  )
})
