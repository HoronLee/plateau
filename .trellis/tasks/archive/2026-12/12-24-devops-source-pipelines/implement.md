# D2 源码与流水线实施计划

[D2 PRD](prd.md) · [技术设计与 API 契约](design.md) · [DevOps 架构规范](../../../../spec/devops/architecture.md) · [DevOps 后端规范](../../../../spec/devops/backend.md)

## 实施顺序总览

按依赖由底向上分为 6 个阶段推进，每阶段完成后先运行本层单测或清单校验，最后在本地 Tilt 集群完成端到端验收。

---

## 阶段 1：内置 `git-clone` 离线固化、控制器本地 CA 同步与 RBAC

### 目标文件
- `just/k8s.just`
- `deploy/k8s/vendor/tekton/tasks/{git-clone.yaml,kustomization.yaml}`
- `deploy/k8s/devops/kustomization.yaml`
- `deploy/k8s/apps/rbac.yaml`、`deploy/k8s/apps/configmap-env.yaml`、`deploy/k8s/apps/devops-service.yaml`
- `deploy/k8s/overlays/local/kustomization.yaml`
- `controller/internal/controller/devops/application_controller.go`、`controller/internal/controller/devops/controllers_test.go`
- `deploy/k8s/controller/rbac/role.yaml`（由 `just controller::manifests` 生成）

### 实施步骤
1. [x] 在 `just/k8s.just`（Unix 与 Windows 两段）追加官方 `tektoncd-catalog/git-clone` `v1.7.1` 拉取逻辑，运行离线拉取生成 `deploy/k8s/vendor/tekton/tasks/git-clone.yaml`，并纳入 `deploy/k8s/devops/kustomization.yaml`（归属 `plateau` 命名空间）。
2. [x] 引入 `trust-manager`（`v0.26.0` 离线固化至 `deploy/k8s/vendor/trust-manager.yaml`）与 `overlays/local/tls.yaml` 中的 `Bundle/plateau-local-root-ca`，按 `plateau.dev/managed-by: plateau` 标签声明式分发本地根 CA；删除 `just k8s::bootstrap` 中的手工拷贝循环，业务控制器不承担 CA 分发。
3. [x] 授予 `devops-service` 列举 `pipelineruns` 的权限并绑定 `tekton-results-readonly`，核实 Results API TLS 信任链。
4. [x] 校验 `operators` 与应用的 `local`、`prod` 四套 overlay，分别确认本地和生产 `git-clone` 的证书参数。

---

## 阶段 2：公开 Proto 契约、私有配置扩展与代码生成

### 目标文件
- `proto/plateau/devops/v1/repo_conn.proto`（新增 `DiscoverRepos`、`SetupRepoWebhook`、`auto_setup_webhook` 与错误码）
- `proto/plateau/devops/v1/pipeline.proto`（`PipelineService`：3 个只读 RPC 与 `PipelineErrorReason`）
- `proto/plateau/devops/v1/pipeline_run.proto`（`PipelineRunService`：2 个只读 RPC 与 `PipelineRunErrorReason`）
- `app/devops/service/internal/conf/devops.proto`
- `app/devops/service/configs/devops.yaml`、`app/devops/service/cmd/server/config_test.go`
- 生成产物：`api/gen/go/plateau/devops/v1/**`、`api/gen/ts/plateau/devops/v1/**`、`app/devops/service/internal/conf/gen/**`、`app/devops/service/internal/assets/openapi.yaml`

### 实施步骤
1. [x] 完成 `repo_conn.proto`、`pipeline.proto`、`pipeline_run.proto` 的查询、选仓及 Webhook 契约。
2. [x] 同步私有配置、默认值、测试与生成产物。
3. [x] `GOWORK=off just gen-check` 在隔离副本中验证 Go、TypeScript、私有配置、Wire 及 OpenAPI 无漂移，Proto 格式、lint 和共享 TypeScript 检查通过。

---

## 阶段 3：多 Git 平台客户端、仓库选仓与自动 Webhook、`.tekton/` 解析与起步示例

### 目标文件
- `app/devops/service/internal/data/git_provider.go`、`git_provider_test.go`
- `app/devops/service/internal/data/repo_conn_repo.go`、`pipeline_repo.go`、`pipeline_repo_test.go`
- `app/devops/service/internal/biz/repo_conn.go`、`pipeline.go`、`pipeline_test.go`
- `app/devops/service/internal/service/repo_conn.go`、`pipeline.go`、`pipeline_test.go`

### 实施步骤
1. [x] 完成 Git Provider 的内外网分流、列仓、Webhook 和目录读取及错误处理。
2. [x] 完成 `DiscoverRepos`、`SetupRepoWebhook`，覆盖复用令牌时的目标校验、连接冲突与受管凭据保护。
3. [x] 完成多文档 YAML 解析、触发条件展示与 Monorepo 归属。
4. [x] 完成 `ListPipelines`、`GetPipeline` 与 `GetStarterPipeline` 两种起步预设及测试。

---

## 阶段 4：活跃 K8s CR + Tekton Results 合并器与 Wire 装配

### 目标文件
- `app/devops/service/internal/data/pipeline_run_repo.go`、`pipeline_run_repo_test.go`
- `app/devops/service/internal/data/tekton_results.go`、`tekton_results_test.go`
- `app/devops/service/internal/biz/pipeline_run.go`、`pipeline_run_test.go`
- `app/devops/service/internal/service/pipeline_run.go`、`pipeline_run_test.go`
- `app/devops/service/internal/server/{http.go,grpc.go}`、`cmd/server/{wire.go,wire_gen.go}`

