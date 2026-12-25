# DevOps 后端与控制器编码约定

## 无状态服务分层（`app/devops/service`）

- 遵循 `service -> biz <- data`，读操作仅按 `k8s.WorkloadNamespaceName(projectID)` 解析命名空间，不在读请求上创建 Namespace；写操作通过 `*k8s.Pool.EnsureWorkloadNamespace` 按需幂等初始化 `pcp-*` 命名空间。`internal/data/` 层仓储文件统一采用 `<resource>_repo.go` 命名（如 `repo_conn_repo.go`、`application_repo.go`、`pipeline_repo.go`、`pipeline_run_repo.go`），外部协议客户端与共享辅助使用无 `_repo` 后缀文件名（如 `k8s_common.go`、`git_provider.go`、`tekton_results.go`）。数据层统一复用 `servora/infra/k8s/crud`（`Get`/`Create`/`ListNamespace`/`Update`/`Delete` 与 `WithObjectMeta`/`WithConditionStatus`）、`servora/crud/mapper`（`ResourceMapper` 与 `SpecMapper`）和 `servora/crud/slice` 执行 CRD 投影与 AIP-160 列表分页；`biz` 层通过 `PreparedUpdate.ApplyTo` 合并局部更新。
- `RepoConn` 仅接受 HTTP/HTTPS Git URL（支持内建 Forgejo `owner/repo` 简写展开），统一去除末尾 `/` 与 `.git`，未传 `repo_conn_id` 时按仓库路径段自动推导连字符 ID（如 `owner-repo`），并在同项目命名空间内强校验 `spec.repoURL` 唯一性（冲突返回 `409 ALREADY_EXISTS`）。
- 写只读不回显凭据拆分为 `credentials`（`username`、`token`）与 `webhook_secret`，落盘于同命名空间受管 Secret `devops-repo-<id>`（携带 `plateau.dev/managed-by: plateau` 与 `plateau.dev/conn-name: <id>` 标签）；更新时严格按 `update_mask` 决定保留、轮换或清空对应键。
- 复用已保存的令牌时不得改投其他托管平台或地址；换站点应显式提供新凭据。创建冲突必须在远端 Webhook 调用前拦截，已有同名 Secret 不得覆盖。回归检查：重复 URL、重复 ID 返回 `409`，原 Hook 和令牌仍可用；换站点复用原令牌返回 `400`。远端 Git API 与集群写入并非同一事务。
- 删除 `RepoConn` 前同时检查 `status.referencedBy` 与命名空间内实时 `ApplicationList` 引用，存在引用时返回 `409 IN_USE`；删除 `Application` 时默认不级联销毁已部署工作负载，仅当 `cascade_delete_workloads=true` 时先写入注解 `devops.plateau.dev/delete-policy: cascade` 再执行删除。
- 多平台 Git 客户端（`internal/data/git_provider.go` 与 `git_driver_{gitea,github,gitlab}.go`）实现 `biz.GitProvider` 接口（面向内部凭据传递使用极简值结构 `biz.GitEndpoint`，不污染公开 Proto）：仅当目标主机匹配内建 `forgejo_public_url` 时直连集群内 `forgejo_internal_url`，所有外部仓库与自定义主机均通过 `security/safehttp` 发出请求以阻断 SSRF；`generic` 类型显式降级且绝不执行磁盘 `git clone`。新建/更新 `RepoConn` 开启 `auto_setup_webhook` 或调用 `SetupRepoWebhook` 时，未配置 `webhook_secret` 自动生成 32 字节随机 hex 密钥并幂等创建或更新远端 Webhook。
- `ListPipelines` 遇到 `.tekton/` 返回 404 时，非默认引用须用同一凭据核实该引用下的仓库根目录。引用不存在返回 `UNREACHABLE`，不能误报 `MISSING`。通配查询中单仓失败只影响该仓库的 `repo_refs`，`tekton_dir_message` 不回传内部地址和上游错误正文。
- `.tekton/*.{yaml,yml}` 解析器校验整份多文档 YAML，使用首个 `PipelineRun` 的名称、归属和触发条件（数组/单值 PaC 注解与 CEL 原文）。后续文档错误写入该文件的 `parse_error`，不覆盖已读取的元数据，不阻断其他文件；Monorepo 同仓多应用按「显式 `delivery.tekton.dev/application` / `devops.plateau.dev/application` 标签优先 -> `source.context_dir` 与 `on-path-change`（归一化 `***` 为 `**`）交集匹配 -> 无路径限制标为 `shared_across_repo`」归属。
- `PipelineRun` 双源查询（`internal/data/tekton_results.go` 与 `pipeline_run_repo.go`）通过官方 `github.com/tektoncd/pipeline/pkg/apis/pipeline/v1`（`tektonv1.AddToScheme`）强类型读取 `pcp-*` 内活跃 `PipelineRun` / `TaskRun` 与 Tekton Results `v1alpha2` 归档记录，按不可变 `metadata.uid` 去重（实时态优先覆盖同 UID 归档）。Results 客户端携带 Pod ServiceAccount Bearer Token，并从 `tekton_results_ca_path` 或控制面集群 `tekton-pipelines/Secret/tekton-results-tls` 加载 `tls.crt` 严格校验证书（禁止跳过 TLS 验证）；Results 临时不可达时列表设置 `results_degraded=true` 优雅降级。
- `ListPipelineRuns` 取完 Results 的延续页再合并，不按固定页数静默截断。遇到重复游标、读取失败或超时，不把部分归档当完整结果。PaC 的 `refs/heads/main` 与 `main` 在列表和单条查询中统一为 `main`，保留大小写和子路径；筛选 `Main` 不得返回 `main`，`refs/tags/` 不按分支处理。
- `PipelineService` 只提供 `ListPipelines`、`GetPipeline`、`GetStarterPipeline`，执行历史由 `PipelineRunService` 查询。`ListPipelineRuns` 保持轻量不装配 `tasks`；`GetPipelineRun` 同时接受不可变 `uid` 与 `k8s_name`（优先按 `uid` 命中，回退按 `metadata.name` 匹配并优先活跃对象、其次最新 `creationTimestamp`），始终返回规范化 `projects/{project}/pipelineRuns/{uid}` 并按双源装配 `topology_available` 与 `tasks`（基于 `tektonv1.PipelineTask` 的显式 `RunAfter` 与 `tektonv1.PipelineTaskResultRefs` 提取隐式依赖、合并 `TaskRun`/`Pod` 启动诊断、`skippedTasks` 与 `UpstreamFailed`，且输出不泄露 `pcp-*` 命名空间、原始 Pod 名、`ServiceAccount`、`PVC` 与 `step-` 前缀）。
- `WatchPipelineRunLogs`（`GET /v1/devops/{name=projects/*/pipelineRuns/*}:watchLogs`）在 Proto 中必须声明在 `GetPipelineRun` 之前，避免 Kratos `gorilla/mux` 通配符吞噬自定义动词路由；入口复用 Servora 生成的 `openfga.Server` 中间件校验 `project#can_view_devops`，通过 `svrhttp.StreamContext` 与 `svrhttp.NewSSEKeepAlive` 管理长流与保活。活跃态经 `Pods(ns).GetLogs` 按容器序流式分批输出（自动等待容器就绪、遇 `ImagePullBackOff` 等致命等待状态即时结束避免挂起），单步安全截断上限 `8 MiB`；当活跃 `TaskRun`/`Pod` 已被 `TektonPruner` 清理返回 `NotFound` 时无缝回退至 Tekton Results `/logs/{log_uid}` 按 `[step-<name>]`/`[<name>]` 前缀拆流。
- `devops-service` 集群角色 `plateau-devops-orchestrator` 对 `tekton.dev/{pipelineruns,taskruns}`、`pods` 持有 `get/list` 且对 `pods/log` 持有 `get` 只读权限，不读取 PaC `Repository` 或集群事件。分支过滤后返回空列表，不生成跳过记录，不推断未运行原因。

