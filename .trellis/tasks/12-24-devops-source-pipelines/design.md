# D2 源码与流水线技术设计与 API 契约

[D2 PRD](prd.md) · [分步实施计划](implement.md) · [DevOps 路线图设计](../DevOpsRoadMap/design.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md)

## 1. 总体架构与跨系统数据流

`app/devops/service` 继续保持**纯无状态、零自建 PostgreSQL**定位，新增只读 CI 查询能力直接对接三类权威上游：

1. **Git Provider API（仓库列举、自动配置 Webhook 与只读 `.tekton/` 源码）**：复用同一套 `GitProviderClient`（`internal/data/git_provider.go`），根据 `RepoConnection` 的 `repo_url`、`provider`、`provider_url` 与同命名空间凭据 Secret（`devops-repo-<id>`）按需列举可见仓库、幂等配置远端 PaC Webhook，并读取默认分支、`.tekton/` 文件清单、YAML 原文及 Commit 元数据。
2. **控制面管理集群 Kubernetes API（实时态与 PaC 上游诊断）**：通过 `unstructured.Unstructured` 读取项目 `pcp-*` 命名空间内的 `tekton.dev/v1` `PipelineRun`、`pipelinesascode.tekton.dev/v1alpha1` `Repository` 及挂载在 `Repository` 上的 `core/v1` `Event`。
3. **Tekton Results REST API（历史归档补位）**：携带 `devops-service` Pod 自身 ServiceAccount Bearer Token 请求 `tekton-results-api-service.tekton-pipelines.svc.cluster.local:8080` 的 `/apis/results.tekton.dev/v1alpha2/parents/{pcp-ns}/results/-/records`，过滤 `PipelineRun` 记录并按不可变 `metadata.uid` 与集群活跃 CR 合并，避免向根 `go.mod` 引入重型 `github.com/tektoncd/results` 或 `github.com/tektoncd/pipeline` Go SDK。

```mermaid
flowchart LR
  Console["Console Web (/devops/pipelines)"] -->|HTTPS /v1/devops/*| DevOps["app/devops/service (无状态)"]
  DevOps -->|OpenFGA can_view_devops| FGA["OpenFGA"]
  DevOps -->|内建 Forgejo 走内部 Service / 外部走 safehttp| Git["Forgejo / GitHub / GitLab API"]
  DevOps -->|unstructured Read| K8s["K8s pcp-* (PipelineRun / PaC Repository / Event)"]
  DevOps -->|SA Bearer Token + v1alpha2 REST| Results["Tekton Results API (PG + RustFS)"]
  Ctrl["plateau-controller-manager"] -->|幂等镜像本地根 CA| K8s
```

---

## 2. 公开 Proto 契约设计（`proto/plateau/devops/v1/`）

遵循 AIP-191 单包多 Service 规范（`package plateau.devops.v1`），以**调用方便、结构清晰、同时服务 Web / CLI / MCP** 为原则，新增 `pipeline.proto` 与 `pipeline_run.proto`。所有只读接口统一配置 `AUTHN_MODE_REQUIRED`、`AUDIT_MODE_DISABLED` 与 OpenFGA `project#can_view_devops` 鉴权。

### 2.1 HTTP 路由正交性校验（规避 `gorilla/mux` 吞噬）

