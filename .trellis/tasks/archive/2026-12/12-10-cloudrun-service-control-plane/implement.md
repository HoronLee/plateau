# CloudRun 容器服务控制面与实时排障 v1 执行计划（implement.md）

## 1. 有序实施清单

### 阶段一：公开 Protobuf 契约与 OpenFGA 授权模型（契约先行）

- [x] **1.1 定义 `proto/plateau/cloudrun/v1/{location,service,revision}.proto`**
  - 严格对齐 `design.md` §2 的生命周期注解（`protoc-gen-plateau-crud` 单值可写标量/枚举字段显式 `optional` 存在性、`IDENTIFIER` / `REQUIRED` / `OPTIONAL` / `OUTPUT_ONLY` / `INPUT_ONLY`）、日志脱敏 `(redact.v3.value).string = "[REDACTED]"`、`buf.validate` 约束以及 `AuthN` / `AuthZ` / `Audit` 规则。
- [x] **1.2 定义 OpenFGA 模块化授权文件与模型测试**
  - 新建 `manifests/openfga/cloudrun.fga`（`extend type project` 定义 `can_view_cloudrun: can_view` 与 `can_manage_cloudrun: can_edit`），并在 `manifests/openfga/fga.mod` 注册。
  - 新建 `manifests/openfga/cloudrun.fga.yaml` 模型测试，覆盖项目 `viewer`/`editor`/`admin` 权限映射、`viewer` 写拒绝、项目软删读写双拒、组织冻结只读放行且写拒绝。
- [x] **1.3 注册服务构建入口与生成校验**
  - 新建 `app/cloudrun/service/justfile`（声明 `OPENAPI_PROTO_PATHS := "proto/plateau/cloudrun/v1"` 与 `ent: gen-ent`）与 `app/cloudrun/service/internal/assets/assets.go`，并在 `just/services.just` 注册 `mod cloudrun`。
  - 运行 `just fmt-proto-check`、`just lint-proto`、`just api`、`just api-ts-check`、`just openfga-model-test`，确认契约与授权模型一次通过。

### 阶段二：引入最新官方依赖与 Ent `services` 目录表

- [x] **2.1 引入最新稳定版 `knative.dev/serving`（严禁使用旧版固定号）**
  - 在仓库根模块（`GOWORK=off`）通过 `@latest` 引入最新稳定版上游官方 `knative.dev/serving`（以及任何其他确需新增的第三方依赖均必须取 `@latest` 最新稳定发布版），执行 `go mod tidy` 并验证与根 `go.mod` 中 `k8s.io/{api,apimachinery,client-go}` 最新依赖编译兼容、无 CGO 依赖污染。
- [x] **2.2 定义 Ent `Service` 实体并生成 ORM 代码**
  - 新建 `app/cloudrun/service/internal/data/generate.go` 与 `app/cloudrun/service/internal/data/schema/service.go`（表名 `services`，唯一索引 `(project_id, location_id, service_id)`，复合查询索引 `(project_id, create_time)` 与 `(project_id, location_id, create_time)`，硬删除无 `SoftDeleteMixin`）。
  - 运行 `just service::cloudrun::gen-ent` 生成 Ent 代码。

### 阶段三：`app/cloudrun/service` 四层实现（遵循 `service/backend/layout.md` 单层平铺命名）

- [x] **3.1 实现 `internal/biz/` 领域逻辑与校验护栏**
  - 新建 `biz.go`（`ProviderSet`）与 `errors.go`（领域错误映射）。
  - 新建 `service.go`：`ServiceUsecase` 与 `ServiceRepo` 接口，实现最小仅传 `image` 的默认参数补齐、CPU（`"0.5"` 与 `"500m"` 等价）/内存 `resource.ParseQuantity` 上下限校验、保留环境变量（`PORT`、`K_SERVICE`、`K_REVISION`、`K_CONFIGURATION`）拦截、流量百分比总和 100 与 DNS 长度（`service_id <= 30`、`tag <= 15`）校验、`CreateService` 远端失败同步回滚 PG 目录行、`DeleteService` 硬删除幂等编排。
  - 新建 `revision.go`：`RevisionUsecase` 与 `RevisionRepo` 接口，实现历史版本查询、事件查询与日志流参数归一化。
