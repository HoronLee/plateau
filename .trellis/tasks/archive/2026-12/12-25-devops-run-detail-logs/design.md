# D3 执行详情与日志技术设计

[D3 PRD](prd.md) · [实施计划](implement.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 架构规范](../../spec/console/architecture.md) · [D0 脱敏证据样本](../archive/2026-12/12-18-devops-infra/evidence.md)

## 1. 架构总览与数据流

`app/devops/service` 继续保持纯无状态架构（零自建 PostgreSQL 表），在 `D2` 已有的 `PipelineRunService` 上扩展两项只读能力：

1. **`GetPipelineRun` 详情增强**：支持以不可变 `uid` 或 `k8s_name` 查询单次运行，实时态聚合命名空间内 `PipelineRun` + `TaskRun` + `Pod` 容器状态，归档态聚合 Tekton Results `Result` 下全部 `PipelineRun` / `TaskRun` 记录，输出面向开发者的只读拓扑与步骤结构。
2. **`WatchPipelineRunLogs` 双源流式日志**：基于 Servora HTTP SSE / gRPC server-streaming 协议，对活跃运行读取 `Pod` 步骤容器日志流（支持 `Follow` 与容器启动等待），对已清理或已归档运行自动无缝回退至 Tekton Results Logs API 读取 RustFS S3 归档日志并按步骤拆流。

```mermaid
flowchart LR
  Forgejo["Forgejo Commit / PR Status"] -->|"custom-console-url-*\n/projects/{pid}/devops/runs/{pr}?task=&step="| Console
  Console["Console Web\n(方案 A: 横向 DAG + 可折叠步骤终端)"] -->|"GET /v1/devops/projects/{pid}/pipelineRuns/{id}"| DevOps["app/devops/service\n(:20060/:20061)"]
  Console -->|"SSE GET .../{id}:watchLogs"| Gateway["Envoy Gateway\n(统一流式超时豁免)"] --> DevOps
  DevOps -->|"OpenFGA can_view_devops"| OpenFGA["OpenFGA"]
  DevOps -->|"活跃态: PipelineRun / TaskRun / Pod / pods/log"| K8s["K8s API (pcp-* NS)"]
  DevOps -->|"归档态 & 清理回退: /records + /logs/{log_uid}"| Results["Tekton Results API\n(PostgreSQL + RustFS S3)"]
```

---

## 2. 公开 Proto 契约（`proto/plateau/devops/v1/pipeline_run.proto`）

### 2.1 RPC 顺序与路由防吞噬

遵循 `proto/plateau/cloudrun/v1/revision.proto` 的 Kratos `gorilla/mux` 路由约定，**`WatchPipelineRunLogs` 必须声明在 `GetPipelineRun` 之前**，防止 `{name=projects/*/pipelineRuns/*}` 吞掉 `:watchLogs` 自定义动词路径：

```proto
service PipelineRunService {
  option (servora.security.authn.v1.service_default) = {mode: AUTHN_MODE_REQUIRED};
  option (servora.security.audit.v1.service_default) = {mode: AUDIT_MODE_DISABLED};

  rpc ListPipelineRuns(ListPipelineRunsRequest) returns (ListPipelineRunsResponse) { ... }

  // 必须声明在 GetPipelineRun 之前，避免 Kratos gorilla/mux 通配符路由吞掉 :watchLogs。
  rpc WatchPipelineRunLogs(WatchPipelineRunLogsRequest) returns (stream WatchPipelineRunLogsResponse) {
    option (google.api.http) = {get: "/v1/devops/{name=projects/*/pipelineRuns/*}:watchLogs"};
    option (google.api.method_signature) = "name";
    option (servora.security.authz.v1.rule) = {
      mode: AUTHZ_MODE_REQUIRED
      action: "can_view_devops"
      resource_type: "project"
      resource_name: {
        field: "name"
        pattern: "projects/{project}/pipelineRuns/{pipeline_run}"
        variable: "project"
      }
    };
  }

  // 同时接受不可变 uid 与 k8s_name，响应始终返回规范化的 projects/{project}/pipelineRuns/{uid}。
  rpc GetPipelineRun(GetPipelineRunRequest) returns (PipelineRun) { ... }
}
```

### 2.2 新增枚举与消息定义

