import assert from "node:assert/strict"
import test from "node:test"
import type { Application, Env, PipelineTaskRun, RepoConn } from "@plateau/api/plateau/devops/v1"

import { parseAnsiSegments, stripAnsi } from "./ansi.ts"
import {
  applicationMode,
  applicationModeLabel,
  buildApplicationRegistryWebUrl,
  buildImagePullRef,
  buildRegistryTagWebUrl,
  computeDagColumns,
  deriveRepoConnId,
  extractEnvId,
  extractImageRepo,
  filterApplications,
  filterEnvs,
  filterRepoConns,
  formatBytes,
  formatDurationMs,
  formatShortDigest,
  formatShortSha,
  formatStepExitBadge,
  inspectRepoUrlInput,
  latestRunByApplication,
  normalizeStepParam,
  pipelineRunStateMeta,
  pipelineStepStateMeta,
  pipelineTaskStateMeta,
  repoWebhookOption,
  resolveCanonicalRunApplication,
  resolveSelectedTaskAndStep,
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
      targets: [{ env: "prod", connRef: "deploy-repo", path: "apps/landing" }],
    },
  }
  const full: Application = {
    name: "projects/p1/applications/api",
    source: { connRef: "main-repo", contextDir: "services/api" },
    delivery: {
      targets: [{ env: "dev", connRef: "deploy-repo", path: "apps/api/dev" }],
    },
  }

  assert.equal(applicationMode(ciOnly), "ci")
  assert.equal(applicationMode(cdOnly), "cd")
  assert.equal(applicationMode(full), "ci-cd")
  assert.equal(applicationModeLabel("ci-cd"), "CI / CD")
})

test("artifact helpers format digests, sizes, and immutable pull references", () => {
  const digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  assert.equal(formatShortDigest(digest), "sha256:0123456789ab")
  assert.equal(formatShortDigest(""), "—")
  assert.equal(formatBytes(0), "—")
  assert.equal(formatBytes("512"), "512 B")
  assert.equal(formatBytes(1536), "1.50 KB")
  assert.equal(formatBytes(15 * 1024 * 1024), "15.0 MB")
  assert.equal(formatBytes(250 * 1024 * 1024), "250 MB")
  assert.equal(
    extractImageRepo("registry.plateau.localhost:5000/p1/api:v1.0.0"),
    "registry.plateau.localhost:5000/p1/api"
  )
  assert.equal(
    buildImagePullRef("registry.plateau.localhost/p1/api:latest", { digest }),
    `registry.plateau.localhost/p1/api@${digest}`
  )
  assert.equal(
    buildImagePullRef("registry.plateau.localhost/p1/api", { tag: "v1.2.0" }),
    "registry.plateau.localhost/p1/api:v1.2.0"
  )
  assert.equal(
    buildRegistryTagWebUrl("https://registry.plateau.localhost/image/p1%2Fapi", "v1.2.0"),
    "https://registry.plateau.localhost/image/p1%2Fapi/tag/v1.2.0"
  )
  assert.equal(buildRegistryTagWebUrl("https://registry.plateau.localhost/image/p1%2Fapi", ""), undefined)
  assert.equal(
    buildApplicationRegistryWebUrl(
      "https://registry.plateau.localhost",
      "registry.plateau.localhost/p1/hello-app"
    ),
    "https://registry.plateau.localhost/image/p1%2Fhello-app"
  )
  assert.equal(
    buildApplicationRegistryWebUrl("https://registry.plateau.localhost", "ghcr.io/acme/hello-app"),
    undefined
  )
})

test("only source connections opt into Webhooks by default; an explicit choice wins while available", () => {
  for (const purpose of ["general", "delivery"] as const) {
    assert.equal(repoWebhookOption(purpose, true), false)
    assert.equal(repoWebhookOption(purpose, true, true), true)
    assert.equal(repoWebhookOption(purpose, false, true), undefined)
  }
  assert.equal(repoWebhookOption("source", false), undefined)
  assert.equal(repoWebhookOption("source", true), true)
  assert.equal(repoWebhookOption("source", true, false), false)
  assert.equal(repoWebhookOption("edit", true, true), undefined)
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
      delivery: { targets: [{ env: "prod", connRef: "deploy-repo", path: "k8s" }] },
    },
  ]
  assert.equal(filterApplications(apps, "", "ci").length, 1)
  assert.equal(filterApplications(apps, "prod", "all").length, 1)

  const envs: Env[] = [
    {
      name: "projects/p1/envs/dev",
      displayName: "开发环境",
      location: "local",
      targetNamespace: "pdod-aaaaaaaaaaaaaaaa-dev",
    },
    {
      name: "projects/p1/envs/prod",
      displayName: "生产环境",
      location: "cn-east",
      targetNamespace: "pdod-aaaaaaaaaaaaaaaa-prod",
    },
  ]
  const locLabels = new Map([
    ["local", "本地集群"],
    ["cn-east", "华东集群"],
  ])
  assert.equal(extractEnvId(envs[0].name), "dev")
  assert.equal(extractEnvId(""), "")
  assert.equal(filterEnvs(envs, "开发", locLabels).length, 1)
  assert.equal(filterEnvs(envs, "华东", locLabels).length, 1)
  assert.deepEqual(filterEnvs(envs, "pdod-aaaaaaaaaaaaaaaa-prod", locLabels), [envs[1]])
  assert.equal(filterEnvs(envs, "", locLabels).length, 2)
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
  assert.equal(formatDurationMs(400), "<1s")
  assert.equal(formatDurationMs(0), "—")
  assert.equal(formatDurationMs(0, true), "<1s")

  const latest = latestRunByApplication([
    { uid: "r2", applicationId: "api", matchedApplicationIds: ["api"], state: "PIPELINE_RUN_STATE_SUCCEEDED" },
    { uid: "r1", applicationId: "api", matchedApplicationIds: ["api"], state: "PIPELINE_RUN_STATE_FAILED" },
  ])
  assert.equal(latest.get("api")?.uid, "r2")
})