| Service | RPC | HTTP 路由 | 与既有路由关系 |
| --- | --- | --- | --- |
| `RepoConnectionService` | `DiscoverRepos` | `POST /v1/devops/{parent=projects/*}/repoConnections:discover` | 独立字面段 `repoConnections:discover`，`POST` 避免 PAT 泄露到 URL 与访问日志 |
| `RepoConnectionService` | `SetupRepoWebhook` | `POST /v1/devops/{name=projects/*/repoConnections/*}:setupWebhook` | `POST` 动作路由，与 `GET`/`PATCH`/`DELETE` 正交无冲突 |
| `PipelineService` | `ListPipelines` | `GET /v1/devops/{parent=projects/*/repoConnections/*}/pipelines` | 支持 `repoConnections/-` AIP-159 通配，与 `RepoConnectionService` 无冲突 |
| `PipelineService` | `GetPipeline` | `GET /v1/devops/{name=projects/*/repoConnections/*/pipelines/*}` | 7 段路径，无冲突 |
| `PipelineService` | `GetStarterPipeline` | `GET /v1/devops/{application=projects/*/applications/*}/starterPipeline` | 6 段路径（显式 `/starterPipeline` 子段），绝不与 `GetApplication`（5 段）冲突，与服务注册顺序无关 |
| `PipelineService` | `ListRepoTriggerDiagnostics` | `GET /v1/devops/{parent=projects/*}/repoTriggerDiagnostics` | 独立集合名，无冲突 |
| `PipelineRunService` | `ListPipelineRuns` | `GET /v1/devops/{parent=projects/*}/pipelineRuns` | 独立集合名，无冲突 |
| `PipelineRunService` | `GetPipelineRun` | `GET /v1/devops/{name=projects/*/pipelineRuns/*}` | 5 段路径，为 D3 `:watchLogs` / `tasks` 留出规范父路径 |

### 2.2 `proto/plateau/devops/v1/repo_connection.proto` 增量扩展

- **新增错误原因（`RepoConnectionErrorReason`）**：
  - `REPO_CONNECTION_ERROR_REASON_GIT_AUTH_FAILED = 8`（400：访问令牌无效或缺少仓库/Webhook 权限）
  - `REPO_CONNECTION_ERROR_REASON_GIT_UPSTREAM_UNAVAILABLE = 9`（502：上游 Git 服务不可达或响应异常）
  - `REPO_CONNECTION_ERROR_REASON_WEBHOOK_UNSUPPORTED = 10`（400：平台不支持或外部仓库缺少公开 PaC Webhook 地址）
- **新增 `DiscoverRepos` RPC**：
  - `POST /v1/devops/{parent=projects/*}/repoConnections:discover`（`body: "*"`，`AUDIT_MODE_DISABLED`，OpenFGA `project#can_manage_devops`）。
  - 请求 `DiscoverReposRequest`：`string parent`（必填）、`optional string provider`（默认 `forgejo`）、`optional string provider_url`、`optional string token`（`INPUT_ONLY`，`(servora.redact.v3.value).string = "[REDACTED]"`）、`optional string repo_connection_id`（编辑存量连接且未输入新令牌时复用对应受管 Secret 内已存令牌）、`optional string query`（可选关键词筛选）。
  - 响应 `DiscoverReposResponse`：`repeated DiscoveredRepo repositories`（含 `string full_name`、`string display_name`、`string repo_url`、`string default_branch`、`bool private`、`string owner_name`）。
- **自动配置与一键同步 Webhook**：
  - `CreateRepoConnectionRequest` 新增 `bool auto_setup_webhook = 4`、`UpdateRepoConnectionRequest` 新增 `bool auto_setup_webhook = 3`（均 `OPTIONAL`）。
  - 新增 `SetupRepoWebhook(SetupRepoWebhookRequest) returns (RepoConnection)`（`POST /v1/devops/{name=projects/*/repoConnections/*}:setupWebhook`，`body: "*"`，`AUDIT_MODE_ENABLED`，OpenFGA `project#can_manage_devops`）：对已存在的 `RepoConnection` 幂等补配或修复远端仓库 Webhook，若受管 Secret 尚无 `webhook-secret` 则自动生成 32 字节随机 hex 写回 Secret 后同步至远端。

### 2.3 `proto/plateau/devops/v1/pipeline.proto`

