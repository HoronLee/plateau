# D2 源码与流水线实施计划

[D2 PRD](prd.md) · [技术设计与 API 契约](design.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md)

## 实施顺序总览

按依赖由底向上分为 6 个阶段推进，每阶段完成后先运行本层单测或清单校验，最后在本地 Tilt 集群完成端到端验收。

---

## 阶段 1：内置 `git-clone` 离线固化、控制器本地 CA 同步与 RBAC

### 目标文件
- `just/k8s.just`
- `deploy/k8s/vendor/tekton/git-clone.yaml`
- `deploy/k8s/devops/kustomization.yaml`
- `deploy/k8s/apps/rbac.yaml`、`deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/apps/devops-service.yaml`
- `deploy/k8s/overlays/local/kustomization.yaml`
- `controller/internal/controller/devops/application_controller.go`、`controller/internal/controller/devops/controllers_test.go`
- `deploy/k8s/controller/rbac/role.yaml`（由 `just controller::manifests` 生成）

### 实施步骤
1. [ ] 在 `just/k8s.just`（Unix 与 Windows 两段）追加官方 `tektoncd/catalog` `task/git-clone/0.10/git-clone.yaml` 拉取逻辑，运行离线拉取生成 `deploy/k8s/vendor/tekton/git-clone.yaml`，并纳入 `deploy/k8s/devops/kustomization.yaml`（归属 `plateau` 命名空间）。
2. [ ] 在 `ApplicationReconciler` 增加 `ControlPlaneNamespace` 字段与 `reconcileLocalRootCAConfigMap`：存在 `plateau/plateau-local-root-ca` 时幂等同步至 `app.Namespace`，缺失时跳过；补充 `configmaps` kubebuilder RBAC 标记并运行 `just controller::manifests` 与 `just controller::test`（在 `controllers_test.go` 增加本地 CA 同步与无源 CA 跳过用例）。
3. [ ] 更新 `deploy/k8s/apps/rbac.yaml`，为 `devops-service` 增加 `repositories` / `pipelineruns` / `taskruns` / `events` 只读权限及 `tekton-results-readonly` 绑定；核查集群内 `tekton-results-api-service` TLS 证书来源并在 `deploy/k8s/apps/devops-service.yaml` 与 `overlays/local` 配齐证书挂载与 `SSL_CERT_DIR`。
4. [ ] 运行 `just k8s::validate` 确认 `operators` 与 `local`/`prod` 四套 overlay 全部渲染通过。

---

## 阶段 2：公开 Proto 契约、私有配置扩展与代码生成

### 目标文件
- `proto/plateau/devops/v1/repo_connection.proto`（新增 `DiscoverRepos`、`SetupRepoWebhook`、`auto_setup_webhook` 与错误码）
- `proto/plateau/devops/v1/pipeline.proto`
- `proto/plateau/devops/v1/pipeline_run.proto`
- `app/devops/service/internal/conf/devops.proto`
- `app/devops/service/configs/devops.yaml`、`app/devops/service/cmd/server/config_test.go`
- 生成产物：`api/gen/go/plateau/devops/v1/**`、`api/gen/ts/plateau/devops/v1/**`、`app/devops/service/internal/conf/gen/**`、`app/devops/service/internal/assets/openapi.yaml`

### 实施步骤
1. [ ] 按 `design.md` 扩展 `repo_connection.proto` 并编写 `proto/plateau/devops/v1/pipeline.proto`（`PipelineService`：4 个只读 RPC 与 `PipelineErrorReason`）和 `proto/plateau/devops/v1/pipeline_run.proto`（`PipelineRunService`：2 个只读 RPC 与 `PipelineRunErrorReason`）。
2. [ ] 在 `app/devops/service/internal/conf/devops.proto`（全中文注释）增加 `forgejo_internal_url`、`pac_public_webhook_url`、`tekton_results_url` 与可选 `tekton_results_ca_path`，同步默认配置至 `configs/devops.yaml` 并补全 `cmd/server/config_test.go` 断言。
3. [ ] 执行 `GOWORK=off just gen`、`just fmt-proto-check`、`just lint-proto`、`just api-ts-check` 与 `just conf`，确认生成产物与 OpenAPI 文档无误。

---

## 阶段 3：多 Git 平台客户端、仓库选仓与自动 Webhook、`.tekton/` 解析与起步示例

