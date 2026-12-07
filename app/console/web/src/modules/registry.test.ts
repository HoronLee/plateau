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
  assert.equal(projectGroups.length, 2)
  assert.equal(projectGroups[0]?.id, "project-overview")
  assert.equal(projectGroups[1]?.id, "project-iam")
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