- `PipelineRun` 追加两个 `OUTPUT_ONLY` 字段（`ListPipelineRuns` 保持轻量不填充 `tasks`，避免列表页产生 N+1 `TaskRun` 查询；仅 `GetPipelineRun` 填充）：
  - `bool topology_available = 25 [(google.api.field_behavior) = OUTPUT_ONLY];`
  - `repeated PipelineTaskRun tasks = 26 [(google.api.field_behavior) = OUTPUT_ONLY];`
- 新增枚举：
  - `PipelineTaskState`：`UNSPECIFIED`、`QUEUED`、`RUNNING`、`SUCCEEDED`、`FAILED`、`SKIPPED`、`CANCELLED`、`TIMED_OUT`。
  - `PipelineStepState`：`UNSPECIFIED`、`WAITING`、`RUNNING`、`SUCCEEDED`、`FAILED`、`SKIPPED`。
- `PipelineTaskRun`（面向开发者，不暴露内部 `pod_name`、`namespace`、`service_account`、`pvc` 字段）：
  - `string task_name = 1;`（DAG 节点名，如 `golangci-lint`）
  - `string task_run_name = 2;`（对应 `TaskRun` 名，供 PaC `{{ task }}` 深链接兼容匹配；跳过任务为空）
  - `string task_run_uid = 3;`（`TaskRun` 不可变 UID；跳过任务为空）
  - `string display_name = 4;`（可选 Tekton `PipelineTask.displayName`）
  - `bool is_finally = 5;`（是否属于 `pipelineSpec.finally` 收尾阶段）
  - `repeated string run_after = 6;`（规范化上游依赖列表，合并显式 `runAfter` 与隐式 `$(tasks.<dep>...)` 引用）
  - `PipelineTaskState state = 7;`
  - `string status_reason = 8;`（如 `WhenExpressions`、`ImagePullBackOff`、`UpstreamFailed`）
  - `string status_message = 9;`（面向开发者的简明故障或跳过说明）
  - `google.protobuf.Timestamp start_time = 10;`
  - `google.protobuf.Timestamp complete_time = 11;`
  - `int64 duration_ms = 12;`
  - `repeated PipelineStep steps = 13;`
- `PipelineStep`：
  - `string step_name = 1;`（已剥离 `step-` 容器前缀，如 `build-and-push`）
  - `PipelineStepState state = 2;`
  - `optional int32 exit_code = 3;`（使用 `optional` 区分成功 `0`、失败 `42`/`137` 与尚未终止）
  - `string termination_reason = 4;`（如 `Completed`、`Error`、`OOMKilled`）
  - `string status_message = 5;`（步骤容器启动异常等诊断信息）
  - `google.protobuf.Timestamp start_time = 6;`
  - `google.protobuf.Timestamp complete_time = 7;`
  - `int64 duration_ms = 8;`
- `WatchPipelineRunLogsRequest`：
  - `string name = 1 [(google.api.field_behavior) = REQUIRED, ...];`（支持 `uid` 或 `k8s_name`）
  - `string task_name = 2 [(google.api.field_behavior) = REQUIRED, (buf.validate.field).string = {min_len: 1, max_len: 256}];`（兼容匹配 `task_name` 或 `task_run_name`）
  - `string step_name = 3 [(google.api.field_behavior) = OPTIONAL, (buf.validate.field).string.max_len = 256];`（可选；指定时仅流式返回该步骤，省略时按顺序返回该任务全部步骤并在每个 chunk 标注 `step_name`；兼容自动剥离前导 `step-`）
  - `optional bool follow = 4 [(google.api.field_behavior) = OPTIONAL];`（未显式传值时：活跃运行态任务默认 `true`，已完成或已归档默认 `false`）
  - `optional int32 tail_lines = 5 [(google.api.field_behavior) = OPTIONAL, (buf.validate.field).int32 = {gte: 0, lte: 50000}];`（默认 `0` 表示从步骤首行开始输出）
- `WatchPipelineRunLogsResponse`：
  - `string task_name = 1;`
  - `string step_name = 2;`
  - `repeated string lines = 3;`（按批合并日志行，降低 BuildKit 高频输出时的 SSE 帧开销）
  - `PipelineRunStorageSource storage_source = 4;`（`LIVE` 或 `ARCHIVED`）
  - `bool eof = 5;`（正常结束标记，区分自然完结与异常断链）
  - `bool truncated = 6;`（单步骤日志超过安全上限如 `8 MiB` 时置 `true`）