### 目标文件
- `app/devops/service/internal/data/git_provider.go`、`git_provider_test.go`
- `app/devops/service/internal/data/repo_connection_repo.go`、`pipeline_repo.go`、`pipeline_repo_test.go`
- `app/devops/service/internal/biz/repo_connection.go`、`pipeline.go`、`pipeline_test.go`
- `app/devops/service/internal/service/repo_connection.go`、`pipeline.go`、`pipeline_test.go`

### 实施步骤
1. [ ] 实现共享 `GitProviderClient`（`internal/data/git_provider.go`）：区分内建 Forgejo（走 `forgejo_internal_url`）与外部自定义主机（经 `security/safehttp` 防 SSRF），实现 `forgejo`/`gitea`、`github`、`gitlab` 三类适配（`ListAccessibleRepos`、`EnsureWebhook`、默认分支与 `.tekton/` 目录/文件内容读取）及 `generic` 显式降级，覆盖 `httptest` 单测（含认证失败、404 无 `.tekton/` 目录、Webhook 幂等创建与更新、SSRF 拦截）。
2. [ ] 扩展 `RepoConnectionUsecase` / `RepoConnectionService` 实现 `DiscoverRepos`、`SetupRepoWebhook` 及创建/更新时的 `auto_setup_webhook`（自动生成 32 字节随机 `webhook_secret` 写入受管 Secret 并同步至远端 Webhook，外部仓库缺少 `pac_public_webhook_url` 时返回明确提示），补充单测。
3. [ ] 实现 `pipeline_repo.go` 与 PaC `.tekton/*.{yaml,yml}` 解析器（处理多文档 YAML、数组/单值注解、CEL 原文保留与语法报错容错）及 Monorepo 归属规则（显式应用标签优先 -> `context_dir` 与 `on-path-change` 交集 -> 仓库共享标记）。
4. [ ] 实现 `PipelineUsecase` 与 `PipelineService` 全部 4 个 RPC（`ListPipelines` 含 AIP-159 `repoConnections/-` 通配与 `application_id`/`ref`/`include_raw_yaml`、`GetPipeline`、`GetStarterPipeline` 支持 `MAIN_BUILD_PUSH` 与 `PULL_REQUEST_CHECK` 预设、`ListRepoTriggerDiagnostics`），编写完备单测。

---

## 阶段 4：活跃 K8s CR + Tekton Results 合并器、上游诊断与 Wire 装配

### 目标文件
- `app/devops/service/internal/data/pipeline_run_repo.go`、`pipeline_run_repo_test.go`
- `app/devops/service/internal/data/tekton_results.go`、`tekton_results_test.go`
- `app/devops/service/internal/biz/pipeline_run.go`、`pipeline_run_test.go`
- `app/devops/service/internal/service/pipeline_run.go`、`pipeline_run_test.go`
- `app/devops/service/internal/server/{http.go,grpc.go}`、`cmd/server/{wire.go,wire_gen.go}`

### 实施步骤
1. [ ] 实现 Tekton Results `v1alpha2` REST 只读客户端（SA Token 读取、TLS 配置、Record Base64 JSON 解码、降级标志处理）与 K8s `unstructured` 读取器（`PipelineRun`、`PaC Repository`、`corev1.Event`）。
2. [ ] 实现按不可变 `metadata.uid` 去重合并逻辑（实时 K8s 优先，归档 Results 补位）、状态/耗时/Commit/PR 元数据归一化、应用归属推导，以及基于 `corecrud.ResourcePlan` + `slicecrud.List` 的便捷字段与 AIP-160 组合筛选分页。
3. [ ] 实现 PaC `Repository` K8s `Event` 分类提取器（`NO_MATCH` / `PENDING_APPROVAL` / `PARSE_OR_CREATE_ERROR` / `PROVIDER_ERROR` / `INFO`），确保无证据时不伪造诊断原因。
4. [ ] 在 `http.go`、`grpc.go` 与 `wire.go` 注册 `PipelineService` 与 `PipelineRunService`，执行 `just wire` 并跑通 `app/devops/service/...` 全量单测（`-race`）。

---

## 阶段 5：Console 类 GitHub Actions 单页「流水线」视图与应用联动

