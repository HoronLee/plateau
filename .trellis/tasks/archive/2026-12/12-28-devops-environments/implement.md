# D5 项目环境与 Argo CD 租户隔离分阶段实施计划

[D5 PRD](prd.md) · [技术设计与状态机](design.md) · [DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序)

> **实施纪律**：修改任何已有函数或类型前必须先执行 GitNexus 上游 `impact` 分析；所有 Go 编译测试显式设置 `GOMAXPROCS=4 GOMEMLIMIT=4GiB`，`golangci-lint` 加 `--concurrency=2`，最终门禁在 `GOWORK=off` 与 `CGO_ENABLED=0` 下校验；严禁执行 `just dev-reset` 或破坏已有 Tilt 集群数据。

## Stage 1：`infra/k8s` 子作用域命名空间、Identity OIDC `groups` 与 Argo CD 清单清理

- [x] **1.1 检查并恢复 `infra/k8s/namespace.go` 工作区预存改动**：先用 `git diff infra/k8s/namespace.go` 核实本地未暂存差异（`ObjectMeta` 字段），确认并清理后再在干净基础上实施。
- [x] **1.2 精简并扩展 `infra/k8s` 业务中立命名空间能力**：
  - 先通过 GitNexus `impact` 分析既有 `WorkloadNamespaceName` 与 `EnsureWorkloadNamespace` 的上游调用方，在 `infra/k8s/`、`app/cloudrun/`、`app/devops/` 中统一重命名为 `WorkloadNSName` 与 `EnsureWorkloadNS`。
  - 在 `infra/k8s/secret.go` 新增 `MetadataKeyProduct`（`plateau.dev/product`）与 `MetadataKeyScope`（`plateau.dev/scope`）。
  - 在 `infra/k8s/namespace.go` 新增 `ScopedWorkloadNSName(projectID, product, scope)`、`Pool.EnsureScopedWorkloadNS` 与 `Pool.DeleteScopedWorkloadNS`（删除前强校验 `managed-by=plateau` 及三项归属 Annotation）。
  - 在 `infra/k8s/pool.go` 新增 `Pool.IsInCluster(locationID, product)`。
  - 在 `infra/k8s/` 补充完整单元测试（确定性 20 字符哈希、与 `WorkloadNSName` 零碰撞、归属冲突拒绝创建/删除、本地与远端 `IsInCluster` 判定）。
- [x] **1.3 Identity OIDC 按需签发 `groups` claim**：
  - `app/identity/service/internal/conf/identity_oidc.proto` & `configs/oidc.yaml`：在静态 `OAuthClient` 下新增 `repeated GroupMapping group_mappings`（`resource_type`、`relations`、`first_match`），在 `argocd` 下声明 `project` 资源的 `can_manage_devops` / `can_view_devops`（`first_match: true`）。
  - `app/identity/service/internal/oidc/{contracts,provider,op_client,storage,claims,providers}.go`：新增 `ScopeGroups = "groups"` 纳入受支持 scope 与 discovery claims，限制 `groups` 仅允许 `trusted == true` 客户端申请并排除外部 `newCIMDClient`，通过可选 `WithGroupsResolver` 注入 `biz.OIDCGroupsResolver` 保持协议层零 OpenFGA 与零业务依赖。
  - `security/authz/openfga/authz.go` & `app/identity/service/internal/data/oidc_groups.go`：提供共享 `openfga.RelationGroup` 格式化函数与配置驱动的 `NewGroupsResolver`（按 `client_id` 调 `ListAllowed` 投影 `<resource_type>:<resource_id>:<relation>`），并在 `cmd/server/config_test.go` 校验 `oidc.yaml` 引用关系全部存在于 `manifests/openfga/*.fga`。
