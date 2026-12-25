# D3 执行详情与日志实施计划

[D3 PRD](prd.md) · [技术设计与 API 契约](design.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 架构规范](../../spec/console/architecture.md)

## 实施顺序总览

按依赖由底向上分 5 个阶段推进。修改任何既有 Go/TS 符号前先执行 GitNexus `impact` 分析，每个阶段完成即运行本层单测或校验，最后在本地 Tilt 集群完成端到端验收与全量工程门禁。

---

## 阶段 1：K8s RBAC、Envoy Gateway 统一流式策略与 PaC 回跳配置

### 目标文件
- `deploy/k8s/apps/rbac.yaml`
- `deploy/k8s/gateway/httproutes.yaml`
- `deploy/k8s/gateway/traffic-policy.yaml`
- `deploy/k8s/operators/overlays/local/kustomization.yaml`
- `deploy/k8s/operators/overlays/prod/kustomization.yaml`
- `controller/internal/controller/devops/repoconn_controller.go`
- `controller/internal/controller/devops/unstructured_helpers.go`
- `controller/internal/controller/devops/controllers_test.go`
- `.trellis/spec/cloudrun/architecture.md`（同步移除 `cloudrun-stream` 旧描述）

### 实施步骤
1. [x] 扩展 `deploy/k8s/apps/rbac.yaml` 中 `ClusterRole/plateau-devops-orchestrator`：将 `tekton.dev` `pipelineruns` 扩展为 `pipelineruns`、`taskruns`（`get`、`list`），并新增 core `pods`（`get`、`list`）与 `pods/log`（`get`）。
2. [x] 简化网关流式策略：在 `deploy/k8s/gateway/traffic-policy.yaml` 中为 `plateau-streaming-traffic-policy` 增加 `mergeType: StrategicMerge`（继承父级 `connectTimeout: 5s`、`rateLimit` 与 `401/429` JSON `responseOverride`），移除 `console-app-route` 与 `cloud-api-route` 的 `sectionName: cloudrun-stream` 改为整条 `HTTPRoute` 挂接；在 `deploy/k8s/gateway/httproutes.yaml` 中删除两处 `cloudrun-stream` 规则，不新增 `devops-stream`，仅保留各服务单条 `/v1/<service>` 前缀规则，并同步更新 `.trellis/spec/cloudrun/architecture.md`。
3. [x] 对 `RepoConnReconciler.reconcilePaCRepo` 与 `newPaCRepoObject` 执行 GitNexus `impact` 分析后，在 `repoconn_controller.go` 中读取所在 `Namespace` 的 `plateau.dev/project-id` 注解（回退标签）并传入 `newPaCRepoObject` 生成 `spec.params: [{name: "plateau_project_id", value: projectID}]`；在 `controllers_test.go` 补充 `envtest` 断言验证参数注入与幂等更新。
4. [x] 在 `deploy/k8s/operators/overlays/{local,prod}/kustomization.yaml` 补齐 `ConfigMap/pipelines-as-code` 的 `custom-console-*` 模板（清空 `tekton-dashboard-url`），分别指向 `https://console.plateau.localhost` 与 `https://console.example.com`。

### 阶段验证
```bash
just k8s::validate
just controller::test
```

---

## 阶段 2：公开 Proto 契约扩展与代码生成

### 目标文件
- `proto/plateau/devops/v1/pipeline_run.proto`
- 生成产物：`api/gen/go/plateau/devops/v1/**`、`api/gen/ts/plateau/devops/v1/**`、`app/devops/service/internal/assets/openapi.yaml`

### 实施步骤
1. [x] 在 `proto/plateau/devops/v1/pipeline_run.proto` 中：
   - 在 `GetPipelineRun` **之前**声明 `WatchPipelineRunLogs`（`GET /v1/devops/{name=projects/*/pipelineRuns/*}:watchLogs`，`returns (stream WatchPipelineRunLogsResponse)`），挂载 `can_view_devops` 鉴权注解；
   - 在 `PipelineRun` 追加 `bool topology_available = 25` 与 `repeated PipelineTaskRun tasks = 26`；
   - 新增 `PipelineTaskState`、`PipelineStepState`、`PipelineTaskRun`、`PipelineStep`、`WatchPipelineRunLogsRequest`、`WatchPipelineRunLogsResponse`。
2. [x] 执行 `just gen` 与 `just service::devops::openapi`（或 `just gen-check` 验证所有关联产物）。

### 阶段验证
```bash
just fmt-proto-check
just lint-proto
just api-ts-check
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just gen-check
```

---

## 阶段 3：`app/devops/service` 双源拓扑装配、实时日志流与 Results/S3 归档回查

