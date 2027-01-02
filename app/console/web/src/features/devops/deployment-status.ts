import type {
  Deployment,
  DeploymentHealthState,
  DeploymentSyncState,
} from "@plateau/api/plateau/devops/v1"

import { toRepoWebUrl } from "./model.ts"

export type DeploymentBadgeTone =
  | "success"
  | "warning"
  | "danger"
  | "info"
  | "neutral"

export interface DeploymentStatusBadgeModel {
  tone: DeploymentBadgeTone
  label: string
  secondary?: string
}

export function resolveDeploymentStatusBadge(input: {
  syncState?: DeploymentSyncState
  healthState?: DeploymentHealthState
  clusterUnreachable?: boolean
  kind?: string
}): DeploymentStatusBadgeModel {
  const { syncState, healthState, clusterUnreachable, kind } = input

  if (clusterUnreachable) {
    return { tone: "neutral", label: "集群不可达" }
  }
  if (syncState === "DEPLOYMENT_SYNC_STATE_SYNC_FAILED") {
    return { tone: "danger", label: "同步失败" }
  }
  if (healthState === "DEPLOYMENT_HEALTH_STATE_DEGRADED") {
    return {
      tone: "danger",
      label: "异常",
      secondary:
        syncState === "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC"
          ? "待同步"
          : undefined,
    }
  }
  if (healthState === "DEPLOYMENT_HEALTH_STATE_PROGRESSING") {
    return { tone: "info", label: "进展中" }
  }
  if (
    syncState === "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC" &&
    (!healthState ||
      healthState === "DEPLOYMENT_HEALTH_STATE_UNSPECIFIED" ||
      healthState === "DEPLOYMENT_HEALTH_STATE_MISSING")
  ) {
    return { tone: "warning", label: "待部署" }
  }
  if (syncState === "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC") {
    return { tone: "warning", label: "待同步" }
  }
  if (healthState === "DEPLOYMENT_HEALTH_STATE_MISSING") {
    return { tone: "warning", label: "缺失" }
  }
  if (healthState === "DEPLOYMENT_HEALTH_STATE_SUSPENDED") {
    return { tone: "neutral", label: "已挂起" }
  }
  if (
    (kind === "ConfigMap" || kind === "Secret") &&
    syncState === "DEPLOYMENT_SYNC_STATE_SYNCED"
  ) {
    return { tone: "success", label: "已同步" }
  }
  if (
    syncState === "DEPLOYMENT_SYNC_STATE_SYNCED" ||
    healthState === "DEPLOYMENT_HEALTH_STATE_HEALTHY"
  ) {
    return { tone: "success", label: "健康" }
  }
  return { tone: "neutral", label: "未知" }
}

export function isDeploymentTransient(dep?: Deployment): boolean {
  if (!dep) return false
  return (
    dep.healthState === "DEPLOYMENT_HEALTH_STATE_PROGRESSING" ||
    dep.syncState === "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC" ||
    dep.syncState === "DEPLOYMENT_SYNC_STATE_UNKNOWN"
  )
}

export function summarizeEnvDeploymentIssues(
  deployments: readonly Deployment[]
): DeploymentStatusBadgeModel | undefined {
  if (deployments.length === 0) return undefined

  let syncFailed = 0
  let degraded = 0
  let unreachable = 0
  let progressing = 0

  for (const dep of deployments) {
    if (dep.clusterUnreachable) {
      unreachable++
    } else if (dep.syncState === "DEPLOYMENT_SYNC_STATE_SYNC_FAILED") {
      syncFailed++
    } else if (dep.healthState === "DEPLOYMENT_HEALTH_STATE_DEGRADED") {
      degraded++
    } else if (dep.healthState === "DEPLOYMENT_HEALTH_STATE_PROGRESSING") {
      progressing++
    }
  }

  if (syncFailed > 0) {
    return { tone: "danger", label: `${syncFailed} 项同步失败` }
  }
  if (degraded > 0) {
    return { tone: "danger", label: `${degraded} 项异常` }
  }
  if (unreachable > 0) {
    return { tone: "neutral", label: "集群不可达" }
  }
  if (progressing > 0) {
    return { tone: "info", label: `${progressing} 项进展中` }
  }
  return undefined
}

export interface ArtifactSummaryDisplay {
  primaryFull: string
  primaryShort: string
  extraCount: number
  all: string[]
}

export function formatShortImageRef(image: string): string {
  const trimmed = image.trim()
  if (!trimmed) return "—"
  const atIndex = trimmed.indexOf("@sha256:")
  if (atIndex >= 0) {
    const repoPart = trimmed.slice(0, atIndex)
    const name = repoPart.slice(repoPart.lastIndexOf("/") + 1) || repoPart
    const shortHash = trimmed.slice(atIndex + "@sha256:".length, atIndex + "@sha256:".length + 7)
    return `${name}@sha256:${shortHash}`
  }
  const slash = trimmed.lastIndexOf("/")
  return slash >= 0 && slash + 1 < trimmed.length ? trimmed.slice(slash + 1) : trimmed
}

export function formatArtifactDisplay(
  artifacts?: readonly string[]
): ArtifactSummaryDisplay | undefined {
  const unique: string[] = []
  for (const raw of artifacts ?? []) {
    const trimmed = raw.trim()
    if (trimmed && !unique.includes(trimmed)) {
      unique.push(trimmed)
    }
  }
  if (unique.length === 0) return undefined
  return {
    primaryFull: unique[0],
    primaryShort: formatShortImageRef(unique[0]),
    extraCount: Math.max(0, unique.length - 1),
    all: unique,
  }
}

export function buildCommitWebUrl(
  repoUrl?: string,
  revision?: string
): string | undefined {
  const base = toRepoWebUrl(repoUrl)
  const sha = revision?.trim() ?? ""
  if (!base || !/^[0-9a-f]{7,40}$/i.test(sha)) return undefined
  if (base.toLowerCase().includes("gitlab")) {
    return `${base}/-/commit/${sha}`
  }
  return `${base}/commit/${sha}`
}

export function buildStandardManifestSnippet(input: {
  applicationId?: string
  artifactRepo?: string
}): string {
  const rawId = input.applicationId?.trim() || "hello-app"
  const appName = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/.test(rawId)
    ? rawId
    : "hello-app"
  const cleanRepo = input.artifactRepo?.trim().replace(/\/+$/g, "")
  const image = cleanRepo ? `${cleanRepo}:latest` : "nginx:1.27-alpine"

  return `apiVersion: apps/v1
kind: Deployment
metadata:
  name: ${appName}
  labels:
    app.kubernetes.io/name: ${appName}
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: ${appName}
  template:
    metadata:
      labels:
        app.kubernetes.io/name: ${appName}
    spec:
      imagePullSecrets:
        - name: plateau-registry
      containers:
        - name: ${appName}
          image: ${image}
          ports:
            - name: http
              containerPort: 8080
          readinessProbe:
            httpGet:
              path: /healthz
              port: http
            initialDelaySeconds: 3
            periodSeconds: 10
---
apiVersion: v1
kind: Service
metadata:
  name: ${appName}
  labels:
    app.kubernetes.io/name: ${appName}
spec:
  selector:
    app.kubernetes.io/name: ${appName}
  ports:
    - name: http
      port: 80
      targetPort: http`
}