## Zot 动态换票（`internal/zotauth`）

- `GET /v2/token` 通过 HTTP Basic 接受两类主体：`sa_*` 机器账号直连集群内 Identity `/oauth/token`（`grant_type=client_credentials` + `resource=cloud_api_audience`）后验证 `TenantClaims`；个人访问令牌直接校验 `TenantClaims`。
- 仅放行 `scope=repository:<project_id>/<subpath>:<actions>` 形态请求；`pull` 校验 `can_view_devops`，`push`/`delete` 校验 `can_manage_devops`，单次请求内按 `(project_id, action)` 缓存 OpenFGA 检查结果。鉴权未通过的 scope 返回空 `actions: []` 由 Zot 拒绝，认证失败返回 `401 Unauthorized` 与标准 `WWW-Authenticate: Bearer` 响应头，所有响应均带 `Cache-Control: no-store`。

## 控制器调谐（`controller/internal/controller/devops`）

- `RepoConnReconciler` 维护 `devops.plateau.dev/repo-conn` Finalizer：被引用时阻塞删除并写入 `Ready=False (DeletingBlockedInUse)`，引用归零后依次回收 PaC `Repository`、`argocd` 仓库 Secret 与受管凭据 Secret；调谐 PaC `Repository` 时读取所在 `Namespace` 的 `plateau.dev/project-id` 注解（回退标签）并幂等注入 `spec.params: [{name: "plateau_project_id", value: "<project_id>"}]`，供 PaC `custom-console-url-*` 拼装 Console 回跳链接；由于 Tekton PaC 准入 Webhook 会对控制器 ServiceAccount 执行 `SubjectAccessReview`，控制器 ClusterRole 必须保留 `tekton.dev/pipelineruns` 的 `create` 权限。
- `ApplicationReconciler` 维护 `devops.plateau.dev/application` Finalizer：当 `Secret/plateau-registry` 存在且含 `.dockerconfigjson` 时零 RPC 跳过；缺失时读取 Namespace `plateau.dev/project-id` 注解通过 `resourcemanagerv1` 幂等自愈重建；删除应用时默认剥离 Argo CD `resources-finalizer.argocd.argoproj.io` 保留运行态工作负载，存在 `devops.plateau.dev/delete-policy: cascade` 注解时主动附加该 Finalizer 后删除，且始终保留项目共享的 `Secret/plateau-registry` 与 `AppProject`。

## 检查入口

```sh
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./controller/... ./app/devops/service/...
GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./controller/... ./app/devops/service/...
golangci-lint run --concurrency=2 ./controller/... ./app/devops/service/...
```
