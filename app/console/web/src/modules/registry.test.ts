import assert from "node:assert/strict"
import test from "node:test"
import {
  Box,
  Boxes,
  Building2,
  Cloud,
  Layers,
  LayoutDashboard,
  ListChecks,
  ShieldCheck,
} from "lucide-react"

import {
  CONSOLE_MODULE_REGISTRY,
  PROJECT_QUICK_ACCESS,
  getApplicationSections,
  getApplicationTarget,
  getEntryTarget,
  getModuleSections,
  getNavigationCommands,
  isConsoleNavActive,
  matchConsoleNavigation,
} from "./registry.ts"

test("global navigation and quick access share module targets, categories, and icons", () => {
  const { organization, project } = CONSOLE_MODULE_REGISTRY
  assert.deepEqual(organization.map((entry) => entry.label), ["组织管理"])
  assert.equal(organization[0].icon, Building2)
  assert.equal(getEntryTarget(organization[0]), "/orgs/$orgId/projects")
  assert.deepEqual(project.map((entry) => entry.label), ["概览", "DevOps", "Cloud Run", "IAM 与管理"])
  assert.deepEqual(project.map((entry) => entry.icon), [LayoutDashboard, Layers, Cloud, ShieldCheck])
  assert.deepEqual(
    project.map((entry) => ("category" in entry ? entry.category : undefined)),
    [undefined, undefined, "计算", "管理"]
  )
  assert.deepEqual(PROJECT_QUICK_ACCESS, project.slice(1))
  assert.deepEqual(PROJECT_QUICK_ACCESS.map(getEntryTarget), [
    "/projects/$projectId/devops/applications",
    "/projects/$projectId/cloudrun",
    "/projects/$projectId/iam",
  ])
})

test("overview has no sidebar and only matches the project index", () => {
  for (const path of ["/projects/$projectId", "/projects/$projectId/"]) {
    const match = matchConsoleNavigation("project", path)
    assert.ok(match && !("items" in match.entry))
    assert.equal(match.page.label, "概览")
  }
  assert.equal(matchConsoleNavigation("project", "/projects/$projectId/cloudrunner"), undefined)
  assert.equal(matchConsoleNavigation("project", "/orgs/$orgId/settings"), undefined)
})

test("DevOps project navigation keeps creation and repository settings outside application scope", () => {
  const base = "/projects/$projectId/devops"
  const list = matchConsoleNavigation("project", `${base}/applications/`)
  assert.ok(list && "items" in list.entry)
  assert.equal(list.page, list.entry.items[0])
  assert.equal(matchConsoleNavigation("project", `${base}/applications/new`)?.page, list.page)
  const settings = matchConsoleNavigation("project", `${base}/settings/repositories`)
  const bottom = getModuleSections(list.entry).find((section) => section.bottom)
  assert.equal(bottom?.items[0], settings?.page)
  assert.equal(settings?.page.label, "设置")
  assert.equal(matchConsoleNavigation("project", `${base}/runs`)?.page.label, "流水线")
  assert.equal(matchConsoleNavigation("project", `${base}/runs/uid-123`)?.page.label, "流水线")
  assert.equal(matchConsoleNavigation("project", `${base}/artifacts`)?.page.label, "制品")
  assert.equal(matchConsoleNavigation("project", `${base}/environments`)?.page.label, "环境")
  assert.ok(list.entry.items.every((item) => "to" in item && !item.to.includes("$applicationId")))
})

