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
    "/projects/$projectId/devops",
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

test("DevOps routes match most specific page and expose grouped CI/CD sections", () => {
  const base = "/projects/$projectId/devops"
  const repoPath = `${base}/repositories`
  const appDetail = `${base}/applications/$applicationId`

  const homeMatch = matchConsoleNavigation("project", base)
  assert.ok(homeMatch && "items" in homeMatch.entry)
  assert.equal(homeMatch.entry.label, "DevOps")
  assert.equal(homeMatch.page.label, "应用工作台")
  assert.equal(homeMatch.page.to, base)

  const sections = getModuleSections(homeMatch.entry)
  assert.deepEqual(sections.map((s) => s.label), [undefined, "持续集成 CI", "持续部署 CD"])

  const detailMatch = matchConsoleNavigation("project", appDetail)
  assert.equal(detailMatch?.page.label, "应用工作台")

  const repoMatch = matchConsoleNavigation("project", repoPath)
  assert.equal(repoMatch?.entry.label, "DevOps")
  assert.equal(repoMatch?.page.label, "仓库连接")
  assert.equal(repoMatch?.page.to, repoPath)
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
    "/projects/$projectId/devops",
    "/projects/$projectId/devops/repositories",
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