- [x] **1.4 清理 Argo CD 静态演示清单并校验 Kustomize**：
  - 更新 `deploy/k8s/devops/argocd.yaml`（请求 `groups` scope、`spec.rbac.scopes: "[groups, sub, email]"`、删除 `role:demo-*` 与 `AppProject/demo`）。
  - 更新 `deploy/k8s/overlays/local/kustomization.yaml`（仅保留 `g, admin@plateau.local, role:admin`）。
  - 更新 `deploy/k8s/overlays/prod/kustomization.yaml`（移除针对 `AppProject/demo` 的 patch）。
  - 运行 `just k8s::validate` 验证 `local` 与 `prod` 两个 overlay 均渲染通过。

## Stage 2：Protobuf 契约、CRD 模型与 DevOps 多控制器调谐

- [x] **2.1 更新公开 Protobuf 契约并重新生成代码**：
  - 新增 `proto/plateau/devops/v1/env.proto`（`EnvService`、`Env` 无 `tier`、`location` 标 `IMMUTABLE`、`EnvErrorReason`）。
  - 破坏性精简 `proto/plateau/devops/v1/application.proto`（`APPLICATION_ERROR_REASON_ENV_NOT_FOUND`、`DeliveryTarget.env` 移除 `location`、`DeliveryTargetStatus` 增补 `env_display_name`/`location`/`target_namespace`）。
  - 运行 `just fmt-proto-check && just lint-proto && just gen && just api-ts-check`。
- [x] **2.2 新增 `Env` CRD、精简 `Application` CRD 并刷新清单**：
  - 新增 `controller/api/devops/v1alpha1/env_types.go`（`EnvSpec` 仅含 `DisplayName` + CEL 不可变 `Location`；`EnvStatus` 仅含 `ObservedGeneration`、`Conditions`、`TargetNamespace`、`ReferencedBy`，不含 `ClusterServer`）。
  - 更新 `controller/api/devops/v1alpha1/application_types.go`（`DeliveryTarget.Env` 移除 `Location`、`DeliveryTargetStatus.Env`）。
  - 在 `controller/` 中补齐 `namespaces` 的 `create;update;patch;delete` 与 `envs{,/status,/finalizers}` RBAC kubebuilder 标记，执行 `just controller::generate && just controller::manifests`。
- [x] **2.3 实现三个协同控制器与 `envtest` 套件**：
  - 新增 `controller/internal/controller/devops/cluster_secret_controller.go`（`ClusterSecretReconciler` 1:1 投影远端 `devops` 集群为 `argocd/Secret/cluster-<location>`，撤销或删除时清理）。
  - 新增 `controller/internal/controller/devops/env_controller.go`（`EnvReconciler`：校验集群可用性与认证可移植性、初始化 20 字符环境命名空间与 `Secret/plateau-registry` 自愈、统计 `referencedBy`、Finalizer 拦截在用删除、空环境删除回收专属命名空间）。
  - 将 `application_controller.go` 重构重命名为 `controller/internal/controller/devops/app_controller.go`（`AppReconciler`），抽离共享 `syncProjectAppProject` 写入 `sourceRepos`、`destinations` 与「顶层受管只读、子资源排障放行」双角色 `roles`（`viewer` 仅 `get`/`logs`；`editor` 含 `sync`/`action/*`/`override`/`update/*`/`delete/*`，不含顶层 `create/update/delete`）。
  - 在 `controller/cmd/main.go` 装配 `*k8s.Pool` 并注册 4 个 DevOps Reconciler。
  - 编写并运行 `just controller::test` 覆盖 `ClusterSecretReconciler`、`EnvReconciler`、`AppReconciler` 与 `AppProject` 策略、不可达集群拒绝回退及引用保护删除场景。

## Stage 3：`app/devops/service` 业务实现与 RBAC 接入

- [x] **3.1 实现 `EnvService` 全链路**：
  - 新增 `app/devops/service/internal/data/env_repo.go`（基于 `k8scrud`、`ResourceMapper`、`SpecMapper`、`slicecrud`，默认 `create_time asc, name asc` 排序，删除前检查 `Application` 引用返回 `409 IN_USE`）。
  - 新增 `app/devops/service/internal/biz/env.go`（`ResourcePlan`、DNS-1123 校验、`location` 启用检查、`IMMUTABLE` 校验）与 `app/devops/service/internal/service/env.go`。
  - 在 `app/devops/service/internal/server/{grpc,http}.go` 与 `cmd/server/wire.go` 注册 `EnvService`，运行 `just service::devops::wire`。