- **错误枚举 `PipelineErrorReason`**：
  - `PIPELINE_ERROR_REASON_UNSPECIFIED = 0`
  - `PIPELINE_ERROR_REASON_NOT_FOUND = 1`（404）
  - `PIPELINE_ERROR_REASON_APPLICATION_NOT_FOUND = 2`（404）
  - `PIPELINE_ERROR_REASON_REPO_CONNECTION_NOT_FOUND = 3`（404）
  - `PIPELINE_ERROR_REASON_INVALID_ARGUMENT = 4`（400）
  - `PIPELINE_ERROR_REASON_GIT_PROVIDER_UNSUPPORTED = 5`（400）
  - `PIPELINE_ERROR_REASON_GIT_AUTH_FAILED = 6`（502）
  - `PIPELINE_ERROR_REASON_GIT_UPSTREAM_UNAVAILABLE = 7`（503）
  - `PIPELINE_ERROR_REASON_CLUSTER_UNAVAILABLE = 8`（503）
- **一等资源 `Pipeline`**：
  - `option (google.api.resource)`: `type: "devops.plateau.dev/Pipeline"`, `pattern: "projects/{project}/repoConnections/{repo_connection}/pipelines/{pipeline}"`, `singular: "pipeline"`, `plural: "pipelines"`。其中 `{pipeline}` 为 `.tekton/` 下文件名（如 `hello-app-push.yaml`，唯一且避免 `.yaml`/`.yml` 冲突）。
  - 核心字段：
    - `string name`（`IDENTIFIER`）
    - `string pipeline_id`（`OUTPUT_ONLY`，即文件名如 `hello-app-push.yaml`）
    - `string pipeline_name`（`OUTPUT_ONLY`，YAML `metadata.name` 或由文件名派生）
    - `string file_path`（`OUTPUT_ONLY`，如 `.tekton/hello-app-push.yaml`）
    - `string repo_connection_id`（`OUTPUT_ONLY`）
    - `string repo_url`（`OUTPUT_ONLY`）
    - `string ref`（`OUTPUT_ONLY`，实际读取的 Git 引用，默认分支或请求指定的分支/Tag/SHA）
    - `string default_branch`（`OUTPUT_ONLY`）
    - `string commit_sha`（`OUTPUT_ONLY`，该文件最近一次变更提交或分支最新提交 SHA）
    - `string web_url`（`OUTPUT_ONLY`，指向 Git 平台查看/编辑该文件的完整网页链接）
    - `PipelineTrigger trigger`（`OUTPUT_ONLY`）：
      - `repeated string events`（`on-event`）
      - `repeated string target_branches`（`on-target-branch`）
      - `repeated string path_changes`（`on-path-change`）
      - `repeated string path_change_ignores`（`on-path-change-ignore`）
      - `string cel_expression`（`on-cel-expression` 原文）
      - `string comment`（`on-comment` 原文）
    - `repeated string matched_application_ids`（`OUTPUT_ONLY`）
    - `bool shared_across_repo`（`OUTPUT_ONLY`，无路径限制且被同仓多应用共享时为 `true`）
    - `string parse_error`（`OUTPUT_ONLY`，YAML 解析或结构异常时回传可读原因，不阻断整页列表）
    - `string raw_yaml`（`OUTPUT_ONLY`，`GetPipeline` 始终返回；`ListPipelines` 当 `include_raw_yaml=true` 时一并返回）
