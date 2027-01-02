# D6 部署详情与资源运行排障技术与页面设计

[D6 PRD](prd.md) · [分阶段实施计划](implement.md) · [DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [DevOps 总体设计](../DevOpsRoadMap/design.md) · [Kubernetes 规范](../../spec/plateau/infra/k8s.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 前端规范](../../spec/console/frontend.md)

> **交互原型参照**：页面布局、单一合成 `状态` 列、`制品` 与 `资源` 命名及右侧 `日志 / 事件 / 清单` 三合一抽屉已定稿于本地交互原型 **v7**（制品 ID：`khyr3mveq6nwu3vd3gndfq6dxq`，地址 `http://127.0.0.1:3425/a/khyr3mveq6nwu3vd3gndfq6dxq/`）。

## 1. 核心架构准则：平替 Argo CD Web UI，而非重造 Argo CD API

Console DevOps CD 的定位是**平替 Argo CD Web UI**，为用户提供与项目、应用、CI 和制品一体化的操作体验，**绝不是用 `client-go` 重新实现一套 Argo CD 后端引擎**。

1. **直接调用集群内 `argocd-server` 官方接口（零重复造轮子）**：
   - Argo CD 控制面已经在 Redis 与 `application-controller` 中维护了跨本地与外接集群的实时资源父子树（`ApplicationTree`）、内置 Lua 健康度评估、`Secret` 敏感键值脱敏、资源 `Events` 过滤以及跨集群 `Pod` 日志流代理；
   - `app/devops/service` 在自身入口完成 OpenFGA `project#can_view_devops` 鉴权，并只读核验管理集群 `pdo-*` 下的 `Application` / `Env` / `RepoConn` 归属后，**直接调用集群内 `http://argocd-server.argocd.svc.cluster.local`（`server.insecure: true`）的 `ApplicationService` 接口**；
   - `devops-service` **不再直连任何 CD 工作负载集群扫描工作负载资源**，也不向 `ClusterRole/plateau-devops-orchestrator` 申请 `deployments` / `replicasets` / `statefulsets` / `ingresses` / `httproutes` / `events` 等集群级 RBAC 权限。
2. **为何走同端口 `grpc-gateway` HTTP/JSON 而非 `go get github.com/argoproj/argo-cd/v3`**：
   - 核查上游 `github.com/argoproj/argo-cd/v3@v3.3.10` 的 `go.mod` 确认：上游未拆分独立的 `api` / `proto` Go 子模块，也未发布到 `buf.build` BSR，且其根 `go.mod` 强依赖本地相对路径 `replace github.com/argoproj/gitops-engine => ./gitops-engine` 与 30 条 `k8s.io/* => v0.34.0` 锁死规则，外部 Go 项目直接 `import` 会破坏单一根 `go.mod`（与 `controller` 采用 `unstructured` 同理）；
   - `argocd-server` 在同一端口内置了由 `ApplicationService` `.proto` 直接生成的 `grpc-gateway` REST 端点（`/api/v1/applications/...`，与 Argo CD 原生 React Web UI 调用的接口完全一致）。在 `app/devops/service/internal/data/argocd_client.go` 中直接复用 `servora/transport/client/http.Dialer`（普通查询走 `Dial` + `Invoke`，NDJSON 日志流走 `InvokeStream`）薄封装这 6 个调用点，零第三方依赖污染，且后续 **P1（`:sync` / `:refresh` / `:restart`）** 与 **P2（`managed-resources` 期望 vs 实时 YAML Diff）** 直接在同一客户端增量追加方法即可完成。
3. **Argo CD 原生 RBAC 直接对 Plateau `devops` 服务身份放权**：
   - 在 Identity `app/identity/service/configs/oidc.yaml` 中，为已有机密客户端 `client_id: devops`（`client_credentials`）的 `audiences` 增加 `argocd`；
   - 在 `deploy/k8s/devops/argocd.yaml` 的 `spec.rbac`（已启用 `scopes: "[groups, sub, email]"`）中直接配置：
     ```yaml
     policy: |
       g, devops, role:admin
     ```
   - `app/devops/service` 直接复用 `servora/transport/client/http.Dialer` 与既有 `security/oidc.NewServiceTokenMiddleware`（新增 `configs/oidc_client.yaml`）向 `argocd-server` 发起调用：
     - **无需任何静态 Argo CD 本地密码或手工签发 API Key**；
     - **普通租户用户**打开原生 Argo CD Web UI 时，`defaultPolicy: ""` 与各项目 `AppProject` 的 OIDC `groups` 隔离策略原样生效，互不可见。

```mermaid
flowchart LR
  Console["Console Web\n(环境详情 / 应用部署 / 部署详情)"] -->|"ListDeployments & GetDeployment\nInspectDeploymentResource & SSE :watchLogs"| DevOps["app/devops/service\n(:20060/:20061)"]
  DevOps -->|"OpenFGA can_view_devops"| OpenFGA["OpenFGA"]
  DevOps -->|"ns.DevOps.Get 只读核验\nApplication / Env / RepoConn"| MgmtPDO["管理集群 pdo-* 空间"]
  DevOps -->|"OIDC client_credentials JWT\n(aud=argocd, sub=devops -> role:admin)\n/api/v1/applications/*"| ArgoServer["argocd-server\n(ApplicationService API)"]
  ArgoServer -->|"Redis 缓存资源树 / Secret 脱敏清单\n跨集群 Events 与 Pod 日志代理"| TargetClusters["本地与外接工作负载集群\npdod-* 环境空间"]
```

### 面向平替 Argo CD Web UI 与多 CD 通道的分层演进路线

1. **同一 `Deployment` 聚合根的三步平替路线（零破坏演进）**：
   - **D6（当前，覆盖 ~90% 只读查看与排障）**：在 `DeploymentService`（`projects/{project}/applications/{application}/deployments/{deployment}`）落地 `ListDeployments`、`GetDeployment`、`InspectDeploymentResource`（调用 Argo CD `events` + `resource`）与 `WatchDeploymentLogs`（调用 Argo CD `pods/{podName}/logs`）；
   - **P1（覆盖 ~8% 日常手动动作）**：在同一资源路径增量挂载 `SyncDeployment`（`POST .../sync`）、`RefreshDeployment`（`GET ...?refresh=normal`）与 `RestartDeploymentWorkload`（`POST .../resource/actions/v2`），复用同一个 `argocd_client.go` 与 OpenFGA `can_manage_devops`；
   - **P2（覆盖最后 ~2% 未同步模板对比）**：在 `InspectDeploymentResourceResponse` 上通过 `GET .../managed-resources` 增量填充 `desired_manifest_yaml`，届时托管 SaaS 形态即可完全隐藏原生 `argocd.*` 界面。
2. **跨 CD 通道统一外壳与目标面板解耦**：
   - 列表摘要（环境、地域、交付方式、`状态`、`制品`、访问地址）、详情顶部元信息与底部 `同步记录` 构成所有 CD 方式共享的通用外壳；
   - 详情中部针对内置 K8s GitOps 渲染 `资源` 层级表与 `日志 / 事件 / 清单` 抽屉；后续接入主机 / 云资源或外部编排时仅需按交付方式扩展中部目标面板。

---

## 2. 公开 Protobuf API 契约设计（`proto/plateau/devops/v1/deployment.proto`）

遵循 AIP-191 单包多 Service（`package plateau.devops.v1`），并将 `proto/plateau/devops/v1/deployment.proto` 纳入 `app/devops/service` 的 `OPENAPI_PROTO_PATHS`。

### 2.1 RPC 定义与路由防吞噬顺序

Kratos `gorilla/mux` 按注册顺序匹配路由，**自定义动词 `:watchLogs` 与 `:inspectResource` 必须声明在 `GetDeployment` 之前**，防止 `{name=projects/*/applications/*/deployments/*}` 吞掉带冒号后缀的路径：

- `ListDeployments`：`GET /v1/devops/{parent=projects/*/applications/*}/deployments`（支持 `applications/-` 跨项目通配与 `env` 过滤，校验 `project#can_view_devops`）；
- `WatchDeploymentLogs`：`GET /v1/devops/{name=projects/*/applications/*/deployments/*}:watchLogs`（服务端流式 SSE，校验 `project#can_view_devops`）；
- `InspectDeploymentResource`：`GET /v1/devops/{name=projects/*/applications/*/deployments/*}:inspectResource`（按需返回单资源 `Events`、脱敏实时 `YAML` 以及 `Pod` 容器列表/重启标记，校验 `project#can_view_devops`）；
- `GetDeployment`：`GET /v1/devops/{name=projects/*/applications/*/deployments/*}`（返回部署元信息、`resources[]` 父子树与 `history[]`，校验 `project#can_view_devops`）。

### 2.2 核心消息字段说明

- **状态枚举（后端保留双维原始事实，前端合成单一 `状态` 列）**：
  - `DeploymentSyncState`：`UNSPECIFIED`、`SYNCED`、`OUT_OF_SYNC`、`SYNC_FAILED`、`UNKNOWN`；
  - `DeploymentHealthState`：`UNSPECIFIED`、`HEALTHY`、`PROGRESSING`、`DEGRADED`、`MISSING`、`SUSPENDED`、`UNKNOWN`。
- **`Deployment`**：
  - 基础与配置源字段（列表与详情共用）：`name`、`application_id`、`application_display_name`、`env`、`env_display_name`、`location`、`target_namespace`、`conn_ref`、`repo_url`、`target_revision`、`path`、`auto_sync`、`sync_state`、`health_state`、`synced_revision`、`sync_error`、`artifacts`、`external_urls`、`internal_urls`、`argo_application`、`argo_url`、`cluster_unreachable`、`cluster_message`、`last_deployed_time`；
  - 详情专属集合字段（仅 `GetDeployment` 填充）：`resources`（树形先序排列的 `DeploymentResource` 列表）、`history`（按时间倒序的 `DeploymentHistoryEntry` 列表）。
- **`InspectDeploymentResourceResponse`**：
  - `group`、`version`、`kind`、`resource_name`、`live_manifest_yaml`（去除 `managedFields` 且 `Secret` 键值已脱敏的 YAML）、`events`（按时间倒序的 `DeploymentResourceEvent`），以及针对 `Pod` 解析出的 `containers` 与 `has_previous_logs`（零额外列表 N+1 请求即可供抽屉渲染多容器切换与 `上次崩溃输出` 开关）。

---

## 3. `argocd-server` 薄适配与多租户归属保护（`app/devops/service/internal/data/`）

### 3.1 端点映射关系（`argocd_client.go` + `deployment_repo.go`）

| `DeploymentService` 方法 | 调用的 `argocd-server` API | 说明 |
| --- | --- | --- |
| `ListDeployments` | `GET /api/v1/applications?projects={projectNS}&appNamespace=argocd` | 单次请求取回该项目 `AppProject` 下全部 Argo `Application`，与管理集群 `pdo-*` 中的 `Application`、`Env`、`RepoConn` 内存关联，零 N+1 |
| `GetDeployment` | ① `GET /api/v1/applications/{argoName}?appNamespace=argocd`<br>② `GET /api/v1/applications/{argoName}/resource-tree?appNamespace=argocd` | 直接将 Argo CD `ApplicationTree.nodes[]`（自带 `parentRefs`、`uid`、`health`、`images`、`info`、`networkingInfo`）与 `status.resources[]` / `operationState.syncResult.resources[]`（补齐未落地或 `SyncFailed` 对象）拓扑展开为先序树 |
| `InspectDeploymentResource` | ① 先查 `GetApplication` + `GetResourceTree` 校验目标 `(group, kind, resourceName)` 属于该 `argoName`<br>② `GET /api/v1/applications/{argoName}/resource?...`<br>③ `GET /api/v1/applications/{argoName}/events?...` | `GetResource` 返回的 JSON Manifest 已由 Argo CD 内置隐藏 `Secret` 明文数据；服务端仅剥离 `metadata.managedFields` 与 `last-applied-configuration`（并对 `Secret` 做二次兜底掩码断言）后转为整洁 YAML，同时若为 `Pod` 提取 `containers` 与 `has_previous_logs` |
| `WatchDeploymentLogs` | ① 先查 `GetApplication` + `GetResourceTree` 校验 `podName` 为该 `argoName` 树内 `Pod` 节点<br>② `GET /api/v1/applications/{argoName}/pods/{podName}/logs?namespace=...&container=...&follow=...&previous=...&tailLines=...&timestamps=true` | 流式读取 `argocd-server` `grpc-gateway` NDJSON 日志流（`{"result":{"content","timeStampStr","last"}}`），复用 `infra/k8s.ReadLineUnbounded` 支持超 64 KiB 单行并按 64 行 / 80ms 分批推送 SSE，达 `8 MiB` 安全截断；容器处于 `ContainerCreating` 等 `400` 等待态时优雅发送 `eof=true` |

### 3.2 同 `pdod-*` 环境跨应用防越权与双层归属校验

1. **项目与 `Application` UID 归属校验**：
   - `devops-service` 只读调用 `ns.DevOps.Get` 获取项目 `projectNS`（绝不误调 `Ensure`），读取 `pdo-*` 下的 `Application` 与 `Env` CR；
   - 对 `argocd-server` 返回的 Argo `Application`，强制核对 `metadata.labels["plateau.dev/project-namespace"] == projectNS`、`metadata.labels["plateau.dev/application"] == app.Name`、`metadata.labels["plateau.dev/env"] == env.Name` 且 `metadata.annotations["plateau.dev/owner-uid"] == string(app.UID)`（若存在 `env-uid` 注解同步核对 `env.UID`），不匹配立即返回 `409 CONFLICT`。
2. **同命名空间跨应用资源白名单**：
   - 同一项目的 `app-a` 与 `app-b` 共享同一个 `pdod-<项目码>-<env>` 命名空间，但各自对应独立的 Argo `Application` 与独立的 `ApplicationTree`；
   - 在执行 `InspectDeploymentResource` 或 `WatchDeploymentLogs` 前，服务端强制检查请求的 `(group, kind, resource_name)` 或 `pod_name` 必须存在于当前 `argoName` 的 `ApplicationTree.nodes[]`（或 `status.resources[]`）中；尝试通过 `app-a` 的接口传入 `app-b` 的 `Secret` 或 `Pod` 名称均在服务端直接拦截并返回 `404 NOT_FOUND`。

### 3.3 平台共享 Pod 日志流组件（`infra/k8s/pod_logs.go`）

- 保留已提炼的 `infra/k8s/pod_logs.go`（206 行，`StreamPodLogs` 与 `ReadLineUnbounded`）：
  - Tekton CI 步骤日志（`app/devops/service/internal/data/pipeline_run_logs.go`）直接调用 `k8s.StreamPodLogs`（消除原有 126 行内部缓冲代码）；
  - CD `argocd-server` NDJSON 日志流直接复用 `k8s.ReadLineUnbounded` 处理超 64 KiB 单行 JSON 帧。

---

## 4. Console 页面与交互实现设计（`app/console/web`）

严格对齐交互原型 **v7**（`khyr3mveq6nwu3vd3gndfq6dxq`）与 [`DESIGN.md`](../../../app/console/web/DESIGN.md) Catppuccin Latte / Mocha 令牌规范：

### 4.1 路由结构与双侧栏联动

1. **项目环境列表与环境详情（项目侧栏高亮「环境」）**：
   - `routes/_console/projects/$projectId/devops/environments.index.tsx`：环境行可点击跳转环境详情，并结合 `ListDeployments(applications/-)` 在 `状态` 列汇总该环境下的异常计数；
   - **新增** `routes/_console/projects/$projectId/devops/environments.$envId.tsx`：展示环境标题、ID 芯片、地域与可复制 `targetNamespace`、右侧 `编辑环境` 按钮，以及下方 `已部署应用` 5 列表（**`应用` | `交付方式` | `状态` | `制品` | `访问地址`**）；点击行跳转 `/projects/$projectId/devops/applications/$applicationId/deployments/$envId?from=env`。
2. **应用部署列表、应用概览与统一部署详情（应用侧栏高亮「持续部署 → 部署」）**：
   - 将既有 `applications.$applicationId.deployments.tsx` 拆分为 `applications.$applicationId.deployments.index.tsx`（移除右上角重复的「应用设置」按钮，渲染 6 列表 **`环境` | `地域` | `交付方式` | `状态` | `制品` | `访问地址`**）与 `applications.$applicationId.deployments.$envId.tsx`（感知 `?from=env` 返回链接）；
   - 同步升级 `applications.$applicationId.overview.tsx` 底部部署环境区块，展示单一合成 `状态` 与 `制品` 并支持点击直达部署详情。

### 4.2 单一合成 `状态` 映射纯函数（`features/devops/deployment-status.ts`）

抽离带完整单测覆盖的纯函数 `resolveDeploymentStatusBadge(syncState, healthState, clusterUnreachable, kind?)`：
1. `clusterUnreachable === true` → `{ tone: "neutral", label: "集群不可达" }`
2. `syncState === SYNC_FAILED` → `{ tone: "danger", label: "同步失败" }`
3. `healthState === DEGRADED` → `{ tone: "danger", label: "异常", secondary: syncState === OUT_OF_SYNC ? "待同步" : undefined }`
4. `healthState === PROGRESSING` → `{ tone: "info", label: "进展中" }`
5. `syncState === OUT_OF_SYNC && healthState === MISSING` → `{ tone: "warning", label: "待部署" }`
6. `syncState === OUT_OF_SYNC` → `{ tone: "warning", label: "待同步" }`
7. `healthState === MISSING` → `{ tone: "warning", label: "缺失" }`
8. `healthState === SUSPENDED` → `{ tone: "neutral", label: "已挂起" }`
9. `(kind === "ConfigMap" || kind === "Secret") && syncState === SYNCED` → `{ tone: "success", label: "已同步" }`
10. 默认稳态（`SYNCED` + `HEALTHY`）→ `{ tone: "success", label: "健康" }`

### 4.3 部署详情页、三合一排障抽屉与交付方式卡片

- **详情主视图（`features/devops/components/deployment-detail.tsx`）**：
  - 页头：`<应用名> · <环境名>` + 单一主状态徽标；右侧仅保留单个 `Argo CD ↗` 按钮；
  - 顶部元信息面板：`交付方式`（`Argo CD GitOps`）、`配置源`、`目标环境`、`同步策略`、`制品`（多于 1 项时显示首项与 `+N` 徽标）、`访问地址`；存在 `syncError` 时在面板底栏单行展示错误原因；
  - 中部 **`资源`** 区块：为空时展示首次待部署引导卡片（含 `清单示例` 按钮）；非空时渲染 4 列树形层级表（**`资源` | `状态` | `摘要` | `操作`**）；
  - 底部 **`同步记录`** 区块：4 列横向表（**`提交` | `制品` | `结果` | `时间`**）。
- **右侧滑出抽屉（`features/devops/components/deployment-resource-drawer.tsx`）**：
  - `Pod` 对象展示 `日志` | `事件` | `清单`；其余对象展示 `事件` | `清单`；
  - `日志` 页复用 `requestAnimationFrame` 合帧 SSE 环形缓冲（单视图上限 `5,000` 行，切换参数或关闭抽屉立即通过 `AbortController` 断开旧流）；`清单` 页及全站只读 YAML 视图（流水线源码、起步模板、`清单示例`）统一通过 `@shikijs/core` 细粒度纯 JS 引擎与 `catppuccin-latte` / `catppuccin-mocha` 双主题着色渲染并展示行号。
- **交付方式卡片与克制清单示例（`application-form.tsx` + `manifest-snippet-dialog.tsx`）**：
  - 持续部署开启区块顶部并排展示 `Argo CD GitOps · 内置` 与两张 `后续支持` 置灰卡片（`主机 / 云资源`、`外部编排`）；
  - 在 `清单目录` 标签右侧及部署详情首次空目录卡片提供 `<ManifestSnippetDialog />`。