### 实施步骤
1. [x] 完成 Results `v1alpha2` 和实时 `PipelineRun` 读取，覆盖多页及游标异常降级。
2. [x] 按 UID 合并记录，支持状态、时间、分支和提交等筛选与分页。
3. [x] 完成 HTTP、gRPC 和 Wire 装配，DevOps 服务与控制器竞态测试通过。

---

## 阶段 5：Console 项目和应用导航

### 目标文件
- `app/console/web/src/modules/{registry.ts,registry.test.ts}`、`src/components/shell/`
- `app/console/web/src/features/devops/{api.ts,model.ts,model.test.ts}`
- `app/console/web/src/features/devops/components/`（表单、应用切换器、部署目标、定义与执行记录）
- `app/console/web/src/routes/_console/projects/$projectId/devops/`（应用、执行记录、设置与应用内路由）
- `app/console/web/src/routeTree.gen.ts`

### 实施步骤
1. [x] 完成项目与应用导航、侧栏底部「设置」、移动菜单及命令面板。
2. [x] 接入选仓、Webhook、定义与历史查询，补充模型测试。
3. [x] 应用创建页就地连接仓库、回填指定字段，设置页管理共享连接。
4. [x] 项目执行记录与应用流水线共用历史视图，按需查看定义、起步示例和源码。
5. [x] 验证应用切换、仅部署应用回概览、前进后退、移动页面及只读保护。
6. [x] Web 检查分阶段完成，最终 Console lint、类型检查、73 个测试与 `just web::build` 通过。

---

## 阶段 6：本地 Tilt 集群端到端验收与全量门禁

### 端到端验证场景
1. **免手工配 Webhook 与起步构建开箱验证**：在 Console 添加 Forgejo 仓库连接时输入 PAT、点击「读取仓库」下拉点选仓库并勾选自动配置 Webhook，核验远端 Forgejo 自动创建指向 PaC 的 Webhook 且受管 Secret 自动写入密钥；随后获取 `hello-app` 起步 `.tekton/` YAML 提交至仓库，核验 `ConfigMap/plateau-local-root-ca` 自动存在、`git-clone` 离线拉码、`buildkit-oci` 推送镜像至 Zot，Console 流水线页展示 `.tekton/` 定义、原文 YAML、Commit 链接与 `SUCCEEDED` 执行记录。
2. **Monorepo 双应用按路径独立触发**：在同一 Forgejo 仓库下绑定两个子目录应用并提交各自 `.tekton/` 文件，分别改动子目录验证互不干扰触发与 Console 按应用准确过滤。
3. **分支空态与 YAML 异常**：推送不符合规则的分支，验证筛选后显示「未发现对应的执行记录」；无效 YAML 仅在对应定义上标记解析异常，不影响其他定义或历史记录。
4. **归档回查与权限校验**：删除集群内已完成 `PipelineRun` 模拟 `TektonPruner` 清理后，刷新 Console 验证仍可按原 UID 从 Tekton Results 展示该记录；验证无权限成员访问返回 `403`。
5. **导航与创建**：在无连接的项目中新建应用并就地连接仓库，核实草稿与回填；分别验证仅构建、仅部署、同时启用两项的切换，确认项目记录页不请求定义，应用页无第二个应用筛选器。

### 2026-12-24 本地验收记录

- 通过真实 Identity、ResourceManager、Console 和私有 Forgejo 仓库建立独立项目。凭令牌选仓后，两个应用共用一个连接、一个 PaC Repository 和一个 Webhook。重复连接 ID、URL 均返回 409，已有 Webhook 未变化，保存的凭据仍可选仓；跨站复用令牌返回 400。
- 直接提交两份平台生成的 `.tekton/` 起步定义。仅修改 `apps/api`（`ee36863e`）只触发 `api-push-4ddx6`，仅修改 `apps/worker`（`20b124c9`）只触发 `worker-push-cjstm`。两次均成功推送 Zot；项目显示两条，按应用切换各一条，原始 YAML、文件 Git 链接及提交 `e6f85121` 一致。
- 删除本次测试生成的 API 运行后，列表和单条按原 UID `9c08f2ee-d5f2-4b6b-b59a-ec6f1ee5dda1` 回查 `ARCHIVED`，Worker 保留 `LIVE`。`main` 和 `refs/heads/main` 各返回两条，`Main` 零条。另验缺目录、未知引用、后续 YAML 文档解析失败与正常文件并存。
- 使用同一有效查看者令牌，五项 CI 查询（定义列表、单条、起步模板、执行列表、单条）撤权前全部 200，移除角色后首次请求全部 403，复授权后全部恢复 200；独立项目软删前后同样从 200 变为 403。原项目和用户未参与权限变更。测试资源已按平台生命周期回收。
- 交接记录包括全仓 Go 构建、竞态、lint 和 Web lint、测试。最终变更重新覆盖 DevOps、控制器与 Console，另校验共享生成产物、Kustomize、OpenFGA、全 Web 构建和 GitNexus。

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
- **回退**：`RepoConn` 与应用的 `connRef`、`artifact.repo` 是跨层契约。旧集群升级先备份连接和应用、迁移引用并复用原 Secret；确认新控制器调谐就绪后再移除旧资源。回退必须同时恢复对象与 CRD、服务端和客户端。