- **4 个 RPC 签名与请求/响应要点**：
  1. `ListPipelines(ListPipelinesRequest) returns (ListPipelinesResponse)`：
     - `parent`（必填，`projects/{project}/repoConnections/{repo_connection}` 或通配 `projects/{project}/repoConnections/-`）
     - 便捷参数：`string application_id`（指定时仅扫描该应用绑定的源码连接并按归属过滤）、`string ref`（可选分支/Tag/SHA）、`bool include_raw_yaml`、标准 `page_size` / `page_token` / `filter`
     - 响应：`repeated Pipeline pipelines`、`string next_page_token`、`repeated RepoRefSummary repo_refs`（返回本次扫描涉及仓库的 `repo_connection_id`、`resolved_ref`、`default_branch`，便于前端直接展示当前分支）
  2. `GetPipeline(GetPipelineRequest) returns (Pipeline)`：
     - `name`（必填，`projects/{project}/repoConnections/{repo_connection}/pipelines/{pipeline}`）、可选 `string ref`
  3. `GetStarterPipeline(GetStarterPipelineRequest) returns (StarterPipeline)`：
     - `application`（必填，`projects/{project}/applications/{application}`）
     - `StarterPipelinePreset preset`（枚举：`STARTER_PIPELINE_PRESET_UNSPECIFIED` / `MAIN_BUILD_PUSH` / `PULL_REQUEST_CHECK`，未传默认 `MAIN_BUILD_PUSH`）
     - 响应 `StarterPipeline`：`string file_path`、`string pipeline_name`、`string preset_label`、`string raw_yaml`、`string repo_web_url`、`string default_branch`
  4. `ListRepoTriggerDiagnostics(ListRepoTriggerDiagnosticsRequest) returns (ListRepoTriggerDiagnosticsResponse)`：
     - `parent`（必填，`projects/{project}`）、可选 `string application_id`、`string repo_connection_id`
     - 响应 `repeated RepoTriggerDiagnostic diagnostics`：
       - `string repo_connection`、`string repo_connection_id`、`string repo_url`、`string provider`、`string default_branch`
       - `bool connection_ready`、`string connection_reason`、`string connection_message`
       - `string pac_repository_name`、`bool pac_repository_ready`、`string webhook_url`
       - `TektonDirectoryState tekton_dir_state`（`UNSPECIFIED` / `PRESENT` / `MISSING` / `UNSUPPORTED_PROVIDER` / `UNREACHABLE`）、`string tekton_dir_message`、`int32 pipeline_file_count`
       - `repeated TriggerDiagnosticEvent upstream_events`（`TriggerEventCategory category`: `UNSPECIFIED` / `NO_MATCH` / `PENDING_APPROVAL` / `PARSE_OR_CREATE_ERROR` / `PROVIDER_ERROR` / `INFO`；`string reason`、`string message`、`int32 count`、`google.protobuf.Timestamp last_seen_time`）

### 2.4 `proto/plateau/devops/v1/pipeline_run.proto`

- **错误枚举 `PipelineRunErrorReason`**：
  - `PIPELINE_RUN_ERROR_REASON_UNSPECIFIED = 0`
  - `PIPELINE_RUN_ERROR_REASON_NOT_FOUND = 1`（404）
  - `PIPELINE_RUN_ERROR_REASON_INVALID_ARGUMENT = 2`（400）
  - `PIPELINE_RUN_ERROR_REASON_CLUSTER_UNAVAILABLE = 3`（503）
  - `PIPELINE_RUN_ERROR_REASON_RESULTS_UNAVAILABLE = 4`（503）
- **一等资源 `PipelineRun`**：
  - `option (google.api.resource)`: `type: "devops.plateau.dev/PipelineRun"`, `pattern: "projects/{project}/pipelineRuns/{pipeline_run}"`, `singular: "pipelineRun"`, `plural: "pipelineRuns"`。`{pipeline_run}` 为不可变 `uid`。
  - 强类型枚举：
    - `PipelineRunState`: `UNSPECIFIED` / `QUEUED` / `RUNNING` / `SUCCEEDED` / `FAILED` / `CANCELLED` / `TIMED_OUT`
    - `PipelineRunStorageSource`: `UNSPECIFIED` / `LIVE` / `ARCHIVED`
  - 核心字段：
    - `string name`（`IDENTIFIER`）、`string uid`、`string k8s_name`
    - `string pipeline_name`（来自 `pipelinesascode.tekton.dev/original-prname` 或去随机后缀推导）、`string pipeline_file`（能确定对应 `.tekton/` 文件时填充）
    - `string repo_connection_id`、`string application_id`（主归属应用 ID，多匹配时取首个确定排序值便于过滤）、`repeated string matched_application_ids`
    - `PipelineRunState state`、`string status_reason`、`string status_message`、`PipelineRunStorageSource storage_source`
    - `string event_type`、`string target_branch`、`string commit_sha`、`string commit_title`、`string commit_url`、`string pull_request_number`、`string pull_request_url`、`string actor`
    - `google.protobuf.Timestamp create_time`、`start_time`、`complete_time`、`int64 duration_ms`