---

## 3. 后端双源拓扑装配与日志流实现（`app/devops/service`）

### 3.1 `GetPipelineRun` 标识符解析（`uid` + `k8s_name`）

1. 先按 `uid` 精确查询活跃 K8s `PipelineRunList`（命名空间内）与 Tekton Results（直接路径 `parents/{ns}/results/{uid}/records/{uid}`，未命中时扫描列表兜底）。
2. 若按 `uid` 未命中，再按精确 `metadata.name == id` 匹配活跃列表与 Results 归档列表；若同名历史运行存在多条，优先取活跃对象，其次取 `creationTimestamp` 最新的一条。
3. 返回的 `PipelineRun.name` 与 `uid` 始终规范化为不可变 `uid`（供前端 `replace` 规范化浏览器地址）。

### 3.2 阶段拓扑与任务/步骤装配（`internal/data/pipeline_run_detail.go`）

1. **依赖拓扑提取**：
   - 优先读取 `status.pipelineSpec.{tasks,finally}`，其次读取 `spec.pipelineSpec.{tasks,finally}`。
   - 对每个声明任务提取 `runAfter`，并扫描 `params[].value`、`workspaces` 与 `when` 表达式中的 `$(tasks.<dep>....)` 隐式引用（仅保留存在于同 `pipelineSpec.tasks` 中的任务名并去重排序），一并写入 `PipelineTaskRun.run_after`。
   - 若两者皆不存在（例如仅 `pipelineRef` 且无已展开 `status.pipelineSpec`），设 `topology_available = false`，按 `startTime` / 名称顺序从实际观察到的 `TaskRun` 构造扁平任务列表。
2. **TaskRun 关联与状态合并**：
   - **活跃态**：通过 `ctrlclient.MatchingLabels{"tekton.dev/pipelineRun": pr.GetName()}` 列举命名空间内 `tekton.dev/v1` `TaskRunList`，并进一步核对 `ownerReferences` 或 `status.childReferences` 匹配当前 `PipelineRun` UID，避免同名重跑混入旧 `TaskRun`。
   - **归档态**：调用 Tekton Results `GET /apis/results.tekton.dev/v1alpha2/parents/{ns}/results/{result_uid}/records?page_size=200`（`result_uid` 优先取 `annotations["results.tekton.dev/result"]` 末段，缺省取 `PipelineRun.uid`），一次请求取回该次运行的全部 `TaskRun` 与 `results.tekton.dev/v1alpha2.Log` 记录。
   - **跳过态判定**：结合 `status.skippedTasks` 与依赖状态：命中 `skippedTasks` 且含 `whenExpressions` 时标为 `SKIPPED`（说明条件未满足）；未被执行且上游依赖存在 `FAILED`/`CANCELLED`/`TIMED_OUT` 时标为 `SKIPPED`（说明前置任务失败未启动）；无 `TaskRun` 且整体运行中时标为 `QUEUED`。
3. **步骤状态与容器启动前诊断**：
   - 从 `TaskRun.status.steps[]` 提取每个步骤的 `name`（剥离 `step-` 前缀）、`terminated.{exitCode, reason, startedAt, finishedAt}`、`running.startedAt`、`waiting.{reason, message}`。
   - 若 `terminated.reason == "OOMKilled"` 或 `exitCode == 137 && reason == "OOMKilled"`，保留 `termination_reason: "OOMKilled"` 与 `exit_code: 137`。
   - 当活跃 `TaskRun` 处于失败或长时间 `Pending`/`Waiting` 且 `status.podName` 非空但 `steps` 未产生终止态时，读取对应 `Pod` 的 `status.containerStatuses` / `initContainerStatuses` / `conditions`，将 `ErrImagePull`、`ImagePullBackOff`、`CreateContainerConfigError`、`Unschedulable` 等原因转译为面向开发者的 `status_reason` 与 `status_message`（不拼接底层 Pod 名与 `pcp-*` 命名空间）。

### 3.3 双源日志流与流生命周期管理（`internal/data/pipeline_run_logs.go` + `internal/service/pipeline_run.go`）

