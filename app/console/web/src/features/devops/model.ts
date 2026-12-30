import type {
  Application,
  Condition,
  Env,
  PipelineRun,
  PipelineRunState,
  PipelineStep,
  PipelineStepState,
  PipelineTaskRun,
  PipelineTaskState,
  RepoConn,
  RepoRefSummary,
} from "@plateau/api/plateau/devops/v1"
import { ApplicationName } from "@plateau/api/plateau/devops/v1/application.crud"
import { EnvName } from "@plateau/api/plateau/devops/v1/env.crud"
import { RepoConnName } from "@plateau/api/plateau/devops/v1/repo_conn.crud"

import type { SemanticStatusTone } from "@/components/brand/console-brand-mark"

export const devopsResourceIdPattern = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/

export type ApplicationMode = "ci-cd" | "ci" | "cd" | "unconfigured"

export interface ResourceHealthSummary {
  tone: SemanticStatusTone
  label: string
  detail?: string
}

export function extractRepoConnId(name?: string): string {
  if (!name) return ""
  return RepoConnName.tryParse(name)?.repo_conn ?? name
}

export function extractApplicationId(name?: string): string {
  if (!name) return ""
  return ApplicationName.tryParse(name)?.application ?? name
}

export function extractEnvId(name?: string): string {
  if (!name) return ""
  return EnvName.tryParse(name)?.env ?? name
}

export function toRepoWebUrl(repoUrl?: string): string | undefined {
  const trimmed = repoUrl?.trim()
  if (!trimmed) return undefined
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
      return undefined
    }
    parsed.pathname = parsed.pathname.replace(/\/+$/g, "").replace(/\.git$/i, "")
    return parsed.toString()
  } catch {
    return undefined
  }
}

export function applicationMode(app?: Application): ApplicationMode {
  const hasCI = Boolean(app?.source?.connRef)
  const hasCD = Boolean(app?.delivery?.targets && app.delivery.targets.length > 0)
  if (hasCI && hasCD) return "ci-cd"
  if (hasCI) return "ci"
  if (hasCD) return "cd"
  return "unconfigured"
}

export function applicationModeLabel(mode: ApplicationMode): string {
  switch (mode) {
    case "ci-cd":
      return "CI / CD"
    case "ci":
      return "仅构建"
    case "cd":
      return "仅部署"
    default:
      return "未配置"
  }
}

export type RepoConnPurpose = "general" | "source" | "delivery"

// An unavailable option must never submit a previously checked value.
export function repoWebhookOption(
  purpose: RepoConnPurpose | "edit",
  hasProviderAccess: boolean,
  choice?: boolean
): boolean | undefined {
  if (purpose === "edit" || !hasProviderAccess) return
  return choice ?? (purpose === "source")
}

export function tokenScopeHint(provider?: string): string | undefined {
  switch ((provider ?? "").toLowerCase()) {
    case "":
    case "__auto__":
    case "forgejo":
    case "gitea":
      return "需勾选 user 读取、repository 读写权限"
    case "github":
      return "需勾选 repo 权限"
    case "gitlab":
      return "需勾选 api 权限"
    default:
      return undefined
  }
}

export function providerDisplayLabel(provider?: string): string {
  switch ((provider ?? "").toLowerCase()) {
    case "forgejo":
      return "Forgejo"
    case "github":
      return "GitHub"
    case "gitlab":
      return "GitLab"
    case "gitea":
      return "Gitea"
    case "generic":
      return "通用 Git"
    default:
      return provider || "未指定"
  }
}

export function resourceHealthStatus(
  conditions?: readonly Condition[],
  reconciling?: boolean
): ResourceHealthSummary {
  if (reconciling) {
    return { tone: "warning", label: "同步中", detail: "正在同步配置" }
  }
  const ready = conditions?.find((cond) => cond.type === "Ready")
  if (!ready) {
    return { tone: "neutral", label: "待同步", detail: "等待同步" }
  }
  if (ready.status === "CONDITION_STATUS_TRUE") {
    return { tone: "success", label: "就绪", detail: ready.message }
  }
  if (ready.status === "CONDITION_STATUS_FALSE") {
    return {
      tone: "danger",
      label: ready.reason === "DeletingBlockedInUse" ? "存在引用阻塞" : "异常",
      detail: ready.message || ready.reason,
    }
  }
  return { tone: "neutral", label: "未知", detail: ready.message || ready.reason }
}