- **2 个 RPC**：
  1. `ListPipelineRuns(ListPipelineRunsRequest) returns (ListPipelineRunsResponse)`：
     - `parent`（必填，`projects/{project}`）
     - 便捷一等筛选字段：`string application_id`、`string repo_connection_id`、`string pipeline_name`、`PipelineRunState state`、`string event_type`、`string target_branch`、`string commit_sha`
     - 标准 AIP 列表字段：`int32 page_size`、`string page_token`、`string filter`、`string order_by`
     - 响应：`repeated PipelineRun pipeline_runs`、`string next_page_token`、`bool results_degraded`（当 Tekton Results 临时不可达仅返回集群实时数据时置 `true`，前端温和提示历史记录暂不可用而不整页崩溃）
  2. `GetPipelineRun(GetPipelineRunRequest) returns (PipelineRun)`：
     - `name`（必填，`projects/{project}/pipelineRuns/{pipeline_run}`）

---

## 3. 关键后端与集群实现设计

### 3.1 私有配置扩展（`app/devops/service/internal/conf/devops.proto`）
全部保持中文注释，新增以下配置字段并同步至 `app/devops/service/configs/devops.yaml`、`cmd/server/config_test.go` 与 `deploy/k8s/apps/configmap-env.yaml`：
- `optional string forgejo_internal_url`（默认 `"http://forgejo-http.plateau.svc.cluster.local:3000"`）：当 `RepoConnection` 的主机与 `forgejo_public_url` 一致时，服务端直接通过集群内 HTTP Service 访问 Forgejo REST API，免走外部网关回环。
- `optional string pac_public_webhook_url`（默认 `""`）：外部 GitHub / GitLab / 自建 Git 实例可公网访问的 PaC Webhook 入口地址；内建 Forgejo 继续使用集群内 `pac_webhook_url`（D0 已在 Forgejo `ALLOWED_HOST_LIST` 放行），外部仓库在展示 Webhook 地址与执行 `auto_setup_webhook` 时采用 `pac_public_webhook_url`，若为空则返回 `WEBHOOK_UNSUPPORTED` 明确提示。
- `optional string tekton_results_url`（默认 `"https://tekton-results-api-service.tekton-pipelines.svc.cluster.local:8080"`）：Tekton Results API 地址（留空时退化为仅查询集群实时 `PipelineRun`）。
- `optional string tekton_results_ca_path`（默认 `""`）：可选 Tekton Results TLS CA 文件路径；本地与生产均按集群挂载的 Results TLS 证书校验（挂载只读 CA 证书，不默认跳过 TLS 验证）。

### 3.2 多 Git Provider 共享客户端（`app/devops/service/internal/data/git_provider.go`）
- 遵循 `internal/data/` 新约定：`git_provider.go` 作为底层外部协议客户端，供 `repo_connection_repo.go` 与 `pipeline_repo.go` 两个仓储复用。
- **SSRF 防护与内网直连分流**：
  - 仅当规范化 `repo_url` 或 `provider_url` 的 host 与 `devops.forgejo_public_url` 完全匹配时，将 API 请求基址替换为 `devops.forgejo_internal_url`（使用标准内网 `http.Client`，10s 超时）；
  - 其他一切外部或自定义 `provider_url` 请求全部通过 `security/safehttp.NewClient` 发出，自动阻断私网/回环/集群内部地址探测。
