import assert from "node:assert/strict"
import test from "node:test"

import {
  defaultPersonalOrgName,
  extractInitial,
  extractOrgId,
  extractProjectId,
  formatOrgRole,
  formatProjectRole,
  normalizeSafeAvatarUrl,
  orgResourceName,
  projectResourceName,
  serviceAccountResourceName,
} from "./resource-names.ts"

test("resource name builders and extractors round-trip cleanly", () => {
  assert.equal(orgResourceName("org_01"), "organizations/org_01")
  assert.equal(extractOrgId("organizations/org_01"), "org_01")
  assert.equal(extractOrgId("organizations/org_01/extra"), "")
  assert.equal(extractOrgId(""), "")
  assert.equal(extractOrgId(null), "")

  assert.equal(projectResourceName("proj-alpha"), "projects/proj-alpha")
  assert.equal(extractProjectId("projects/proj-alpha"), "proj-alpha")
  assert.equal(extractProjectId("organizations/org_01"), "")
  assert.equal(
    serviceAccountResourceName("proj-alpha", "ci-bot"),
    "projects/proj-alpha/serviceAccounts/ci-bot"
  )
})

test("normalizeSafeAvatarUrl allows https and loopback http while rejecting unsafe schemes", () => {
  assert.equal(
    normalizeSafeAvatarUrl("https://cdn.example.com/avatar.png"),
    "https://cdn.example.com/avatar.png"
  )
  assert.equal(
    normalizeSafeAvatarUrl("http://s3.plateau.localhost/avatars/u1.png"),
    "http://s3.plateau.localhost/avatars/u1.png"
  )
  assert.equal(
    normalizeSafeAvatarUrl("http://127.0.0.1:9000/a.png"),
    "http://127.0.0.1:9000/a.png"
  )
  assert.equal(normalizeSafeAvatarUrl("http://evil.example.com/a.png"), null)
  assert.equal(normalizeSafeAvatarUrl("javascript:alert(1)"), null)
  assert.equal(normalizeSafeAvatarUrl("data:image/svg+xml,<svg/>"), null)
  assert.equal(normalizeSafeAvatarUrl("   "), null)
  assert.equal(normalizeSafeAvatarUrl(undefined), null)
})

test("defaultPersonalOrgName and role formatters handle edge cases", () => {
  assert.equal(defaultPersonalOrgName("HoronLee"), "HoronLee's Organization")
  assert.equal(
    defaultPersonalOrgName("admin@plateau.local"),
    "admin's Organization"
  )
  assert.equal(defaultPersonalOrgName(""), "Personal Organization")
  assert.equal(extractInitial("plateau"), "P")
  assert.equal(extractInitial("", "U"), "U")

  assert.equal(formatOrgRole("ORGANIZATION_ROLE_OWNER"), "所有者")
  assert.equal(formatOrgRole("ORGANIZATION_ROLE_ADMIN"), "管理员")
  assert.equal(formatOrgRole("ORGANIZATION_ROLE_MEMBER"), "成员")
  assert.equal(formatProjectRole("PROJECT_ROLE_ADMIN"), "管理员")
  assert.equal(formatProjectRole("PROJECT_ROLE_EDITOR"), "编辑者")
  assert.equal(formatProjectRole("PROJECT_ROLE_VIEWER"), "查看者")
})