### 目标文件
- `app/console/web/src/modules/registry.ts`、`registry.test.ts`
- `app/console/web/src/features/devops/{api.ts,model.ts,model.test.ts}`
- `app/console/web/src/features/devops/components/{repo-connection-dialogs.tsx,pipeline-yaml-dialog.tsx,starter-pipeline-panel.tsx}`
- `app/console/web/src/routes/_console/projects/$projectId/devops/{repositories.tsx,pipelines.tsx,index.tsx,applications.$applicationId.tsx}`
- `app/console/web/src/routeTree.gen.ts`

### 实施步骤
1. [ ] 更新 `registry.ts` 将 `持续集成 CI` 菜单收整为「流水线」（指向 `/projects/$projectId/devops/pipelines`）与「制品」（禁用占位），更新 `registry.test.ts`。
2. [ ] 在 `features/devops/api.ts` 与 `model.ts` 增加 `discoverRepos`、`setupRepoWebhook`、`usePipelines`、`usePipeline`、`useStarterPipeline`、`useRepoTriggerDiagnostics`、`usePipelineRuns` 与状态徽章/耗时格式化辅助，补充 `model.test.ts` 单测。
3. [ ] 更新 `repo-connection-dialogs.tsx` 与 `repositories.tsx`，支持填 Token 后一键读取可见仓库下拉点选、新建/编辑时勾选「自动配置仓库 Webhook」以及列表「同步 Webhook」快捷操作。
4. [ ] 实现类 GitHub Actions 单页双栏 `devops/pipelines.tsx`：URL search params 联动应用/流水线/分支/状态筛选，左栏 `.tekton/` 列表与条件挂载的原始 YAML 查看弹窗、空态/随时可打开的起步示例一键复制面板，右栏执行记录列表与上游诊断提示条。
5. [ ] 在 `devops/index.tsx` 与 `devops/applications.$applicationId.tsx` 接入最近一次构建状态摘要与跳转该应用流水线页入口。
6. [ ] 执行 `NUXT_TELEMETRY_DISABLED=1 just web::lint`、`just web::test`、`NUXT_TELEMETRY_DISABLED=1 just web::build` 验证构建与单测全绿。

---

## 阶段 6：本地 Tilt 集群端到端验收与全量门禁

### 端到端验证场景
1. **免手工配 Webhook 与起步构建开箱验证**：在 Console 添加 Forgejo 仓库连接时输入 PAT、点击「读取仓库」下拉点选仓库并勾选自动配置 Webhook，核验远端 Forgejo 自动创建指向 PaC 的 Webhook 且受管 Secret 自动写入密钥；随后获取 `hello-app` 起步 `.tekton/` YAML 提交至仓库，核验 `ConfigMap/plateau-local-root-ca` 自动存在、`git-clone` 离线拉码、`buildkit-oci` 推送镜像至 Zot，Console 流水线页展示 `.tekton/` 定义、原文 YAML、Commit 链接与 `SUCCEEDED` 执行记录。
2. **Monorepo 双应用按路径独立触发**：在同一 Forgejo 仓库下绑定两个子目录应用并提交各自 `.tekton/` 文件，分别改动子目录验证互不干扰触发与 Console 按应用准确过滤。
3. **上游触发诊断与无证据兜底**：推送未匹配分支/Tag 与无效 YAML 测试 PaC 上游 Event 分类展示；对无事件新仓库验证仅提示「未发现对应的执行记录」。
4. **归档回查与权限校验**：删除集群内已完成 `PipelineRun` 模拟 `TektonPruner` 清理后，刷新 Console 验证仍可按原 UID 从 Tekton Results 展示该记录；验证无权限成员访问返回 `403`。

### 最终全量门禁命令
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
提交前执行 GitNexus `detect_changes({scope: "all"})`（确保无 `partial` / `truncated`）并同步更新 `.trellis/spec/devops/` 与 `.trellis/spec/console/` 文档。

## 回退方案

- **集群侧回退**：删除 `deploy/k8s/vendor/tekton/git-clone.yaml` 引用并回退 `rbac.yaml` 增量条目，不影响已有 D0/D1 运行态与任何 PVC 数据；项目命名空间中已同步的 `ConfigMap/plateau-local-root-ca` 保留无害。
- **服务与前端回退**：D2 全为只读 API 与只读视图，不改动已有 `RepoConnection`/`Application` CRD schema，回退对应提交即可完整恢复至 D1 状态。
