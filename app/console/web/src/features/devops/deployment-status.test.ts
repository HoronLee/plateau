import assert from "node:assert/strict"
import test from "node:test"

import {
  buildCommitWebUrl,
  buildStandardManifestSnippet,
  formatArtifactDisplay,
  resolveDeploymentStatusBadge,
  summarizeEnvDeploymentIssues,
} from "./deployment-status.ts"

void test("resolveDeploymentStatusBadge merges Synced + Healthy into 健康 and ConfigMap/Secret into 已同步", () => {
  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_SYNCED",
      healthState: "DEPLOYMENT_HEALTH_STATE_HEALTHY",
    }),
    { tone: "success", label: "健康" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_SYNCED",
      healthState: "DEPLOYMENT_HEALTH_STATE_UNSPECIFIED",
      kind: "ConfigMap",
    }),
    { tone: "success", label: "已同步" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_SYNCED",
      kind: "Secret",
    }),
    { tone: "success", label: "已同步" }
  )
})

void test("resolveDeploymentStatusBadge prioritizes 集群不可达 > 同步失败 > 异常 > 进展中 > 待部署 > 待同步", () => {
  assert.deepEqual(
    resolveDeploymentStatusBadge({
      clusterUnreachable: true,
      syncState: "DEPLOYMENT_SYNC_STATE_SYNC_FAILED",
      healthState: "DEPLOYMENT_HEALTH_STATE_DEGRADED",
    }),
    { tone: "neutral", label: "集群不可达" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_SYNC_FAILED",
      healthState: "DEPLOYMENT_HEALTH_STATE_HEALTHY",
    }),
    { tone: "danger", label: "同步失败" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC",
      healthState: "DEPLOYMENT_HEALTH_STATE_DEGRADED",
    }),
    { tone: "danger", label: "异常", secondary: "待同步" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_SYNCED",
      healthState: "DEPLOYMENT_HEALTH_STATE_PROGRESSING",
    }),
    { tone: "info", label: "进展中" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC",
      healthState: "DEPLOYMENT_HEALTH_STATE_MISSING",
    }),
    { tone: "warning", label: "待部署" }
  )

  assert.deepEqual(
    resolveDeploymentStatusBadge({
      syncState: "DEPLOYMENT_SYNC_STATE_OUT_OF_SYNC",
      healthState: "DEPLOYMENT_HEALTH_STATE_HEALTHY",
    }),
    { tone: "warning", label: "待同步" }
  )
})

void test("formatArtifactDisplay deduplicates images, shortens digest/tag refs, and reports +N overflow count", () => {
  const summary = formatArtifactDisplay([
    "registry.plateau.localhost/proj-1/hello-app@sha256:9f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c5b4a3210",
    "registry.plateau.localhost/proj-1/envoy:1.31",
    "registry.plateau.localhost/proj-1/envoy:1.31",
  ])
  assert.deepEqual(summary, {
    primaryFull:
      "registry.plateau.localhost/proj-1/hello-app@sha256:9f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c5b4a3210",
    primaryShort: "hello-app@sha256:9f8e7d6",
    extraCount: 1,
    all: [
      "registry.plateau.localhost/proj-1/hello-app@sha256:9f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c5b4a32109f8e7d6c5b4a3210",
      "registry.plateau.localhost/proj-1/envoy:1.31",
    ],
  })
})

void test("summarizeEnvDeploymentIssues, buildStandardManifestSnippet, and buildCommitWebUrl", () => {
  assert.deepEqual(
    summarizeEnvDeploymentIssues([
      {
        syncState: "DEPLOYMENT_SYNC_STATE_SYNCED",
        healthState: "DEPLOYMENT_HEALTH_STATE_HEALTHY",
      },
      {
        syncState: "DEPLOYMENT_SYNC_STATE_SYNC_FAILED",
        healthState: "DEPLOYMENT_HEALTH_STATE_DEGRADED",
      },
    ]),
    { tone: "danger", label: "1 项同步失败" }
  )

  const yaml = buildStandardManifestSnippet({
    applicationId: "order-api",
    artifactRepo: "registry.plateau.localhost/proj-1/order-api",
  })
  assert.ok(yaml.includes("kind: Deployment"))
  assert.ok(yaml.includes("kind: Service"))
  assert.ok(yaml.includes("name: plateau-registry"))
  assert.ok(yaml.includes("image: registry.plateau.localhost/proj-1/order-api:latest"))
  assert.ok(!yaml.includes("namespace:"))
  assert.ok(!yaml.includes(".run."))

  assert.equal(
    buildCommitWebUrl("https://git.plateau.localhost/demo/app.git", "9f8e7d6c5b4a"),
    "https://git.plateau.localhost/demo/app/commit/9f8e7d6c5b4a"
  )
  assert.equal(buildCommitWebUrl("https://git.plateau.localhost/demo/app", "HEAD"), undefined)
})