export function conditionStatusTone(status?: Condition["status"]): {
  tone: SemanticStatusTone
  label: string
} {
  switch (status) {
    case "CONDITION_STATUS_TRUE":
      return { tone: "success", label: "True" }
    case "CONDITION_STATUS_FALSE":
      return { tone: "danger", label: "False" }
    case "CONDITION_STATUS_UNKNOWN":
      return { tone: "warning", label: "Unknown" }
    default:
      return { tone: "neutral", label: "Unspecified" }
  }
}

export function inspectRepoUrlInput(raw: string): {
  kind: "empty" | "ssh-unsupported" | "shorthand" | "http" | "invalid"
  hint?: string
} {
  const trimmed = raw.trim()
  if (!trimmed) return { kind: "empty" }
  const lower = trimmed.toLowerCase()
  if (lower.startsWith("ssh://") || trimmed.startsWith("git@")) {
    return {
      kind: "ssh-unsupported",
      hint: "不支持 SSH 地址，请填写 HTTPS 地址或 owner/repo 简写。",
    }
  }
  if (lower.startsWith("https://") || lower.startsWith("http://")) {
    return { kind: "http" }
  }
  const clean = trimmed.replace(/^\/+|\/+$/g, "").replace(/\.git$/i, "")
  const parts = clean.split("/")
  if (
    !trimmed.includes("://") &&
    !trimmed.includes("@") &&
    parts.length === 2 &&
    parts[0] &&
    parts[1]
  ) {
    return {
      kind: "shorthand",
      hint: `将展开为平台仓库 ${parts[0]}/${parts[1]}`,
    }
  }
  return {
    kind: "invalid",
    hint: "请输入 HTTPS 仓库地址或平台内 owner/repo 简写。",
  }
}

export function deriveRepoConnId(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ""
  const lower = trimmed.toLowerCase()
  if (lower.startsWith("ssh://") || trimmed.startsWith("git@")) return ""

  let pathPart = ""
  if (lower.startsWith("https://") || lower.startsWith("http://")) {
    try {
      pathPart = new URL(trimmed).pathname
    } catch {
      return ""
    }
  } else if (!trimmed.includes("://") && !trimmed.includes("@")) {
    pathPart = trimmed
  } else {
    return ""
  }

  const clean = pathPart.replace(/^\/+|\/+$/g, "").replace(/\.git$/i, "")
  const segments = clean.split("/").filter(Boolean)
  if (segments.length < 2) return ""

  let slug = segments
    .join("-")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
  if (!slug) return ""
  if (/^[0-9]/.test(slug)) {
    slug = `repo-${slug}`
  }
  if (slug.length > 40) {
    slug = slug.slice(0, 40).replace(/-+$/g, "")
  }
  return devopsResourceIdPattern.test(slug) ? slug : ""
}

export function filterRepoConns(
  items: readonly RepoConn[],
  keyword: string
): RepoConn[] {
  const term = keyword.trim().toLowerCase()
  if (!term) return [...items]
  return items.filter((item) => {
    const id = extractRepoConnId(item.name)
    return [id, item.displayName, item.repoUrl, item.provider].some((field) =>
      field?.toLowerCase().includes(term)
    )
  })
}

export function filterEnvs(
  items: readonly Env[],
  keyword: string,
  locationLabels?: ReadonlyMap<string, string>
): Env[] {
  const term = keyword.trim().toLowerCase()
  if (!term) return [...items]
  return items.filter((item) => {
    const id = extractEnvId(item.name)
    const locLabel = item.location ? locationLabels?.get(item.location) : undefined
    return [id, item.displayName, item.location, locLabel, item.targetNamespace].some((field) =>
      field?.toLowerCase().includes(term)
    )
  })
}

export function filterApplications(
  items: readonly Application[],
  keyword: string,
  modeFilter: "all" | ApplicationMode
): Application[] {
  const term = keyword.trim().toLowerCase()
  return items.filter((app) => {
    if (modeFilter !== "all" && applicationMode(app) !== modeFilter) {
      return false
    }
    if (!term) return true
    const id = extractApplicationId(app.name)
    const fields = [
      id,
      app.displayName,
      app.source?.connRef,
      app.source?.contextDir,
      app.artifact?.repo,
      ...(app.delivery?.targets ?? []).flatMap((target) => [
        target.env,
        target.connRef,
        target.path,
      ]),
    ]
    return fields.some((field) => field?.toLowerCase().includes(term))
  })
}