1. **实时 Pod 日志路径**：
   - 依赖 `data.pool.ClientFor(biz.DefaultControlLocation, biz.ProductDevOps)` 获取 `kubernetes.Interface`，在确认 `Pod` 归属当前项目 `pcp-*` 命名空间且 `ownerReferences` / `tekton.dev/pipelineRun` 匹配后，调用 `Pods(ns).GetLogs(podName, &corev1.PodLogOptions{Container: "step-" + stepName, Follow: follow, TailLines: tailPtr}).Stream(ctx)`。
   - 若步骤容器尚未创建或处于 `Waiting`（非致命启动错误），以 `1s` 间隔轮询 `Pod`/`TaskRun` 状态等待其进入 `Running`/`Terminated`；若检测到 `ErrImagePull`/`ImagePullBackOff`/`CreateContainerConfigError` 或 `TaskRun` 已失败终止，立即结束等待并通过错误或空日志 `eof=true` 退出，避免客户端永久挂起。
   - 流式读取使用带刷新窗口（如 100ms 或每 64 行）的分批发送，减少 BuildKit 突发输出时的 SSE 事件风暴。
2. **归档日志回退路径（Tekton Results / RustFS S3）**：
   - 当 `PipelineRun` 为 `ARCHIVED`，或活跃 `TaskRun`/`Pod` 在查询或流式过程中因 `TektonPruner` 清理返回 `NotFound` 时，自动切换至 `TektonResultsClient.StreamTaskRunLog(ctx, ns, resultUID, logUID)`（`GET /apis/results.tekton.dev/v1alpha2/parents/{ns}/results/{result_uid}/logs/{log_uid}`，复用现有 `ClusterRole/tekton-results-readonly` 与 TLS CA 配置）。
   - 解析 Tekton Results Watcher 写入的 `[<step>] ` / `[step-<step>] ` 行前缀进行按步骤拆流并剥离前缀，确保归档日志与实时 Pod stdout 格式一致；若单步骤任务日志不含前缀，则原样归属至该唯一步骤。
   - 单步骤读取上限为 `8 MiB`（超限时置 `truncated = true` 并发送 `eof = true` 优雅结束）。
3. **流入口鉴权、上下文生命周期与 SSE 保活**：
   - CI 步骤属于短生命周期批处理任务（通常数秒至数分钟容器退出即自然结束流），统一复用 Servora 生成的传输层 `openfga.Server` 中间件在 `WatchPipelineRunLogs` 入口完成 `project#can_view_devops` 鉴权，不在 `PipelineRunService` 额外注入 `Authorizer` 轮询复核。
   - 通过 `svrhttp.StreamContext(ctx)` 监听客户端断连与服务端优雅停机，并结合 `svrhttp.NewSSEKeepAlive(ctx, stream, time.Minute)` 在容器排队或低频输出期间维持连接活跃。

---

## 4. 基础设施与控制器改动

### 4.1 Kubernetes RBAC（`deploy/k8s/apps/rbac.yaml`）
在 `ClusterRole/plateau-devops-orchestrator` 中补充只读权限（`ClusterRoleBinding/plateau-devops-tekton-results-readonly` 在 D2 已就位，继续复用）：
- `apiGroups: ["tekton.dev"]`, `resources: ["pipelineruns", "taskruns"]`, `verbs: ["get", "list"]`
- `apiGroups: [""]`, `resources: ["pods"]`, `verbs: ["get", "list"]`
- `apiGroups: [""]`, `resources: ["pods/log"]`, `verbs: ["get"]`

