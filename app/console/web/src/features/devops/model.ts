import type {
  Application,
  Condition,
  RepoConnection,
} from "@plateau/api/plateau/devops/v1"
import { ApplicationName } from "@plateau/api/plateau/devops/v1/application.crud"
import { RepoConnectionName } from "@plateau/api/plateau/devops/v1/repo_connection.crud"

import type { SemanticStatusTone } from "@/components/brand/console-brand-mark"

export const devopsResourceIdPattern = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/

export type ApplicationMode = "ci-cd" | "ci" | "cd" | "unconfigured"

export interface ResourceHealthSummary {
  tone: SemanticStatusTone
  label: string
  detail?: string
}

export function extractRepoConnectionId(name?: string): string {
  if (!name) return ""
  return RepoConnectionName.tryParse(name)?.repo_connection ?? name
}

export function extractApplicationId(name?: string): string {
  if (!name) return ""
  return ApplicationName.tryParse(name)?.application ?? name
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
  const hasCI = Boolean(app?.source?.connectionRef)
  const hasCD = Boolean(app?.delivery?.targets && app.delivery.targets.length > 0)
  if (hasCI && hasCD) return "ci-cd"
  if (hasCI) return "ci"
  if (hasCD) return "cd"
  return "unconfigured"
}

export function applicationModeLabel(mode: ApplicationMode): string {
  switch (mode) {
    case "ci-cd":
      return "CI + CD"
    case "ci":
      return "仅 CI"
    case "cd":
      return "仅 CD"
    default:
      return "未配置"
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

export function deriveRepoConnectionId(raw: string): string {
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

export function filterRepoConnections(
  items: readonly RepoConnection[],
  keyword: string
): RepoConnection[] {
  const term = keyword.trim().toLowerCase()
  if (!term) return [...items]
  return items.filter((item) => {
    const id = extractRepoConnectionId(item.name)
    return [id, item.displayName, item.repoUrl, item.provider].some((field) =>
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
      app.source?.connectionRef,
      app.source?.contextDir,
      app.artifact?.repository,
      ...(app.delivery?.targets ?? []).flatMap((target) => [
        target.environment,
        target.connectionRef,
        target.path,
      ]),
    ]
    return fields.some((field) => field?.toLowerCase().includes(term))
  })
}