- **三类 REST 适配 + `generic` 显式降级**：
  - `forgejo` / `gitea`：复用 Gitea v1 REST API（`GET /api/v1/user/repos?limit=50` 列举可见仓库；`GET`/`POST`/`PATCH /api/v1/repos/{owner}/{repo}/hooks` 幂等配置 `type: "forgejo"` / `"gitea"` JSON Webhook；`GET /api/v1/repos/{owner}/{repo}` 取默认分支，`GET /api/v1/repos/{owner}/{repo}/contents/.tekton?ref={ref}` 列目录与读 Base64 内容、`sha`、`last_commit_sha` 与 `html_url`；Token 通过 `Authorization: token <PAT>` 传递）。
  - `github`：GitHub REST API（`api.github.com` 或 `provider_url/api/v3`；`GET /user/repos?sort=updated&per_page=50`、`GET`/`POST`/`PATCH /repos/{owner}/{repo}/hooks`、`GET /repos/{owner}/{repo}` 与 `/contents/.tekton`，`Authorization: Bearer <PAT>`）。
  - `gitlab`：GitLab v4 REST API（`GET /api/v4/projects?membership=true&order_by=updated_at&per_page=50`、`GET`/`POST`/`PUT /api/v4/projects/{encoded}/hooks`、`GET /api/v4/projects/{encoded}`、`/repository/tree?path=.tekton&ref={ref}`、`/repository/files/{encoded}?ref={ref}`，`PRIVATE-TOKEN: <PAT>`）。
  - `generic`：列举目录返回 `TEKTON_DIRECTORY_STATE_UNSUPPORTED_PROVIDER`，列举仓库与自动配置 Webhook 返回 `WEBHOOK_UNSUPPORTED`，绝不执行磁盘 `git clone`。
- **Webhook 幂等逻辑**：创建/更新时先 `GET .../hooks` 按目标 URL 精确查找，已存在则更新其 `secret`、`active: true` 与事件集，不存在则创建；未传入 `webhook_secret` 且受管 Secret 中无存量密钥时，用 `crypto/rand` 生成 32 字节 hex 密钥写入 `Secret/devops-repo-<id>` 并与远端保持一致。

### 3.3 PaC 注解解析与 Monorepo 应用归属（`app/devops/service/internal/biz/pipeline.go`）
- 使用 `sigs.k8s.io/yaml`（已在根 `go.mod` 中）解析 `.tekton/*.{yaml,yml}` 多文档 YAML（支持单文件或多文档 `---`，跳过非 `PipelineRun` 文档如纯 `Task`/`Pipeline` 辅助定义）。
- 解析 `metadata.annotations` 中的 `pipelinesascode.tekton.dev/*`：
  - `on-event`、`on-target-branch`、`on-path-change`、`on-path-change-ignore` 支持 PaC 标准的 YAML 数组字符串（如 `"[push, pull_request]"`）与单值字符串两种写法；
  - `on-cel-expression` 与 `on-comment` 原样保留。
- **Monorepo 应用归属判定**（同时用于 `Pipeline` 与 `PipelineRun`）：
  1. 显式标签优先：检查 `metadata.labels["delivery.tekton.dev/application"]` 或 `metadata.labels["devops.plateau.dev/application"]`，命中当前项目内有效 `Application` 则精确归属。
  2. 路径交集推导：筛出所有 `source.connection_ref == repoConnectionID` 的项目应用：
     - 若仅 1 个应用且 `context_dir` 为空，归属该应用；
     - 若存在 `context_dir`（如 `apps/api`），用 `doublestar`（已在根 `go.mod` 中）检测 `on-path-change` 是否覆盖 `context_dir`（例如 `apps/api/**` 命中 `apps/api`）；
     - 若流水线未配置 `on-path-change` 且有多个应用绑定同一仓库，则归属所有绑定该仓库的应用并设 `shared_across_repo = true`。