- [x] **3.2 实现 `internal/data/` 存储、Knative 翻译与受管 K8s Secret 编排**
  - 新建 `data.go`：初始化 Ent PostgreSQL 客户端并自动迁移 `services` 表，注入 `*k8s.Pool` 与官方 `knative.dev/serving/pkg/client/clientset/versioned` 客户端获取逻辑。
  - 新建 `service.go`：PG `services` 表 CRUD、`entcrud.ListFields` + `entcrud.List` 游标分页（含 `locations/-` 跨地域查询与游标作用域指纹）、按地域并发扇出富化 Knative 实时状态与单地域失联优雅降级 `ClusterUnavailable` `Condition`。
  - 新建 `service_knative.go`：Protobuf 请求 ↔ 官方 `servingv1.Service` 双向翻译（固定容器名 `"user-container"`、端口协议名 `"http1"`/`"h2c"`、`cluster-local` 可见性标签、`KPA` `min-scale`/`max-scale` 注解、K8s API 错误码到 `ServiceErrorReason` 精确映射）。
  - 新建 `service_secret.go`：`<service_id>-env`（`Opaque`）与 `<service_id>-registry`（`kubernetes.io/dockerconfigjson`）受管 K8s Secret 的幂等创建、更新、`retain_secret` 继承、空掩码清除与级联删除，确保读投影零明文回显。
  - 新建 `revision.go`：`ListRevisions` / `GetRevision` 只读投影、`ListServiceEvents` 按 Service/Revision/Pod UID 聚合倒序、以及 `WatchRevisionLogs`（校验 Revision 归属 Service 防越权、固定过滤 `user-container`、未指定 `pod_name` 时最多自动合流 5 个活跃 Pod、`256 KiB` 行缓冲解析时间戳、`ctx` 取消即刻关闭全部上游流）。
- [x] **3.3 实现 `internal/service/`、`internal/server/`、`cmd/server/` 与 `configs/`**
  - 新建 `internal/service/{service.go,location.go,service_crud.go,revision.go}`：构造期一次性初始化 `ResourcePlan`、内嵌 `*location.Handler`、出站统一调用 `plan.ToResponse` / `plan.ToResponses`，并在 `RevisionService.WatchRevisionLogs` 补齐 gRPC 流式调用时的 `ServiceClaims` + OpenFGA 鉴权守卫。
  - 新建 `internal/server/{server.go,http.go,grpc.go}`：HTTP `:20050`（`TenantClaims` + `/docs/cloudrun` + `/healthz`）与 gRPC `:20051`（`ServiceClaims`）。
  - 新建 `cmd/server/{main.go,wire.go}` 与 `configs/{bootstrap,cluster,jwt_authn,openfga,kafka,audit_emitter}.yaml`（复用平台共享配置段，零私有 `internal/conf`、零多余 `oidc_client`，带路径/查询参数的环境变量使用整串占位符）。
  - 运行 `just gen` 生成 OpenAPI 与 `wire_gen.go`，主动巡检合并跨文件可复用私有辅助函数并清理无意义 `nil` 判空。

### 阶段四：单元测试、K8s/Gateway 部署编排与规范同步

- [x] **4.1 编写单元测试与双端鉴权集成测试**
  - `internal/biz/` 单测：默认值填充、DNS 长度约束、CPU/内存定量越界、保留环境变量拦截、流量权重校验、创建失败回滚 PG 行、硬删除幂等、单地域失联列表降级与单资源 `503`。
  - `internal/data/` 单测：基于 `sqlite3` 内存库 + K8s/Knative 测试替身验证 Knative `Service` 双向翻译、受管 Secret 生命周期与零明文泄露、事件 UID 过滤、多 Pod `user-container` 日志合流与断连回收。
  - `internal/server/` 与 `cmd/server/` 测试：覆盖 `configs/*.yaml` 配置扫描及 HTTP SSE / gRPC Stream 双端未认证（`401`）与跨项目越权（`403`）拦截。
