import assert from "node:assert/strict"
import test from "node:test"
import type { Application, RepoConnection } from "@plateau/api/plateau/devops/v1"

import {
  applicationMode,
  applicationModeLabel,
  deriveRepoConnectionId,
  filterApplications,
  filterRepoConnections,
  inspectRepoUrlInput,
  resourceHealthStatus,
  toRepoWebUrl,
} from "./model.ts"

test("applicationMode distinguishes CI-only, CD-only, and CI+CD apps", () => {
  const ciOnly: Application = {
    name: "projects/p1/applications/worker",
    source: { connectionRef: "main-repo" },
  }
  const cdOnly: Application = {
    name: "projects/p1/applications/landing",
    delivery: {
      targets: [{ environment: "prod", connectionRef: "deploy-repo", path: "apps/landing" }],
    },
  }
  const full: Application = {
    name: "projects/p1/applications/api",
    source: { connectionRef: "main-repo", contextDir: "services/api" },
    delivery: {
      targets: [{ environment: "dev", connectionRef: "deploy-repo", path: "apps/api/dev" }],
    },
  }

  assert.equal(applicationMode(ciOnly), "ci")
  assert.equal(applicationModeLabel("ci"), "仅 CI")
  assert.equal(applicationMode(cdOnly), "cd")
  assert.equal(applicationModeLabel("cd"), "仅 CD")
  assert.equal(applicationMode(full), "ci-cd")
  assert.equal(applicationModeLabel("ci-cd"), "CI + CD")
})

test("inspectRepoUrlInput recognizes Forgejo shorthand, HTTP URLs, and rejects SSH", () => {
  assert.equal(inspectRepoUrlInput("demo/sample-app").kind, "shorthand")
  assert.equal(inspectRepoUrlInput("https://github.com/org/repo.git").kind, "http")
  assert.equal(inspectRepoUrlInput("git@github.com:org/repo.git").kind, "ssh-unsupported")
  assert.equal(inspectRepoUrlInput("ssh://git@example.com/org/repo.git").kind, "ssh-unsupported")
  assert.equal(inspectRepoUrlInput("just-one-segment").kind, "invalid")
})

test("deriveRepoConnectionId converts owner and repo path segments into hyphenated IDs", () => {
  assert.equal(deriveRepoConnectionId("horonlee/hello-app"), "horonlee-hello-app")
  assert.equal(
    deriveRepoConnectionId("https://git.plateau.localhost/HoronLee/Hello_App.git"),
    "horonlee-hello-app"
  )
  assert.equal(
    deriveRepoConnectionId("https://gitlab.com/team/sub/deploy.manifests/"),
    "team-sub-deploy-manifests"
  )
  assert.equal(deriveRepoConnectionId("123org/app"), "repo-123org-app")
  assert.equal(deriveRepoConnectionId("git@github.com:org/repo.git"), "")
})

test("toRepoWebUrl returns clean http(s) repository web URLs and blocks non-http schemes", () => {
  assert.equal(
    toRepoWebUrl("https://git.plateau.localhost/HoronLee/hello-app.git"),
    "https://git.plateau.localhost/HoronLee/hello-app"
  )
  assert.equal(toRepoWebUrl("javascript:alert(1)"), undefined)
  assert.equal(toRepoWebUrl(""), undefined)
})

test("resourceHealthStatus surfaces reconciling, ready, and failed states", () => {
  assert.equal(resourceHealthStatus([], true).label, "同步中")
  assert.equal(
    resourceHealthStatus([{ type: "Ready", status: "CONDITION_STATUS_TRUE" }], false).tone,
    "success"
  )
  assert.equal(
    resourceHealthStatus(
      [{ type: "Ready", status: "CONDITION_STATUS_FALSE", reason: "DeletingBlockedInUse" }],
      false
    ).label,
    "存在引用阻塞"
  )
})

test("filters narrow repo connections and applications by keyword and mode", () => {
  const repos: RepoConnection[] = [
    {
      name: "projects/p1/repoConnections/main-repo",
      displayName: "主仓库",
      repoUrl: "https://git.plateau.localhost/demo/main",
      provider: "forgejo",
    },
    {
      name: "projects/p1/repoConnections/deploy-repo",
      repoUrl: "https://github.com/org/deploy",
      provider: "github",
    },
  ]
  assert.equal(filterRepoConnections(repos, "github").length, 1)
  assert.equal(filterRepoConnections(repos, "主仓库").length, 1)

  const apps: Application[] = [
    { name: "projects/p1/applications/a", source: { connectionRef: "main-repo" } },
    {
      name: "projects/p1/applications/b",
      delivery: { targets: [{ environment: "prod", connectionRef: "deploy-repo", path: "k8s" }] },
    },
  ]
  assert.equal(filterApplications(apps, "", "ci").length, 1)
  assert.equal(filterApplications(apps, "prod", "all").length, 1)
})
