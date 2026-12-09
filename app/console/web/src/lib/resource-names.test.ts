import assert from "node:assert/strict"
import test from "node:test"
import { buildUpdatePatch, ResourceNameError } from "@horonlee/plateau-utils/crud"
import {
  OrganizationName,
  OrganizationUpdateFields,
} from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import {
  ProjectName,
  ProjectUpdateFields,
} from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import {
  ServiceAccountName,
  ServiceAccountUpdateFields,
} from "@plateau/api/plateau/resourcemanager/v1/service_account.crud"

import {
  defaultPersonalOrgName,
  extractInitial,
  formatOrgRole,
  formatProjectRole,
  normalizeSafeAvatarUrl,
} from "./resource-names.ts"

test("generated resource name helpers round-trip and reject invalid segments", () => {
  assert.equal(
    OrganizationName.format({ organization: "org_01" }),
    "organizations/org_01"
  )
  assert.deepEqual(OrganizationName.tryParse("organizations/org_01"), {
    organization: "org_01",
  })
  assert.equal(OrganizationName.tryParse("organizations/org_01/extra"), null)
  assert.equal(OrganizationName.tryParse("organizations/{org}"), null)
  assert.equal(OrganizationName.tryParse(""), null)
  assert.throws(
    () => OrganizationName.format({ organization: "a/b" }),
    ResourceNameError
  )

  assert.equal(
    ProjectName.format({ project: "proj-alpha" }),
    "projects/proj-alpha"
  )
  assert.deepEqual(ProjectName.tryParse("projects/proj-alpha"), {
    project: "proj-alpha",
  })
  assert.equal(ProjectName.tryParse("organizations/org_01"), null)

  assert.equal(
    ServiceAccountName.format({
      project: "proj-alpha",
      service_account: "01938sa01",
    }),
    "projects/proj-alpha/serviceAccounts/01938sa01"
  )
})

test("buildUpdatePatch emits minimal masks and clearable field semantics", () => {
  const onlyDesc = buildUpdatePatch(
    OrganizationUpdateFields,
    { displayName: "Acme", description: "Old" },
    { displayName: "Acme", description: "Updated" },
    { clearableFields: ["description"] }
  )
  assert.equal(onlyDesc.hasChanges, true)
  assert.equal(onlyDesc.updateMask, "description")
  assert.deepEqual(onlyDesc.body, { description: "Updated" })

  const clearProjDesc = buildUpdatePatch(
    ProjectUpdateFields,
    { displayName: "App", description: "To clear" },
    { displayName: "App", description: "" },
    { clearableFields: ["description"] }
  )
  assert.equal(clearProjDesc.hasChanges, true)
  assert.equal(clearProjDesc.updateMask, "description")
  assert.deepEqual(clearProjDesc.body, {})

  const unchangedSa = buildUpdatePatch(
    ServiceAccountUpdateFields,
    { displayName: "Bot", description: "" },
    { displayName: "Bot", description: "" },
    { clearableFields: ["displayName", "description"] }
  )
  assert.equal(unchangedSa.hasChanges, false)
  assert.equal(unchangedSa.updateMask, "")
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