export function summarizePipelineSources(refs: readonly RepoRefSummary[]) {
  const issues: { id: string; message: string }[] = []
  let missing = 0
  let canRetry = false
  for (const ref of refs) {
    const id = ref.repoConnId ?? ""
    switch (ref.tektonDirState) {
      case "TEKTON_DIRECTORY_STATE_MISSING":
        missing++
        break
      case "TEKTON_DIRECTORY_STATE_UNSUPPORTED_PROVIDER":
        issues.push({ id, message: "当前仓库不支持远程读取 .tekton/ 目录。" })
        break
      case "TEKTON_DIRECTORY_STATE_UNREACHABLE":
        issues.push({ id, message: ref.tektonDirMessage || "无法读取流水线定义。" })
        canRetry = true
        break
    }
  }
  return { issues, canRetry, allMissing: refs.length > 0 && missing === refs.length }
}

export function pipelineRunStateMeta(state?: PipelineRunState): {
  tone: SemanticStatusTone
  label: string
} {
  switch (state) {
    case "PIPELINE_RUN_STATE_QUEUED":
      return { tone: "neutral", label: "排队中" }
    case "PIPELINE_RUN_STATE_RUNNING":
      return { tone: "warning", label: "运行中" }
    case "PIPELINE_RUN_STATE_SUCCEEDED":
      return { tone: "success", label: "成功" }
    case "PIPELINE_RUN_STATE_FAILED":
      return { tone: "danger", label: "失败" }
    case "PIPELINE_RUN_STATE_CANCELLED":
      return { tone: "neutral", label: "已取消" }
    case "PIPELINE_RUN_STATE_TIMED_OUT":
      return { tone: "danger", label: "超时" }
    default:
      return { tone: "neutral", label: "未知" }
  }
}

export function formatShortSha(sha?: string): string {
  const trimmed = sha?.trim() ?? ""
  if (!trimmed) return "—"
  return trimmed.slice(0, 7)
}

export function formatShortDigest(digest?: string): string {
  const trimmed = digest?.trim() ?? ""
  if (!trimmed) return "—"
  return trimmed.length > 19 ? trimmed.slice(0, 19) : trimmed
}

export function formatBytes(bytes?: number | string): string {
  const value = typeof bytes === "string" ? Number(bytes) : bytes
  if (!value || !Number.isFinite(value) || value <= 0) return "—"
  const units = ["B", "KB", "MB", "GB", "TB"]
  let size = value
  let unitIndex = 0
  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024
    unitIndex++
  }
  const digits = unitIndex === 0 ? 0 : size >= 100 ? 0 : size >= 10 ? 1 : 2
  return `${size.toFixed(digits)} ${units[unitIndex]}`
}