### 3.4 活跃 K8s CR 与 Tekton Results 合并器及诊断（`internal/data/pipeline_run_repo.go`）
- **双源拉取与按 UID 合并**：
  - 源 1（实时态）：通过 `*k8s.Pool` 读取 `pcp-*` 命名空间下的 `tekton.dev/v1` `PipelineRunList`（`unstructured.UnstructuredList`），标记 `storage_source = LIVE`；
  - 源 2（归档态）：通过 `tekton_results_url` 调用 `GET /apis/results.tekton.dev/v1alpha2/parents/{pcp-ns}/results/-/records?filter=...&page_size=200`（过滤 `data_type == "tekton.dev/v1.PipelineRun" || data_type == "tekton.dev/v1beta1.PipelineRun"`），Base64 解码 `record.data.value` 中的 JSON `PipelineRun` 快照并标记 `storage_source = ARCHIVED`；若 Results 临时不可达则记录日志告警并将响应 `results_degraded = true`，不影响实时运行展示。
  - 按 `metadata.uid` 合并去重（实时 CR 优先覆盖同 UID 的归档快照）。
  - 统一使用 `corecrud.ResourcePlan` + `slicecrud.List` 执行 AIP-160 `filter`、默认 `create_time desc` 排序与不透明游标分页；所有便捷查询参数共同拼入 `scopeFingerprint`。
- **上游 PaC 诊断提取**：
  - 读取 `pcp-*` 下的 `pipelinesascode.tekton.dev/v1alpha1` `Repository` CR 与 `core/v1` `EventList`（`fieldSelector: involvedObject.kind=Repository,involvedObject.name=<pac-repo>`）。
  - 按 PaC 上游事件消息与 Reason 映射为 `TriggerEventCategory`（`cannot match the event` -> `NO_MATCH`；含 `ok-to-test` / `not allowed` / `unauthorized` -> `PENDING_APPROVAL`；含 `parsing` / `invalid` / `error creating` -> `PARSE_OR_CREATE_ERROR`；其他 `Warning` -> `PROVIDER_ERROR`；其余归入 `INFO`），按 `last_seen_time desc` 排序并截断至最近 20 条。

### 3.5 集群清单、控制器与 RBAC 更新
- **离线固化官方 `git-clone` Task**：
  - 在 `just/k8s.just` 增加 `TEKTON_GIT_CLONE_VERSION := env("TEKTON_GIT_CLONE_VERSION", "0.10")` 与 `TEKTON_GIT_CLONE_URL := "https://raw.githubusercontent.com/tektoncd/catalog/main/task/git-clone/" + TEKTON_GIT_CLONE_VERSION + "/git-clone.yaml"`，由 `just k8s::vendor` 固化至 `deploy/k8s/vendor/tekton/git-clone.yaml`，并通过 `deploy/k8s/devops/kustomization.yaml`（配合 `namespace: plateau`）部署到控制面命名空间。
  - 起步示例 YAML 通过 `taskRef: { resolver: cluster, params: [{name: kind, value: task}, {name: name, value: git-clone}, {name: namespace, value: plateau}] }` 与 `buildkit-oci` 一致引用，并挂载 `local-root-ca: { configMap: { name: plateau-local-root-ca, optional: true } }` 与 `registry-creds: { secret: { secretName: plateau-registry } }`。
- **控制器本地根 CA 自动镜像**：
  - `ApplicationReconciler` 新增 `ControlPlaneNamespace`（默认 `plateau`）与 `reconcileLocalRootCAConfigMap`：检查 `plateau/plateau-local-root-ca` ConfigMap，不存在（生产环境）时无操作跳过；存在（本地环境）时幂等 `CreateOrUpdate` 至 `app.Namespace`（携带 `plateau.dev/managed-by: plateau` 标签，删除单个应用时不删除该项目共享 ConfigMap）。
  - 在 `controller/internal/controller/devops/application_controller.go` 补充 `// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch` 并运行 `just controller::manifests`。
- **`devops-service` RBAC 与本地 CA 挂载**：
  - `deploy/k8s/apps/rbac.yaml` 中 `ClusterRole/plateau-devops-orchestrator` 增加 `pipelinesascode.tekton.dev/repositories`（`get;list`）、`tekton.dev/{pipelineruns,taskruns}`（`get;list`）、`""/events`（`list`），并新增 `ClusterRoleBinding` 将 `plateau/devops-service` 绑定至 `ClusterRole/tekton-results-readonly`（如集群内需同步 Results TLS 证书，在 `overlays/local` 为 `devops-service` 挂载 `plateau-local-root-ca` 并确认 Results API 证书信任路径）。