### 目标文件
- `app/devops/service/internal/biz/pipeline_run.go`（扩展仓储接口、日志查询参数与用例方法）
- `app/devops/service/internal/data/tekton_results.go`（新增 `ListResultRecords`、`StreamLog` 与按 `k8s_name` 查找支持）
- `app/devops/service/internal/data/pipeline_run_repo.go`（`GetPipelineRun` 支持 `uid`/`k8s_name` 并装配详情）
- `app/devops/service/internal/data/pipeline_run_detail.go`（新建：拓扑解析、`$(tasks.<dep>...)` 隐式依赖提取、`TaskRun` + `Pod` 诊断与 `skippedTasks` 合并）
- `app/devops/service/internal/data/pipeline_run_logs.go`（新建：活跃 Pod `pods/log` 流式读取、容器启动等待、Results/S3 归档日志 `[step]` 拆流与 8 MiB 安全截断）
- `app/devops/service/internal/service/pipeline_run.go`（接入 `WatchPipelineRunLogs`、`svrhttp.StreamContext` 与 `svrhttp.NewSSEKeepAlive`）
- 单元测试：`app/devops/service/internal/data/pipeline_run_detail_test.go`、`pipeline_run_logs_test.go`、`tekton_results_test.go`、`app/devops/service/internal/service/pipeline_run_test.go`

### 实施步骤
1. [x] 修改既有 `PipelineRunRepo` / `PipelineRunUsecase` / `PipelineRunService` 前执行 GitNexus `impact` 分析，确认调用方与签名变更（鉴权沿用 Servora 生成中间件，无需向 `PipelineRunService` 额外注入 `Authorizer`）。
2. [x] 扩展 `TektonResultsClient`：支持 `ListResultRecords(ctx, ns, resultUID)` 一次性取回 `PipelineRun` + `TaskRun` + `Log` 记录，以及 `OpenLogStream(ctx, ns, resultUID, logUID)` 流式读取 S3 归档日志正文。
3. [x] 实现 `pipeline_run_detail.go` 拓扑与步骤归集，覆盖：并行分支、隐式 `$(tasks.x.results.y)` 依赖、`finally` 收尾任务、`when` 跳过与前置失败跳过、`OOMKilled (137)`、容器 `ImagePullBackOff` 诊断、`topology_available=false` 降级，以及绝不泄露 `pcp-*`/`Pod`/`ServiceAccount`/`step-` 前缀。
4. [x] 实现 `pipeline_run_logs.go` 双源日志流与 `service/pipeline_run.go` 的 `WatchPipelineRunLogs`：
   - 确认 `:watchLogs` 在 HTTP 路由中不被 `GetPipelineRun` 吞噬；
   - 实现容器排队等待、`svrhttp.StreamContext` 客户端断连/停机取消、1 分钟 SSE KeepAlive、活跃到归档 `NotFound` 自动回退以及 `[step]` 行拆流。
5. [x] 补充覆盖并行/跳过/无拓扑/OOM/归档拆流/路由防吞噬/入口 `401/403` 鉴权的 Go 单元测试。

### 阶段验证
```bash
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./app/devops/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB golangci-lint run --concurrency=2 ./app/devops/...
```

---

## 阶段 4：`app/console/web` 双入口路由、方案 A 阶段图与可折叠步骤终端

### 目标文件
- 路由重命名与新增：
  - `app/console/web/src/routes/_console/projects/$projectId/devops/runs.tsx` → `runs.index.tsx`
  - 新增 `app/console/web/src/routes/_console/projects/$projectId/devops/runs.$runId.tsx`
  - `app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.pipelines.tsx` → `applications.$applicationId.pipelines.index.tsx`
  - 新增 `app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.pipelines.$runId.tsx`
  - 自动更新 `app/console/web/src/routeTree.gen.ts`
- DevOps API 与模型：
  - `app/console/web/src/features/devops/api.ts`（新增 `usePipelineRun` 与 `:watchLogs` SSE 客户端辅助）
  - `app/console/web/src/features/devops/model.ts`、`model.test.ts`（新增阶段拓扑分列算法、步骤状态元信息、ANSI 解析与剥离、深链接参数规范化纯函数与单测）
  - `app/console/web/src/features/devops/use-pipeline-run-logs.ts`（SSE 订阅、`AbortController` 生命周期、`requestAnimationFrame` 合帧与 10,000 行上限缓冲）
- UI 组件：
  - `app/console/web/src/features/devops/components/run-history.tsx`（标题改为指向详情页的链接，区分应用上下文与项目 `from=runs` 上下文）
  - `app/console/web/src/features/devops/components/run-detail.tsx`（共享执行详情视图、页头摘要、Forgejo 归属应用 `replace` 重定向与 `k8s_name → uid` 规范化）
  - `app/console/web/src/features/devops/components/run-dag.tsx`（横向分列阶段图、SVG 贝塞尔连线、`finally` 分隔列与无拓扑列表降级）
  - `app/console/web/src/features/devops/components/run-step-terminal.tsx`（暗色可折叠步骤终端、搜索高亮、**单个 `ChevronsUpDown`/`ChevronsDownUp` 展开/收起全部切换按钮**、自动换行、暂停/继续跟随与复制纯文本）