test("computeDagColumns layers parallel tasks by runAfter and isolates finally tasks", () => {
  const tasks: PipelineTaskRun[] = [
    { taskName: "fetch", state: "PIPELINE_TASK_STATE_SUCCEEDED" },
    { taskName: "lint", runAfter: ["fetch"], state: "PIPELINE_TASK_STATE_SUCCEEDED" },
    { taskName: "test", runAfter: ["fetch"], state: "PIPELINE_TASK_STATE_FAILED" },
    { taskName: "build", runAfter: ["lint", "test"], state: "PIPELINE_TASK_STATE_SKIPPED" },
    { taskName: "notify", isFinally: true, state: "PIPELINE_TASK_STATE_SUCCEEDED" },
  ]
  const layout = computeDagColumns(tasks)
  assert.deepEqual(
    layout.regularColumns.map((col) => col.map((t) => t.taskName)),
    [["fetch"], ["lint", "test"], ["build"]]
  )
  assert.deepEqual(layout.finallyTasks.map((t) => t.taskName), ["notify"])
  assert.deepEqual(layout.edges, [
    { from: "fetch", to: "lint" },
    { from: "fetch", to: "test" },
    { from: "lint", to: "build" },
    { from: "test", to: "build" },
  ])
})

test("resolveSelectedTaskAndStep matches taskRunName, strips step- prefix, and defaults to failed task/step", () => {
  const tasks: PipelineTaskRun[] = [
    {
      taskName: "fetch",
      taskRunName: "ci-abc-fetch",
      state: "PIPELINE_TASK_STATE_SUCCEEDED",
      steps: [{ stepName: "clone", state: "PIPELINE_STEP_STATE_SUCCEEDED", exitCode: 0 }],
    },
    {
      taskName: "build",
      taskRunName: "ci-abc-build",
      state: "PIPELINE_TASK_STATE_FAILED",
      steps: [
        { stepName: "prepare", state: "PIPELINE_STEP_STATE_SUCCEEDED", exitCode: 0 },
        { stepName: "compile", state: "PIPELINE_STEP_STATE_FAILED", exitCode: 137, terminationReason: "OOMKilled" },
      ],
    },
  ]

  // Default focus picks the first failed task and its failed step.
  const auto = resolveSelectedTaskAndStep(tasks)
  assert.equal(auto.normalizedTaskName, "build")
  assert.deepEqual(auto.defaultExpandedSteps, ["compile"])
  assert.equal(formatStepExitBadge(tasks[1].steps![1]), "内存超限 · 退出码 137")

  // PaC deep-link ?task=<taskRunName>&step=step-clone resolves cleanly.
  const deep = resolveSelectedTaskAndStep(tasks, "ci-abc-fetch", "step-clone")
  assert.equal(deep.normalizedTaskName, "fetch")
  assert.deepEqual(deep.defaultExpandedSteps, ["clone"])
  assert.equal(normalizeStepParam("step-build-and-push"), "build-and-push")

  assert.equal(pipelineTaskStateMeta("PIPELINE_TASK_STATE_SKIPPED").label, "已跳过")
  assert.equal(pipelineStepStateMeta("PIPELINE_STEP_STATE_FAILED").tone, "danger")
})

test("resolveCanonicalRunApplication returns unique app only when unambiguous", () => {
  assert.equal(
    resolveCanonicalRunApplication({ uid: "1", matchedApplicationIds: ["api"] }),
    "api"
  )
  assert.equal(
    resolveCanonicalRunApplication({ uid: "2", matchedApplicationIds: ["api", "worker"] }),
    undefined
  )
  assert.equal(
    resolveCanonicalRunApplication({ uid: "3", applicationId: "web" }),
    "web"
  )
  assert.equal(resolveCanonicalRunApplication({ uid: "4" }), undefined)
})

test("parseAnsiSegments and stripAnsi map colors to theme tokens without raw escapes", () => {
  const raw = "\u001b[1;32mPASS\u001b[0m \u001b[31mFAIL\u001b[0m plain"
  assert.equal(stripAnsi(raw), "PASS FAIL plain")
  const segments = parseAnsiSegments(raw)
  assert.deepEqual(segments, [
    { text: "PASS", colorVar: "var(--color-dark-success)", bold: true, dim: false },
    { text: " ", colorVar: undefined, bold: false, dim: false },
    { text: "FAIL", colorVar: "var(--color-dark-danger)", bold: false, dim: false },
    { text: " plain", colorVar: undefined, bold: false, dim: false },
  ])
})