---

## 4. Console 前端单页「流水线」视图设计（`app/console/web`）

1. **导航调整（`src/modules/registry.ts`）**：
   - `DEVOPS_SECTIONS` 中 `持续集成 CI` 改为两项：
     - `{ label: "流水线", icon: PlayCircle, to: "/projects/$projectId/devops/pipelines" }`
     - `{ label: "制品", icon: Package, disabledReason: "即将支持" }`
2. **类 GitHub Actions 单页双栏视图（`src/routes/_console/projects/$projectId/devops/pipelines.tsx`）**：
   - URL Search Params：`app`（应用 ID，空为全部应用）、`pipeline`（选中的流水线名称）、`ref`（Git 分支/引用）、`state`（状态筛选）。
   - **顶部工具栏**：应用下拉选择（含「全部应用」）、分支输入框/快捷切换、状态筛选芯片与刷新按钮。
   - **左栏（流水线列表）**：
     - 顶部「全部流水线」入口 + 识别到的 `.tekton/*.yaml` 列表项（展示流水线名、触发事件/分支/路径简明徽章、共享标识或解析错误徽章）；
     - 选中某条流水线后支持点击「查看 YAML」在条件挂载的 Drawer/Dialog 中只读高亮查看原文、复制内容、显示 Commit 短 SHA 并跳转 Forgejo 源文件；
     - 始终提供「起步示例」入口（且在所选应用无 `.tekton/` 文件时在主区域直接引导展示），可切换「主分支构建推送 / PR 检查」预设并一键复制由 `GetStarterPipeline` 返回的 YAML。
   - **右栏（执行记录列表 + 触发诊断）**：
     - 顶部诊断横幅：仅当 `ListRepoTriggerDiagnostics` 存在未就绪连接或上游 PaC 异常事件时展示，按分类简短呈现原因、时间与 Webhook 地址；当列表为空且无异常事件时仅显示「未发现对应的执行记录」与「查看起步示例 / 前往仓库」按钮；
     - 执行记录表格/列表：状态徽章（排队/运行中/成功/失败/取消/超时）、提交标题与短 SHA（点击跳转 Git Commit）、事件与分支/PR 标签、流水线名、触发人、开始时间与耗时，运行中记录自动按 3s 温和轮询刷新；当 `results_degraded=true` 时在列表顶给出温和提示。
3. **仓库连接弹窗与列表增强（`repo-connection-dialogs.tsx` 与 `repositories.tsx`）**：
   - 在添加/编辑 `RepoConnection` 弹窗中支持填入访问令牌后点击「读取仓库」搜索并下拉点选可见个人/组织仓库（选中后自动回填仓库地址、连接 ID 建议值与显示名称，仍保留手填入口）；
   - 填入访问令牌（或存量连接已有令牌）且平台非 `generic` 时提供「自动配置仓库 Webhook」复选框（新建含令牌时默认勾选，勾选且密钥留空时提示自动生成随机密钥）；
   - 在仓库连接列表的操作栏中，为含令牌且非 `generic` 的连接提供「同步 Webhook」快捷按钮调用 `SetupRepoWebhook`。
4. **应用工作台与详情联动**：
   - 在 `devops/index.tsx` 与 `devops/applications.$applicationId.tsx` 复用 `usePipelineRuns` 展示各应用最近一次构建状态，并提供「查看流水线」直达 `/projects/$projectId/devops/pipelines?app=<applicationId>`。
   - 严格遵守 `.trellis/spec/console/frontend.md`：所有弹窗/抽屉仅在 `open` 时条件挂载，表单状态用 `initializedKeyRef` 防止轮询覆盖，文案简短无冗长内部术语。