test("switching applications keeps a supported page and falls back to overview otherwise", () => {
  const base = "/projects/$projectId/devops/applications/$applicationId"
  const source = { connRef: "repo" }
  const delivery = { targets: [{ env: "prod", connRef: "gitops", path: "api" }] }
  const full = { source, delivery }
  const sections = getApplicationSections(full)
  assert.deepEqual(sections.flatMap((s) => s.label ? [s.label] : []), ["持续集成", "持续部署"])
  for (const section of sections) {
    for (const page of section.items) {
      const match = matchConsoleNavigation("project", `${page.to}/`)
      assert.equal(match?.entry.label, "DevOps")
      assert.equal(match?.page, page)
      assert.equal(getApplicationTarget(page, full), page.to)
      for (const next of [{ source }, { delivery }]) {
        const available = getApplicationSections(next).some((s) => s.items.includes(page))
        assert.equal(getApplicationTarget(page, next), available ? page.to : `${base}/overview`)
      }
    }
  }
  assert.ok(!getApplicationSections({ delivery }).some((s) => s.id === "ci"))
  assert.ok(!getApplicationSections({ source }).some((s) => s.id === "cd"))
  const artifactOnly = getApplicationSections({ artifact: { repo: "registry.plateau.localhost/p/app" }, delivery })
  assert.deepEqual(
    artifactOnly.find((s) => s.id === "ci")?.items.map((item) => item.label),
    ["制品"]
  )
  assert.equal(matchConsoleNavigation("project", `${base}/pipelines`)?.page.label, "流水线")
  assert.equal(matchConsoleNavigation("project", `${base}/pipelines/uid-123`)?.page.label, "流水线")
  assert.equal(matchConsoleNavigation("project", `${base}/artifacts`)?.page.label, "制品")
  assert.equal(matchConsoleNavigation("project", `${base}/deployments`)?.page.label, "部署")
})

test("Cloud Run service routes select one page, with no destinations for upcoming workloads", () => {
  const base = "/projects/$projectId/cloudrun"
  const detail = `${base}/$locationId/services/$serviceId`
  const match = matchConsoleNavigation("project", base)
  assert.ok(match && "items" in match.entry)
  assert.equal(match.entry.label, "Cloud Run")
  assert.deepEqual(match.entry.items, [
    { label: "服务", icon: Box, to: base },
    { label: "作业", icon: ListChecks, disabledReason: "即将支持" },
    { label: "工作器池", icon: Boxes, disabledReason: "即将支持" },
  ])
  for (const path of [`${base}/`, `${base}/new`, detail, `${detail}/`, `${detail}/edit`, `${detail}/logs`]) {
    assert.equal(matchConsoleNavigation("project", path)?.page, match.entry.items[0])
  }
})

test("organization and IAM child pages select their own module without falling back to its default", () => {
  for (const [scope, path, group, label] of [
    ["organization", "/orgs/$orgId/projects", "组织管理", "项目"],
    ["organization", "/orgs/$orgId/members", "组织管理", "成员与权限"],
    ["organization", "/orgs/$orgId/settings", "组织管理", "组织设置"],
    ["project", "/projects/$projectId/iam", "IAM 与管理", "成员授权"],
    ["project", "/projects/$projectId/service-accounts", "IAM 与管理", "服务账号"],
    ["project", "/projects/$projectId/settings", "IAM 与管理", "项目设置"],
  ] as const) {
    const match = matchConsoleNavigation(scope, path)
    assert.equal(match?.entry.label, group)
    assert.equal(match?.page.label, label)
    assert.equal(match?.page.to, path)
  }
})

test("search includes each enabled target once, with module names and icons on default pages", () => {
  const commands = [...getNavigationCommands("project"), ...getNavigationCommands("organization")]
  assert.deepEqual(commands.map((item) => item.to), [
    "/projects/$projectId",
    "/projects/$projectId/devops/applications",
    "/projects/$projectId/devops/runs",
    "/projects/$projectId/devops/artifacts",
    "/projects/$projectId/devops/environments",
    "/projects/$projectId/devops/settings/repositories",
    "/projects/$projectId/cloudrun",
    "/projects/$projectId/iam",
    "/projects/$projectId/service-accounts",
    "/projects/$projectId/settings",
    "/orgs/$orgId/projects",
    "/orgs/$orgId/members",
    "/orgs/$orgId/settings",
  ])
  for (const entry of [...CONSOLE_MODULE_REGISTRY.project, ...CONSOLE_MODULE_REGISTRY.organization]) {
    const command = commands.find((item) => item.to === getEntryTarget(entry))
    assert.ok(command)
    assert.ok(command.label.includes(entry.label))
    assert.equal(command.icon, entry.icon)
    if ("items" in entry) assert.ok(command.label.includes(entry.items[0].label))
  }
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
