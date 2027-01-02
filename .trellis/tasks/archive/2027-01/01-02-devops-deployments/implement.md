# D6 部署详情与资源运行排障实施计划

[D6 PRD](prd.md) · [技术与页面设计](design.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 前端规范](../../spec/console/frontend.md)

## 1. 实施前置规范与 GitNexus 分析清单

- **规范预读**：动手编辑对应层代码前按 `trellis-before-dev` 核对 `implement.jsonl` 所列规范文件。
- **修改既有符号前必跑 GitNexus 上游影响分析**（严禁用 `grep` 替代图分析，遇 `UNKNOWN` 必须补文本检索二次确认）：
  1. 修改 `app/devops/service/internal/data/pipeline_run_logs.go` 抽离 `StreamPodLogs` 前：执行 `impact` 分析并确认 `pipeline_run_logs_test.go` 覆盖；
  2. 修改 `controller/internal/controller/devops/unstructured_helpers.go` 复用 `ArgoApplicationName`、`app/devops/service` 依赖装配及 `app/console/web/src/features/devops/` 前，逐个对目标文件/符号运行 `impact`。
- **本机资源限制**：单仓校验附加 `GOWORK=off`（与本地未发版 `../servora` 双仓联调时启用父目录 `go.work`），Go 编译与单测固定限制 `GOMAXPROCS=4 GOMEMLIMIT=4GiB`，`golangci-lint` 固定附加 `--concurrency=2`。

---

## 2. 分阶段实施步骤

### 阶段 A：公开 Proto 契约与生成产物（`proto/plateau/devops/v1/` & `api/`）

1. 新建 `proto/plateau/devops/v1/deployment.proto`：
   - 定义 `DeploymentService`（按 `ListDeployments` → `WatchDeploymentLogs` → `InspectDeploymentResource` → `GetDeployment` 顺序排列，防止通配路径吞噬自定义动词）；
   - 定义 `DeploymentErrorReason`、`DeploymentSyncState`、`DeploymentHealthState`、`Deployment`、`DeploymentResource`、`DeploymentHistoryEntry`、`DeploymentResourceEvent` 及各请求/响应消息。
2. 执行生成与契约校验：
   ```bash
   just fmt-proto-check && just lint-proto && GOWORK=off just gen && just api-ts-check && GOWORK=off just gen-check
   ```

### 阶段 B：下沉平台共享 Pod 容器日志流（`infra/k8s/` & `pipeline_run_logs.go`）

1. 新建 `infra/k8s/pod_logs.go` 与 `infra/k8s/pod_logs_test.go`：提供无业务耦合的 `StreamPodLogs` 与超 64 KiB 单行读取 `ReadLineUnbounded`。
2. 重构 `app/devops/service/internal/data/pipeline_run_logs.go` 委托 `k8s.StreamPodLogs`，验证 D3 日志零回归：
   ```bash
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./infra/k8s/... ./app/devops/service/internal/data/...
   ```

### 阶段 C：Argo CD 服务身份放权与 `app/devops/service` 轻量 `argocd-server` 适配

1. **Identity OIDC 受众与 Argo CD 原生 RBAC 放权**（零新增 K8s 工作负载 RBAC）：
   - 在 `app/identity/service/configs/oidc.yaml` 为 `client_id: devops` 的 `audiences` 增加 `argocd`（同步更新 `app/identity/service/cmd/server/config_test.go`）；
   - 在 `deploy/k8s/devops/argocd.yaml` 的 `spec.rbac` 增加 `policy: "g, devops, role:admin"`（保持普通用户 `defaultPolicy: ""` 与 `AppProject` 隔离不变）；
   - 执行 `just k8s::validate` 核验 `local` 与 `prod` 双 overlay 渲染通过。
2. **出站 HTTP 传输与 OIDC `client_credentials` 配置**：
   - 在 `../servora/transport/client/http` 补充支持完整客户端中间件链与首包 `ResponseHeaderTimeout` 的 `InvokeStream` 流式调用，并在 `../servora/crud/slice` 补充面向 `proto.Message` 的 `BindProto` / `FilterOrderProtoFields` / `FilterProtoFields` / `OrderProtoFields` / `ProtoCursorKey`；
   - 在 `app/devops/service/internal/conf/devops.proto` 增加中文注释的 `argocd_internal_url`（默认 `http://argocd-server.argocd.svc.cluster.local`），新增 `app/devops/service/configs/oidc_client.yaml`（复用已有 `IDENTITY_DEVOPS_CLIENT_SECRET`），执行 `just conf` 并在 `cmd/server/{main.go,wire.go,config_test.go}` 扫描装配 `*oidcv1.OIDCClient`。