- 应用概览最近构建入口（若展示最近构建行，接入对应应用详情链接）：`app/console/web/src/routes/_console/projects/$projectId/devops/applications.$applicationId.overview.tsx`
- 导航测试更新：`app/console/web/src/modules/registry.test.ts`（验证双详情路由分别高亮「流水线」与「执行记录」）

### 实施步骤
1. [x] 重命名两条列表路由为 `.index.tsx` 并新增两条 `$runId.tsx` 详情路由，运行路由生成确认无路径冲突，同时补充 `registry.test.ts` 断言。
2. [x] 在 `features/devops/model.ts` 实现并测试纯逻辑：DAG 拓扑分列、`?task=`（兼容 `taskName`/`taskRunName`）与 `?step=`（自动剥离 `step-`）解析、Forgejo 自动归属重定向判定、ANSI SGR 解析与纯文本剥离。
3. [x] 实现 `use-pipeline-run-logs.ts`、`run-dag.tsx`、`run-step-terminal.tsx` 与 `run-detail.tsx`，严格落实方案 A 布局与单个上下双箭头切换展开/收起全部步骤。
4. [x] 更新 `run-history.tsx` 与应用概览最近构建链接，使应用内与项目级执行记录均可直达对应详情路由。

### 阶段验证
```bash
NUXT_TELEMETRY_DISABLED=1 just web::lint
just web::test
NUXT_TELEMETRY_DISABLED=1 just web::build
```

---

## 阶段 5：本地 Tilt 集群端到端联调验收与全量工程门禁

### 端到端验证场景（直接复用本地 Tilt 集群）
1. **集群配置生效**：应用更新后的 `operators/overlays/local`（刷新 `ConfigMap/pipelines-as-code`）并启动/热更新 `just dev`，确认 `BackendTrafficPolicy/plateau-streaming-traffic-policy` 状态为 `Accepted=True`、`plateau-controller-manager`、`devops-service`、`console-web` 全部就绪，既有 `RepoConn` 派生的 PaC `Repository` 已自动注入 `spec.params: [{name: "plateau_project_id", value: "..."}]`，且 CloudRun 与 DevOps 的普通 API 与 SSE 均正常响应。
2. **并行 + 跳过 + 失败定位与 Forgejo 回跳**：在测试仓库提交包含并行任务、`when` 条件跳过、`finally` 收尾与非零退出步骤的 `.tekton/` 流水线；从 Forgejo Commit / PR 状态点击详情链接，验证浏览器自动跳转至 Console 应用详情路由（URL `k8s_name → uid`，左侧完整应用菜单），页面自动聚焦失败任务与失败步骤并显示退出码，单个上下双箭头按钮可一键展开/收起全部步骤。
3. **实时流跟随与归档回查**：触发一次真实 BuildKit 镜像构建，运行中观察实时日志增量输出与上滚暂停跟随；构建完成后对同一 Commit 重跑一次并删除集群内 `PipelineRun`/`TaskRun`/`Pod`，验证按两个独立 UID 均可从 Tekton Results / RustFS S3 准确回看各自完整拓扑与日志。
4. **启动故障与权限即时拦截**：构造无效镜像步骤验证 `ImagePullBackOff` 诊断横幅；撤除测试成员项目权限或软删项目后，验证 `GetPipelineRun` 与 `:watchLogs`（实时建连与归档回查）均立即返回 `403`。

### 最终全量工程门禁
```bash
just k8s::validate
just fmt-proto-check
just lint-proto
just api-ts-check
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB just gen-check
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB golangci-lint run --concurrency=2 ./...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./...
just controller::test
NUXT_TELEMETRY_DISABLED=1 just web::lint
just web::test
NUXT_TELEMETRY_DISABLED=1 just web::build
```
提交前执行 GitNexus `detect_changes({scope: "all"})`（确保无 `partial` / `truncated`），并按实际落地情况更新 `.trellis/spec/devops/` 与 `.trellis/spec/console/` 文档。

## 回退说明

- 若 PaC 回跳地址需要临时切回本地调试环境，仅需回退 `deploy/k8s/operators/overlays/local/kustomization.yaml` 中的 `ConfigMap/pipelines-as-code` patch，不影响已存在的 `Repository` 参数或 D0–D2 数据。
- `plateau-streaming-traffic-policy` 路由级合并策略、只读 RBAC 与新增 Proto 字段/RPC 均无需数据库迁移或清理 PVC，回退只需还原对应清单与代码提交。

