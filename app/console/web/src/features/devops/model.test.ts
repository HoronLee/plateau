import assert from "node:assert/strict"
import test from "node:test"
import type { Application, RepoConn } from "@plateau/api/plateau/devops/v1"

import {
  applicationMode,
  deriveRepoConnId,
  filterApplications,
  filterRepoConns,
  formatDurationMs,
  formatShortSha,
  inspectRepoUrlInput,
  latestRunByApplication,
  pipelineRunStateMeta,
  resourceHealthStatus,
  summarizePipelineSources,
  toRepoWebUrl,
  tokenScopeHint,
} from "./model.ts"

test("applicationMode distinguishes CI-only, CD-only, and CI+CD apps", () => {
  const ciOnly: Application = {
    name: "projects/p1/applications/worker",
    source: { connRef: "main-repo" },
  }
  const cdOnly: Application = {
    name: "projects/p1/applications/landing",
    delivery: {
      targets: [{ environment: "prod", connRef: "deploy-repo", path: "apps/landing" }],
    },
  }
  const full: Application = {
    name: "projects/p1/applications/api",
    source: { connRef: "main-repo", contextDir: "services/api" },
    delivery: {
      targets: [{ environment: "dev", connRef: "deploy-repo", path: "apps/api/dev" }],
    },
  }

  assert.equal(applicationMode(ciOnly), "ci")
  assert.equal(applicationMode(cdOnly), "cd")
  assert.equal(applicationMode(full), "ci-cd")
})

test("inspectRepoUrlInput recognizes Forgejo shorthand, HTTP URLs, and rejects SSH", () => {
  assert.equal(inspectRepoUrlInput("demo/sample-app").kind, "shorthand")
  assert.equal(inspectRepoUrlInput("https://github.com/org/repo.git").kind, "http")
  assert.equal(inspectRepoUrlInput("git@github.com:org/repo.git").kind, "ssh-unsupported")
  assert.equal(inspectRepoUrlInput("ssh://git@example.com/org/repo.git").kind, "ssh-unsupported")
  assert.equal(inspectRepoUrlInput("just-one-segment").kind, "invalid")
})

test("deriveRepoConnId converts owner and repo path segments into hyphenated IDs", () => {
  assert.equal(deriveRepoConnId("horonlee/hello-app"), "horonlee-hello-app")
  assert.equal(
    deriveRepoConnId("https://git.plateau.localhost/HoronLee/Hello_App.git"),
    "horonlee-hello-app"
  )
  assert.equal(
    deriveRepoConnId("https://gitlab.com/team/sub/deploy.manifests/"),
    "team-sub-deploy-manifests"
  )
  assert.equal(deriveRepoConnId("123org/app"), "repo-123org-app")
  assert.equal(deriveRepoConnId("git@github.com:org/repo.git"), "")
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
  const repoConns: RepoConn[] = [
    {
      name: "projects/p1/repoConns/main-repo",
      displayName: "主仓库",
      repoUrl: "https://git.plateau.localhost/demo/main",
      provider: "forgejo",
    },
    {
      name: "projects/p1/repoConns/deploy-repo",
      repoUrl: "https://github.com/org/deploy",
      provider: "github",
    },
  ]
  assert.equal(filterRepoConns(repoConns, "github").length, 1)
  assert.equal(filterRepoConns(repoConns, "主仓库").length, 1)

  const apps: Application[] = [
    { name: "projects/p1/applications/a", source: { connRef: "main-repo" } },
    {
      name: "projects/p1/applications/b",
      delivery: { targets: [{ environment: "prod", connRef: "deploy-repo", path: "k8s" }] },
    },
  ]
  assert.equal(filterApplications(apps, "", "ci").length, 1)
  assert.equal(filterApplications(apps, "prod", "all").length, 1)
})

test("tokenScopeHint lists required token scopes per provider", () => {
  assert.equal(tokenScopeHint("forgejo"), "需勾选 user 读取、repository 读写权限")
  assert.equal(tokenScopeHint("__auto__"), "需勾选 user 读取、repository 读写权限")
  assert.equal(tokenScopeHint("github"), "需勾选 repo 权限")
  assert.equal(tokenScopeHint("gitlab"), "需勾选 api 权限")
  assert.equal(tokenScopeHint("generic"), undefined)
})

test("unreadable sources don't suggest creating a pipeline or hide other repositories", () => {
  const missing = { repoConnId: "empty", tektonDirState: "TEKTON_DIRECTORY_STATE_MISSING" } as const
  const unreachable = {
    repoConnId: "api",
    tektonDirState: "TEKTON_DIRECTORY_STATE_UNREACHABLE",
    tektonDirMessage: "找不到分支、标签或提交「fix/api」，请检查引用。",
  } as const
  assert.equal(summarizePipelineSources([missing]).allMissing, true)
  assert.equal(summarizePipelineSources([]).allMissing, false)
  assert.equal(summarizePipelineSources([missing, unreachable]).allMissing, false)
  const single = summarizePipelineSources([unreachable])
  assert.equal(single.canRetry, true)
  assert.equal(single.issues[0].message, unreachable.tektonDirMessage)

  const unsupported = { repoConnId: "legacy", tektonDirState: "TEKTON_DIRECTORY_STATE_UNSUPPORTED_PROVIDER" } as const
  assert.equal(summarizePipelineSources([unsupported]).canRetry, false)
  const partial = summarizePipelineSources([
    { repoConnId: "web", tektonDirState: "TEKTON_DIRECTORY_STATE_PRESENT" },
    unreachable,
    unsupported,
  ])
  assert.deepEqual(partial.issues.map((issue) => issue.id), ["api", "legacy"])
  assert.match(partial.issues[1].message, /不支持/)
  assert.equal(partial.canRetry, true)
})

test("pipeline run formatting helpers handle states, durations, SHAs, and latest-by-app", () => {
  assert.deepEqual(pipelineRunStateMeta("PIPELINE_RUN_STATE_SUCCEEDED"), {
    tone: "success",
    label: "成功",
  })
  assert.deepEqual(pipelineRunStateMeta("PIPELINE_RUN_STATE_RUNNING"), {
    tone: "warning",
    label: "运行中",
  })
  assert.deepEqual(pipelineRunStateMeta("PIPELINE_RUN_STATE_FAILED"), {
    tone: "danger",
    label: "失败",
  })
  assert.equal(formatShortSha("abcdef1234567890"), "abcdef1")
  assert.equal(formatShortSha(""), "—")
  assert.equal(formatDurationMs(42_000), "42s")
  assert.equal(formatDurationMs(125_000), "2m 5s")
  assert.equal(formatDurationMs(3_660_000), "1h 1m")
  assert.equal(formatDurationMs(0), "—")

  const latest = latestRunByApplication([
    { uid: "r2", applicationId: "api", matchedApplicationIds: ["api"], state: "PIPELINE_RUN_STATE_SUCCEEDED" },
    { uid: "r1", applicationId: "api", matchedApplicationIds: ["api"], state: "PIPELINE_RUN_STATE_FAILED" },
  ])
  assert.equal(latest.get("api")?.uid, "r2")
})