- [x] **4.2 落地 Kubernetes 部署清单、最小权限 RBAC、Envoy Gateway 路由与 `Tiltfile`**
  - 更新 `deploy/k8s/infra/configs/create-databases.sh`（默认建库加入 `cloudrun`）与 `deploy/k8s/overlays/local/secrets.yaml`（新增 `CLOUDRUN_DATABASE_SOURCE`）。
  - 更新 `deploy/k8s/apps/rbac.yaml`（新增独立 `ServiceAccount/cloudrun-service`、管理命名空间 `Role` 与最小权限 `ClusterRole/plateau-cloudrun-orchestrator`）、新建 `deploy/k8s/apps/cloudrun-service.yaml` 并注册至 `deploy/k8s/apps/kustomization.yaml`。
  - 更新 `deploy/k8s/gateway/{httproutes,traffic-policy}.yaml`：在 `console-app-route` 与 `cloud-api-route` 新增具名 `cloudrun-stream` 规则与 `/v1/cloudrun` 规则，在 `plateau-streaming-traffic-policy` 通过 `sectionName: cloudrun-stream` 精确豁免日志流 30s 超时，在 `cloud-api-docs-route` 新增 `/docs/cloudrun`。
  - 更新 `deploy/k8s/overlays/local/kustomization.yaml`（热更新 Deployment 正则加入 `cloudrun`）、`deploy/k8s/overlays/prod/kustomization.yaml`（补齐 `../../knative` 与生产 `config-domain` 替换 patch）以及 `Tiltfile`（`GO_SERVICES` 与 `cloudrun-service` 资源拓扑）。
- [x] **4.3 文档与规范同步及全量质量门禁验收**
  - 更新根 `AGENTS.md`（本地端口表新增 `CloudRun 20050–20059`）、`app/AGENTS.md` 及 `.trellis/spec/` 相关服务规范索引。
  - 提交前对任何被编辑的既有符号执行 GitNexus `impact`，并执行 `detect_changes({scope: "all", repo: "plateau"})` 图变更分析。

---

## 2. 验证命令清单

```bash
just fmt-proto-check
just lint-proto
just openfga-model-test
GOWORK=off just gen-check
just api-ts-check
GOWORK=off CGO_ENABLED=0 go build ./...
GOWORK=off just test
GOWORK=off just lint
just k8s::validate
```

---

## 3. 风险文件与回滚点

1. **根 `go.mod` / `go.sum` 引入 `knative.dev/serving@latest`**：在 `GOWORK=off` 与 `CGO_ENABLED=0` 下立即运行全仓 `go build ./...` 与 `go test ./infra/k8s/...`，确保最新依赖与仓库既有 `k8s.io/client-go` 零冲突。
2. **`:20051` gRPC 服务端流鉴权**：必须通过阶段四 `4.1` 集成测试实测无 Token 与异项目 Token 调用 gRPC `WatchRevisionLogs` 被拒绝。
3. **`deploy/k8s/overlays/{local,prod}` Kustomize 清单**：改动后立即运行 `just k8s::validate` 确保本地与生产两套 Overlay 均可零错误完整渲染。

---

## 4. `task.py start` 前置复核项

- [x] `prd.md` 已完成收敛定稿，无悬空待决问题、无重复段落，明确要求新增第三方库使用最新稳定版。
- [x] `design.md` Mermaid 架构图已修复并通过本地渲染器校验，技术设计与 Proto 契约已完整落盘。
- [x] `implement.md` 已统一采用复选框清单组织实施步骤、验证门禁与前置复核项。
- [x] `implement.jsonl` 与 `check.jsonl` 已填入真实 `.trellis/spec/` 上下文条目并通过 `task.py validate` 零告警校验。
- [x] 向用户展示修复后的规划说明，并在下一条回复中获得明确实施批准。