---

## 2026-12-25 本地验收记录

在本地 Tilt Kubernetes 集群（租户项目 `01a29dcc-f961-7985-818e-2e4e2eb38be5`，命名空间 `pcp-2g6zrt4bwvbe3fhw`）通过 Envoy Gateway（`https://api.plateau.localhost`）完成全链路实证，所有令牌与凭据均未落盘：

1. **统一流式策略与 PaC 回跳参数**：
   - `BackendTrafficPolicy/plateau-streaming-traffic-policy` 状态为 `Accepted=True` 且 `Merged=True`（与 `plateau/plateau-gateway-traffic-policy` 策略合并生效），`httproutes.yaml` 无按业务拆分的 `*-stream` 规则。
   - `ConfigMap/pipelines-as-code` 已生效 `custom-console-url-pr-details: https://console.plateau.localhost/projects/{{ plateau_project_id }}/devops/runs/{{ pr }}` 且清空 `tekton-dashboard-url`。
   - `plateau-controller-manager` 启动后自动将 `[{"name":"plateau_project_id","value":"01a29dcc-f961-7985-818e-2e4e2eb38be5"}]` 注入既有 PaC `Repository/horonlee-hello-app`。
2. **权限拦截与既有运行实时流**：
   - 未认证访问 `GetPipelineRun` 与 `:watchLogs` 均返回 `401`；跨项目主体访问均返回 `403`。
   - 以 `k8s_name`（`hello-app-push-qq2ld`）调用 `GetPipelineRun` 返回规范化 UID `fa042fc1-55d0-40fa-973b-228ca12df709` 与完整任务列表；`:watchLogs` 经网关流式返回 `fetch-repository` / `clone` 步骤实时日志与 `eof: true`。
3. **并行 + 隐式依赖 + 条件跳过 + 上游失败跳过 + `finally` + 非零退出码**：
   - 创建临时 `PipelineRun/d3-e2e-complex-1`（UID `3463ebc3-deba-4212-bc55-5108cb5de53f`）：验证 `lint` 与 `unit-test` 并行且自动提取 `$(tasks.fetch.results.commit)` 隐式依赖、`tag-only` 标为 `SKIPPED (WhenExpressions)`、`build` 规范化标为 `SKIPPED (UpstreamFailed)`（实测捕获 Tekton v1.6.10 原生 `PipelineRun was stopping` 并补齐单测）、`cleanup` 标为 `isFinally: true`、`unit-test/run-tests` 保留 `exitCode: 42` 与 ANSI 输出，响应中零泄露 `pcp-*`、Pod 名与 `step-` 前缀。
4. **启动前镜像拉取故障诊断**：
   - 创建临时 `PipelineRun/d3-e2e-badimg`（UID `50c43a35-81bf-4d33-bcba-999dcb0b94e2`）：`GetPipelineRun` 返回 `TaskRunImagePullFailed` 故障说明且零内部名泄露，`:watchLogs?taskName=bad-pull&follow=false` 自动回退并正常返回 `eof: true` 不挂起。
5. **删除集群资源后 Tekton Results / RustFS S3 归档回查与同 SHA 重跑隔离**：
   - 同 SHA 创建第二次重跑 `PipelineRun/d3-e2e-rerun-2`（UID `5cf31a52-4788-4bbf-8d91-a5c4b10d540e`），待 `tekton-results-watcher` 落盘 S3 日志后删除全部 3 个临时 `PipelineRun`。
   - 删除后分别按两个独立 UID 调用 `GetPipelineRun` 与 `:watchLogs`，均返回 `PIPELINE_RUN_STORAGE_SOURCE_ARCHIVED`、完整 6 节点拓扑与按 `prepare` / `run-tests` 剥离前缀拆流的独立 S3 日志，零跨次串扰。
6. **提交前打磨与强类型重构复核**：
   - 后端引入官方 `github.com/tektoncd/pipeline v1.19.0` 替换 `unstructured.Unstructured` 解析（`tektonv1.AddToScheme`、`tektonv1.PipelineTaskResultRefs`、`tektonv1.WhenExpressionsSkip` / `ParentTasksSkip` / `StoppingSkip`），去除多余防御代码并合并归档拆流循环；
   - Console 补充执行阶段区标题栏与并行列标注、移除步骤终端收起后的空黑框占位、亚秒级已完成步骤耗时显示 `<1s`、日志搜索自动展开命中步骤；
   - 经 Tilt 热更新 `devops-service` 与 `console-web` 后，再次通过 `https://api.plateau.localhost` 复测 `GetPipelineRun` 与 `:watchLogs` 全部返回 `200 OK`。