### 4.2 Envoy Gateway 统一流式策略（消除按业务拆分的 `*-stream` 规则，`deploy/k8s/gateway/`）
- **为何不按服务新增 `devops-stream`**：Kubernetes Gateway API 中单条 `HTTPRouteRule` 只能指向单一后端 Service（`cloudrun-service:20050` 与 `devops-service:20060` 无法合并进同一条 `rule`），且 `HTTPRoute.spec.rules` 受 CRD 硬上限 `maxItems: 16` 约束；若每个微服务都维护 `<svc>-stream` + `/v1/<svc>` 两条规则以及 `traffic-policy.yaml` 的两处 `sectionName`，不仅运维负担随业务线性膨胀，后续接入 7–8 个微服务即会触顶 CRD 上限。另一方面，平台所有基于 Servora Kratos 的微服务（`configs/bootstrap.yaml`）已在进程内通过 `server.http.listen.timeout: 30s` 强制管控普通一元请求的 30s 超时，并由框架仅对 Proto 声明的 `returns (stream ...)` 接口放行长流。
- **统一配置方案**：
  - `deploy/k8s/gateway/traffic-policy.yaml`：在 `BackendTrafficPolicy/plateau-streaming-traffic-policy` 中补充 **`mergeType: StrategicMerge`**（确保仅覆写 `timeout.http`，完整继承父级 `plateau-gateway-traffic-policy` 的 `tcp.connectTimeout: 5s`、`rateLimit: 300/s` 与 `401/429` JSON `responseOverride`），并将 `console-app-route` 与 `cloud-api-route` 的 `targetRefs` 去掉 `sectionName: cloudrun-stream`，直接挂接整条 `HTTPRoute`（与现有 `git-route`、`registry-route`、`argocd-route` 一致，同时保留 `streamIdleTimeout: 300s` 兜底回收静默死连接）。
  - `deploy/k8s/gateway/httproutes.yaml`：**删除现有的两处 `cloudrun-stream` 规则，不再新增 `devops-stream`**。当前及未来所有平台微服务（CloudRun、DevOps、LRO SSE 及后续业务）均只需维护一条 `/v1/<service>` 前缀转发规则，且以后新增任何流式接口均无需再修改 `traffic-policy.yaml`。
  - 实施阶段同步更新 `.trellis/spec/cloudrun/architecture.md` 中关于 `cloudrun-stream` 的旧描述。

### 4.3 控制器注入 `plateau_project_id` 与 PaC `custom-console-url-*` 回跳
- `controller/internal/controller/devops/repoconn_controller.go` 与 `unstructured_helpers.go`：
  - `RepoConnReconciler.reconcilePaCRepo` 读取所在 `Namespace` 的 `Annotations["plateau.dev/project-id"]`（缺省回退 `Labels["plateau.dev/project-id"]`），调用 `newPaCRepoObject` 时写入：
    ```yaml
    spec:
      params:
        - name: plateau_project_id
          value: "<project_id>"
    ```
  - 同时将 `kubebuilder` RBAC 注释与现有 `ApplicationReconciler` 保持一致（`namespaces` `get` 权限已存在），并补充 `controllers_test.go` 断言。
- `deploy/k8s/operators/overlays/local/kustomization.yaml`（域名 `https://console.plateau.localhost`）与 `deploy/k8s/operators/overlays/prod/kustomization.yaml`（域名 `https://console.example.com`）：
  - 在 `ConfigMap/pipelines-as-code`（namespace `pipelines-as-code`）的 patch 中清空 `tekton-dashboard-url`，配置官方 `custom-console-*` 模板：
    ```yaml
    tekton-dashboard-url: ""
    custom-console-name: Plateau Cloud Console
    custom-console-url: https://console.plateau.localhost
    custom-console-url-namespace: https://console.plateau.localhost/projects/{{ plateau_project_id }}/devops/runs
    custom-console-url-pr-details: https://console.plateau.localhost/projects/{{ plateau_project_id }}/devops/runs/{{ pr }}
    custom-console-url-pr-tasklog: https://console.plateau.localhost/projects/{{ plateau_project_id }}/devops/runs/{{ pr }}?task={{ task }}
    custom-console-url-pr-steplog: https://console.plateau.localhost/projects/{{ plateau_project_id }}/devops/runs/{{ pr }}?task={{ task }}&step={{ step }}
    ```

---

## 5. Console 前端设计（`app/console/web`）

### 5.1 双入口共享详情页与 Forgejo 自动应用归属（TanStack Router）

为了在进入应用内执行详情以及从 Forgejo 回跳时均自动呈现完整的二级应用菜单（无需改造 `ConsoleShell` 与 `registry.ts`），规划两条路由共用同一个 `<RunDetailView />` 组件：

1. **文件路由调整**（避免 TanStack Router 把 `$runId` 嵌套在不含 `<Outlet />` 的列表路由下）：
   - 重命名 `routes/_console/projects/$projectId/devops/runs.tsx` → `runs.index.tsx`；新增 `runs.$runId.tsx`。
   - 重命名 `routes/_console/projects/$projectId/devops/applications.$applicationId.pipelines.tsx` → `applications.$applicationId.pipelines.index.tsx`；新增 `applications.$applicationId.pipelines.$runId.tsx`。
   - `registry.ts` 中 `isConsoleNavActive` 已基于前缀匹配（`cleanCurrent.startsWith(cleanTarget + "/")`），因此：
     - `/projects/$projectId/devops/applications/$applicationId/pipelines/$runId` 自动匹配 `applicationSections` 的「流水线」并由 `ConsoleShell` 渲染完整应用菜单；
     - `/projects/$projectId/devops/runs/$runId` 自动匹配项目级 DevOps 的「执行记录」。