export function extractImageRepo(imageUrl?: string): string {
  let s = imageUrl?.trim() ?? ""
  if (!s) return ""
  s = s.replace(/^https?:\/\//i, "").replace(/\/+$/g, "")
  const at = s.indexOf("@")
  if (at >= 0) s = s.slice(0, at)
  const lastSlash = s.lastIndexOf("/")
  const colon = s.lastIndexOf(":")
  if (colon > lastSlash) s = s.slice(0, colon)
  return s.replace(/\/+$/g, "")
}

export function buildImagePullRef(
  repo?: string,
  opts?: { digest?: string; tag?: string }
): string {
  const cleanRepo = extractImageRepo(repo)
  if (!cleanRepo) return ""
  const digest = opts?.digest?.trim()
  if (digest) return `${cleanRepo}@${digest}`
  const tag = opts?.tag?.trim()
  if (tag) return `${cleanRepo}:${tag}`
  return cleanRepo
}

export function buildRegistryTagWebUrl(
  registryRepoWebUrl?: string,
  tag?: string
): string | undefined {
  const base = toRepoWebUrl(registryRepoWebUrl)
  const cleanTag = tag?.trim() ?? ""
  if (!base || !cleanTag) return undefined
  return `${base}/tag/${encodeURIComponent(cleanTag)}`
}

export function buildApplicationRegistryWebUrl(
  registryUrl?: string,
  artifactRepo?: string
): string | undefined {
  const base = toRepoWebUrl(registryUrl)
  if (!base) return undefined
  const cleanRepo = extractImageRepo(artifactRepo)
  if (!cleanRepo) return base
  try {
    const parsed = new URL(base)
    const slash = cleanRepo.indexOf("/")
    if (slash <= 0) return base
    const repoHost = cleanRepo.slice(0, slash).toLowerCase()
    const repoPath = cleanRepo.slice(slash + 1).replace(/^\/+|\/+$/g, "")
    if (repoHost !== parsed.host.toLowerCase()) {
      return undefined
    }
    if (!repoPath) return base
    return `${parsed.origin}/image/${encodeURIComponent(repoPath)}`
  } catch {
    return undefined
  }
}

export function formatDurationMs(ms?: number | string, completed = false): string {
  const value = typeof ms === "string" ? Number(ms) : ms
  if (!value || !Number.isFinite(value) || value <= 0) {
    return completed ? "<1s" : "—"
  }
  if (value < 1000) return "<1s"
  const totalSeconds = Math.round(value / 1000)
  if (totalSeconds < 60) return `${totalSeconds}s`
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  if (minutes < 60) {
    return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`
  }
  const hours = Math.floor(minutes / 60)
  const remMinutes = minutes % 60
  return remMinutes > 0 ? `${hours}h ${remMinutes}m` : `${hours}h`
}

export function formatRelativeTimestamp(iso?: string): string {
  if (!iso) return "—"
  const ts = Date.parse(iso)
  if (Number.isNaN(ts)) return iso
  const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000))
  if (diffSec < 60) return "刚刚"
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  if (diffSec < 86400 * 7) return `${Math.floor(diffSec / 86400)} 天前`
  return new Date(ts).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  })
}

export function latestRunByApplication(runs: readonly PipelineRun[]): Map<string, PipelineRun> {
  const map = new Map<string, PipelineRun>()
  for (const run of runs) {
    const appIds =
      run.matchedApplicationIds && run.matchedApplicationIds.length > 0
        ? run.matchedApplicationIds
        : run.applicationId
          ? [run.applicationId]
          : []
    for (const appId of appIds) {
      if (appId && !map.has(appId)) {
        map.set(appId, run)
      }
    }
  }
  return map
}

export function isPipelineRunActive(state?: PipelineRunState): boolean {
  return (
    state === "PIPELINE_RUN_STATE_QUEUED" ||
    state === "PIPELINE_RUN_STATE_RUNNING"
  )
}

export function isPipelineTaskActive(state?: PipelineTaskState): boolean {
  return (
    state === "PIPELINE_TASK_STATE_QUEUED" ||
    state === "PIPELINE_TASK_STATE_RUNNING"
  )
}

export function pipelineTaskStateMeta(state?: PipelineTaskState): {
  tone: SemanticStatusTone
  label: string
} {
  switch (state) {
    case "PIPELINE_TASK_STATE_QUEUED":
      return { tone: "neutral", label: "排队中" }
    case "PIPELINE_TASK_STATE_RUNNING":
      return { tone: "warning", label: "运行中" }
    case "PIPELINE_TASK_STATE_SUCCEEDED":
      return { tone: "success", label: "成功" }
    case "PIPELINE_TASK_STATE_FAILED":
      return { tone: "danger", label: "失败" }
    case "PIPELINE_TASK_STATE_SKIPPED":
      return { tone: "neutral", label: "已跳过" }
    case "PIPELINE_TASK_STATE_CANCELLED":
      return { tone: "neutral", label: "已取消" }
    case "PIPELINE_TASK_STATE_TIMED_OUT":
      return { tone: "danger", label: "超时" }
    default:
      return { tone: "neutral", label: "未知" }
  }
}

export function pipelineStepStateMeta(state?: PipelineStepState): {
  tone: SemanticStatusTone
  label: string
} {
  switch (state) {
    case "PIPELINE_STEP_STATE_WAITING":
      return { tone: "neutral", label: "等待中" }
    case "PIPELINE_STEP_STATE_RUNNING":
      return { tone: "warning", label: "运行中" }
    case "PIPELINE_STEP_STATE_SUCCEEDED":
      return { tone: "success", label: "成功" }
    case "PIPELINE_STEP_STATE_FAILED":
      return { tone: "danger", label: "失败" }
    case "PIPELINE_STEP_STATE_SKIPPED":
      return { tone: "neutral", label: "已跳过" }
    default:
      return { tone: "neutral", label: "未知" }
  }
}

const FATAL_STEP_REASONS = new Set([
  "ErrImagePull",
  "ImagePullBackOff",
  "TaskRunImagePullFailed",
  "InvalidImageName",
  "CreateContainerConfigError",
  "CreateContainerError",
  "RunContainerError",
  "CrashLoopBackOff",
])

export function formatStepExitBadge(step: PipelineStep): string | undefined {
  if (step.terminationReason === "OOMKilled") {
    return step.exitCode !== undefined
      ? `内存超限 · 退出码 ${step.exitCode}`
      : "内存超限"
  }
  if (
    step.state === "PIPELINE_STEP_STATE_FAILED" &&
    step.exitCode !== undefined &&
    step.exitCode !== 0
  ) {
    return `退出码 ${step.exitCode}`
  }
  if (step.terminationReason && FATAL_STEP_REASONS.has(step.terminationReason)) {
    return step.terminationReason
  }
  return undefined
}

export function resolveCanonicalRunApplication(run?: PipelineRun): string | undefined {
  if (!run) return undefined
  const matched = (run.matchedApplicationIds ?? []).filter(Boolean)
  if (matched.length === 1) return matched[0]
  if (matched.length > 1) return undefined
  const primary = run.applicationId?.trim()
  return primary || undefined
}

export function normalizeStepParam(step?: string): string | undefined {
  const cleaned = step?.trim().replace(/^step-/, "") ?? ""
  return cleaned || undefined
}

export function resolveSelectedTaskAndStep(
  tasks: readonly PipelineTaskRun[],
  searchTask?: string,
  searchStep?: string
): {
  task?: PipelineTaskRun
  normalizedTaskName?: string
  defaultExpandedSteps: string[]
} {
  if (tasks.length === 0) {
    return { defaultExpandedSteps: [] }
  }

  const wantedTask = searchTask?.trim()
  const matchedBySearch = wantedTask
    ? tasks.find(
      (item) => item.taskName === wantedTask || item.taskRunName === wantedTask
    )
    : undefined

  const task =
    matchedBySearch ??
    tasks.find(
      (item) =>
        item.state === "PIPELINE_TASK_STATE_FAILED" ||
        item.state === "PIPELINE_TASK_STATE_TIMED_OUT"
    ) ??
    tasks.find((item) => item.state === "PIPELINE_TASK_STATE_RUNNING") ??
    tasks[0]

  const steps = task.steps ?? []
  const wantedStep = normalizeStepParam(searchStep)
  if (wantedStep && steps.some((step) => step.stepName === wantedStep)) {
    return {
      task,
      normalizedTaskName: task.taskName,
      defaultExpandedSteps: [wantedStep],
    }
  }

  const focused = steps
    .filter(
      (step) =>
        step.state === "PIPELINE_STEP_STATE_FAILED" ||
        step.state === "PIPELINE_STEP_STATE_RUNNING"
    )
    .map((step) => step.stepName ?? "")
    .filter(Boolean)

  if (focused.length > 0) {
    return {
      task,
      normalizedTaskName: task.taskName,
      defaultExpandedSteps: focused,
    }
  }

  const fallbackStep =
    [...steps]
      .reverse()
      .find((step) => step.state === "PIPELINE_STEP_STATE_SUCCEEDED")
      ?.stepName ?? steps[0]?.stepName

  return {
    task,
    normalizedTaskName: task.taskName,
    defaultExpandedSteps: fallbackStep ? [fallbackStep] : [],
  }
}

export interface DagEdge {
  from: string
  to: string
}

export interface DagLayout {
  regularColumns: PipelineTaskRun[][]
  finallyTasks: PipelineTaskRun[]
  edges: DagEdge[]
}

export function computeDagColumns(tasks: readonly PipelineTaskRun[]): DagLayout {
  const regularTasks: PipelineTaskRun[] = []
  const finallyTasks: PipelineTaskRun[] = []
  for (const task of tasks) {
    if (task.isFinally) finallyTasks.push(task)
    else regularTasks.push(task)
  }

  const byName = new Map<string, PipelineTaskRun>()
  for (const task of regularTasks) {
    if (task.taskName) byName.set(task.taskName, task)
  }

  const memo = new Map<string, number>()
  const visiting = new Set<string>()

  function depthOf(name: string): number {
    const cached = memo.get(name)
    if (cached !== undefined) return cached
    if (visiting.has(name)) return 0
    visiting.add(name)
    const node = byName.get(name)
    let depth = 0
    for (const dep of node?.runAfter ?? []) {
      if (byName.has(dep) && dep !== name) {
        depth = Math.max(depth, depthOf(dep) + 1)
      }
    }
    visiting.delete(name)
    memo.set(name, depth)
    return depth
  }

  const regularColumns: PipelineTaskRun[][] = []
  const edges: DagEdge[] = []

  for (const task of regularTasks) {
    const name = task.taskName ?? ""
    const col = name ? depthOf(name) : 0
    while (regularColumns.length <= col) {
      regularColumns.push([])
    }
    regularColumns[col].push(task)
    for (const dep of task.runAfter ?? []) {
      if (name && byName.has(dep) && dep !== name) {
        edges.push({ from: dep, to: name })
      }
    }
  }

  return { regularColumns, finallyTasks, edges }
}