- [x] **3.2 迁移 `ApplicationService` 并补齐 ServiceAccount RBAC**：
  - 更新 `app/devops/service/internal/biz/application*.go`、`internal/data/application_repo.go` 与单测：强校验 `DeliveryTarget.env` 存在（不存在返回 `404`）且唯一，在 `DeliveryTargetStatus` 聚合回显 `Env` 显示名称、地域与命名空间。
  - 更新 `deploy/k8s/apps/rbac.yaml`，为 `devops-service` 授予 `devops.plateau.dev/envs` 权限。
  - 运行 `GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./infra/k8s/... ./app/identity/... ./app/devops/... ./controller/...`。

## Stage 4：Console 前端环境管理页与应用表单联动

- [x] **4.1 模块侧栏与项目「环境」管理页**：
  - 更新 `app/console/web/src/modules/registry.ts` 与 `registry.test.ts`，在「制品」后新增「环境」菜单项（`/projects/$projectId/devops/environments`）。
  - 新增 DevOps 环境数据钩子（`useEnvs` / `useCreateEnv` / `useUpdateEnv` / `useDeleteEnv`）与 `src/features/devops/components/env-dialogs.tsx`（3 字段新建弹窗、仅改显示名编辑弹窗、引用保护与命名空间清理提示删除弹窗）。
  - 新增路由 `src/routes/_console/projects/$projectId/devops/environments.index.tsx`（单一核心名词表头 `环境 / 地域 / 应用 / 状态`，`应用` 列仅展示整数计数，无「XX与XX」并列词）。
- [x] **4.2 应用表单、概览与部署页升级**：
  - 更新 `application-form.tsx`：移除 `location`，切换为 `EnvField` 下拉选择 + 原地「新建环境」弹窗回调（保留草稿，防重复选同环境）。
  - 更新 `applications.$applicationId.overview.tsx` 与 `applications.$applicationId.deployments.tsx`：展示环境显示名称、地域、工作负载命名空间与紧凑 `↗` Argo CD 外链图标。
  - 补充前端单测并执行 `just web::lint && just web::test && just web::build`。

## Stage 5：本地 Tilt 全链路验收、规范沉淀与门禁检查

- [x] **5.1 本地集群端到端验证**：
  - 复用现有 Tilt 集群（不执行 `just dev-reset`），通过 Console 创建空环境 `dev` 与 `prod`（均指向 `local`），核实各自派生独立 20 字符 `pcp-*` 工作负载命名空间与 `Secret/plateau-registry`；测试原地弹窗新建环境不丢草稿、引用中删除被 `409 IN_USE` 拦截、解绑后删除空环境自动回收目标命名空间。
  - 使用普通项目 `viewer`、`editor` 与无权成员账号实际通过 OIDC 登录 `https://argocd.plateau.localhost`，验证跨项目严格不可见、`viewer` 仅读、`editor` 可 `Sync`/`Restart`/修改删除子资源（`update/*`/`delete/*`）且修改或删除顶层 `Application` CR 被拒绝；确认 `console` 令牌不含 `groups` claim。
- [x] **5.2 同步规范文档与执行完整门禁**：
  - 更新 `.trellis/spec/devops/{architecture,backend}.md`、`.trellis/spec/console/frontend.md` 等受影响规范。
  - 执行 `GOWORK=off just gen-check`、`just k8s::validate`、`just controller::test`、`GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./...`、`GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./...`、`golangci-lint run --concurrency=2`、`just web::lint`、`just web::test`、`just web::build`。
  - 运行 GitNexus `detect-changes` 确认变更范围完整无遗漏，完成验收报告等待用户确认提交与归档。