2. **跳转与地址规范化规则**：
   - 应用「流水线」与「概览」点击执行标题 → 直接跳转 `/projects/$projectId/devops/applications/$applicationId/pipelines/$uid`。
   - 项目级「执行记录」点击执行标题 → 跳转 `/projects/$projectId/devops/runs/$uid?from=runs`，保留「← 返回执行记录」与跨应用上下文，同时在页头展示可点击的应用标识跳转应用菜单。
   - **Forgejo 回跳 / 外部直链**（`/projects/$projectId/devops/runs/$pr?task=...&step=...`，无 `from=runs`）：
     - `GetPipelineRun` 返回后，若 `matchedApplicationIds.length === 1`（或存在唯一 `applicationId`），前端立即执行 `navigate({ to: "/projects/$projectId/devops/applications/$applicationId/pipelines/$runId", params: { projectId, applicationId, runId: run.uid }, search: normalizedSearch, replace: true })`，一步完成 `k8s_name → uid` 规范化并切入完整应用菜单。
     - 若无关联应用或同时命中多个应用，仅在 `$runId !== run.uid` 时 `replace` 为 `/projects/$projectId/devops/runs/$uid`。
   - **深链接容错**：`?task=` 同时匹配 `task.taskName` 与 `task.taskRunName` 并规范化为 `task.taskName`；`?step=` 自动剥离前导 `step-` 后匹配 `step.stepName`。

### 5.2 方案 A 组件拆分与性能约束

- `features/devops/components/run-detail.tsx`：执行详情主容器，管理 `GetPipelineRun` 查询（运行中按 3s 轮询刷新阶段与步骤状态，终态停止轮询）、默认选中聚焦逻辑（`?task=` > 首个 `FAILED` > 首个 `RUNNING` > 首个任务）与页头诊断横幅。
- `features/devops/components/run-dag.tsx`：纯前端拓扑分列算法 + SVG 三次贝塞尔依赖连线（ResizeObserver 监听容器宽度重绘）+ `!topologyAvailable` 时平滑切换为横向任务列表。
- `features/devops/components/run-step-terminal.tsx`：
  - 始终保持暗色 Catppuccin 终端视觉（与批准的原型一致）；
  - 工具栏包含任务状态与名称、关键字搜索与匹配计数、**单个上下双箭头切换按钮（使用 `lucide-react` `ChevronsUpDown` / `ChevronsDownUp`，一键切换「展开全部 / 收起全部」）**、`自动换行`、`暂停跟随 / 继续跟随`、`复制日志`（剥离 ANSI 转义码）；
  - 可折叠步骤手风琴行：失败步骤高亮背景并显示 `退出码 N` 或 `内存超限终止 · 退出码 137`；跳过与等待步骤显示清晰说明。
- `features/devops/use-pipeline-run-logs.ts` & `features/devops/ansi.ts`：
  - 复用 `@servora/proto-utils/client` 的 SSE 传输封装订阅 `:watchLogs`；
  - 仅针对当前选中任务订阅日志，切换任务或卸载时通过 `AbortController` 立即取消前一个 SSE 连接；
  - 采用 `requestAnimationFrame` 合帧写入与单步骤 `10,000` 行上限缓冲（超限提示截断），避免大体积 BuildKit 日志造成主线程卡顿或页面无响应。

---

## 6. 兼容性与回退考量

- **Proto 兼容**：`PipelineRun` 仅追加新字段（25、26），`ListPipelineRuns` 行为与体积不变；新增 `WatchPipelineRunLogs` 不影响既有 HTTP/gRPC 客户端。
- **PaC 回跳兼容**：新参数 `plateau_project_id` 对尚未配置 `custom-console-url-*` 的历史 PaC 配置完全无害；若需回退，只需还原 `ConfigMap/pipelines-as-code` 的 patch 即可恢复原状态链接。
- **网关与 RBAC 回退**：`plateau-streaming-traffic-policy` 路由级合并策略与 `plateau-devops-orchestrator` 新增的只读 RBAC 均不触碰持久化数据与 PVC，需要时可直接按 Git 提交回退。