3. **轻量 `argocd-server` 客户端与部署仓储（`internal/data/`、`internal/biz/`、`internal/service/`）**：
   - 新增 `internal/data/argocd_client.go`：封装 `ListApplications`、`GetApplication`、`GetResourceTree`、`GetResource`、`ListResourceEvents`、`StreamPodLogs` 6 个薄方法；
   - 新增 `internal/data/deployment_repo.go`：只读核验 `ns.DevOps.Get` 与 Argo `Application` 的 `owner-uid` / `env-uid` 归属，将 `ApplicationTree` 拓扑展开为树形先序 `DeploymentResource`，在 `InspectDeploymentResource` 与 `WatchDeploymentLogs` 前强制核验目标资源或 `Pod` 位于当前应用的资源树中（防同 `pdod-*` 空间跨应用串读），清洗 `managedFields` 并做 `Secret` 脱敏断言；
   - 新增 `internal/biz/deployment.go`、`internal/service/deployment.go`，注册入 `internal/server/{http,grpc}.go` 并执行 `just service::devops::wire`；
   - 新增 `deployment_repo_test.go` 与 `service/deployment_test.go`（覆盖树形层级展开、受禁资源同步失败、同 `pdod-*` 双应用防越权串读、`Secret` 脱敏、崩溃容器 `previous` 日志流、`argocd-server` 异常降级以及 `:watchLogs` / `:inspectResource` 路由顺序与 OpenFGA 鉴权）。
4. 阶段校验：
   ```bash
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB CGO_ENABLED=0 go build ./... && \
   GOWORK=off GOMAXPROCS=4 GOMEMLIMIT=4GiB go test -race -count=1 ./security/oidc/... ./app/identity/service/cmd/server/... ./app/devops/service/... && \
   golangci-lint run --concurrency=2 ./infra/k8s/... ./security/oidc/... ./app/devops/service/...
   ```

### 阶段 D：Console 前端页面、三合一抽屉与单测（`app/console/web`）

1. **API 客户端与状态映射模型**：
   - 在 `src/features/devops/api.ts` 新增 `useDeployments`、`useDeployment`、`useDeploymentResourceInspect`（自适应 `5s / 15s` 轮询，`refetchIntervalInBackground: false`）；
   - 新增 `src/features/devops/deployment-status.ts` 与 `deployment-status.test.ts`；
   - 新增 `src/features/devops/use-deployment-logs.ts`（`requestAnimationFrame` 合帧环形缓冲，上限 `5,000` 行）。
2. **组件与页面路由（严格对齐原型 v7 `khyr3mveq6nwu3vd3gndfq6dxq`）**：
   - 新增 `components/manifest-snippet-dialog.tsx`、`components/deployment-resource-drawer.tsx`、`components/deployment-detail.tsx`；
   - 升级 `components/application-form.tsx`（并排 `交付方式` 卡片 + `清单目录` 旁 `清单示例` 按钮）；
   - 升级 `environments.index.tsx` 并新增 `environments.$envId.tsx`；
   - 将 `applications.$applicationId.deployments.tsx` 拆分为 `applications.$applicationId.deployments.index.tsx` 与 `applications.$applicationId.deployments.$envId.tsx`；
   - 升级 `applications.$applicationId.overview.tsx` 底部环境状态与点击跳转。
3. 前端门禁校验：
   ```bash
   just web::console::lint && just web::console::test && just web::console::build
   ```

### 阶段 E：本地集群端到端实证验收与全仓质量门禁

1. 通过本地集群与 `agent-browser` 实测双入口跳转、单一 `状态` 列、`制品`、`资源` 层级展开、`日志 / 事件 / 清单` 抽屉、同环境双应用跨 Pod 访问拦截（`404`）及 `清单示例` 部署体验。
2. 遵循 `trellis-update-spec` 同步更新 `.trellis/spec/devops/`、`.trellis/spec/plateau/infra/k8s.md` 与 `.trellis/spec/console/frontend.md`，运行全仓门禁与完整 GitNexus `detect-changes`。

---

## 3. 高风险文件与回退点

- `app/devops/service/internal/data/pipeline_run_logs.go`：抽离共享 `infra/k8s.StreamPodLogs` 时保持 Tekton Results S3 回退分支原封不动，以 `pipeline_run_logs_test.go` 作为回归护栏。
- `app/devops/service/internal/data/deployment_repo.go`：调用 `argocd-server` 单资源与日志端点前必须核验目标资源在当前应用的资源树/受管列表中，并对 `Secret` 对象的 `.data` / `.stringData` 明文遮蔽写死单测断言。
- `proto/plateau/devops/v1/deployment.proto`：`:watchLogs` 与 `:inspectResource` 必须在 `GetDeployment` 之前，由 `service/deployment_test.go` 锁定 HTTP 路由优先级。
