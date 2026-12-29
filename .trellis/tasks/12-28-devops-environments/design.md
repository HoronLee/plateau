# D5 项目环境与 Argo CD 租户隔离技术设计

[D5 PRD](prd.md) · [分阶段实施计划](implement.md) · [DevOpsRoadMap](../DevOpsRoadMap/prd.md#交付顺序) · [DevOps 总体设计](../DevOpsRoadMap/design.md) · [DevOps 架构规范](../../spec/devops/architecture.md) · [DevOps 后端规范](../../spec/devops/backend.md) · [Console 前端规范](../../spec/console/frontend.md)

## 1. 架构总览与组件分工

`Env` 属于低基数、强依赖 Kubernetes 控制器持续 Watch 集群状态并通过 `Finalizer` 兜底防误删的声明式对象，因此 `D5` 采用同命名空间极简 `Env` CRD 存储（后续 `D7` / `P1` 的跨生命周期制品溯源索引与发布流水按需引入 PostgreSQL）。整体通过扩展业务中立的 `infra/k8s` 子作用域工作负载命名空间、在 `controller/internal/controller/devops/` 内新增轻量 `ClusterSecretReconciler` 与 `EnvReconciler` 并升级 `AppReconciler`，以及在 `Identity` 中仅对 `argocd` 受信任 OIDC 客户端按需签发 OpenFGA 项目角色组，跑通多环境隔离与 Argo CD 原生界面多租户访问：

```mermaid
flowchart LR
  Console["Console Web\n(环境管理页 / 应用表单)"] -->|"EnvService & ApplicationService"| DevOps["app/devops/service\n(:20060/:20061)"]
  DevOps -->|"读写 Env / Application / RepoConn CR"| MgmtNS["管理集群项目主命名空间\npcp-<16位(project_id)>"]
  ClusterSec["管理集群 plateau 命名空间\nSecret (plateau.dev/secret-type=cluster)"] -->|"Informer 热加载"| Pool["infra/k8s.Pool\n(local + 远端集群连接池)"]
  ClusterSec -->|"1:1 单向投影"| CSRec["ClusterSecretReconciler"]
  CSRec -->|"远端且启用 devops"| ArgoClusterSec["argocd/Secret\ncluster-<location>"]
  MgmtNS <-->|"Watch & Reconcile"| EnvAppRec["EnvReconciler + AppReconciler"]
  Pool --> EnvAppRec
  EnvAppRec -->|"幂等初始化环境专属 20 字符空间\n+ Secret/plateau-registry"| EnvNS["目标集群环境工作负载命名空间\npcp-<16位(project_id\\0devops\\0env_id)>"]
  EnvAppRec -->|"syncProjectAppProject\n(destinations / sourceRepos / roles)"| AppProj["argocd/AppProject\npcp-<16位(project_id)>"]
  EnvAppRec -->|"按 (app, env) 派生"| ArgoApp["argocd/Application\n<projectNS>-<app>-<env>"]
  User["项目成员浏览器"] -->|"OIDC 登录 (scope: groups)"| ArgoUI["Argo CD Web UI\n(v3.3.10)"]
  ArgoUI -->|"请求 ID Token / UserInfo"| Identity["app/identity/service"]
  Identity -->|"ListAllowed(can_view_devops / can_manage_devops)"| OpenFGA["OpenFGA"]
```

| 模块 | 核心职责 | 关键设计取舍 |
| --- | --- | --- |
| `infra/k8s` | 将既有 `WorkloadNamespaceName` / `EnsureWorkloadNamespace` 统一精简为 `WorkloadNSName` / `EnsureWorkloadNS`（`0.x` 同步迁移 `CloudRun` 与 `DevOps` 调用点），并新增业务中立的 `ScopedWorkloadNSName(projectID, product, scope)`、`EnsureScopedWorkloadNS`、`DeleteScopedWorkloadNS` 与 `IsInCluster` | 完全不引入任何 DevOps 或 `Env` 概念；仅接受纯字符串 `(projectID, product, scope)`，继续产出 `pcp-` 开头 20 字符定长命名空间，天然兼容 Envoy Gateway 标签放行、Knative 63 字符 DNS 单段上限与 OTel `pcp-*` 日志采集 |
| `controller/internal/controller/devops/` | 新增 `ClusterSecretReconciler`（~60 行）、`EnvReconciler` 并将 `ApplicationReconciler` 简名为 `AppReconciler`；共用 `syncProjectAppProject` 与 `*k8s.Pool` 维护远端 Argo 集群 Secret、目标集群环境命名空间、镜像凭据、`AppProject` 与 `argoproj.io/Application` | 不为 Argo 专用 Secret 翻译新建独立 `cluster/` 子包或 `Syncer` 插件接口，避免无真实复用方时的过度抽象；`Env` 拥有独立生命周期、跨应用引用与 Finalizer 保护，具备独立 CRD 的充分理由 |
| `app/devops/service` | 实现 `EnvService` 五个标准 CRUD RPC；更新 `ApplicationService` 移除 `DeliveryTarget.location` 并改用 `env`，强校验目标 `Env` 存续，并在 `DeliveryTargetStatus` 聚合回显环境的显示名称、地域与目标命名空间 | 复用 `servora/infra/k8s/crud`、`ResourceMapper`、`SpecMapper`、`slicecrud` 与 `PreparedUpdate.ApplyTo`（原生支持 `location` 的 `IMMUTABLE` 更新校验） |
| `app/identity/service` | 在 OIDC Provider 支持 `groups` scope（仅允许 `trusted == true` 客户端配置，并在 `oidc.yaml` 仅对 `argocd` 开启，外部 CIMD 客户端不继承），通过已注入的 `*openfga.Authorizer.ListAllowed` 实时签发项目角色组 | 零跨服务 RPC、零 K8s 依赖；`console`、`admin`、`forgejo`、`zot` 与 `api.plateau.*` 令牌不请求也不携带 `groups`，防止内部项目 ID 暴露与网关 Cookie 膨胀 |
| `app/console/web` | 项目侧栏新增「环境」页（`环境 / 地域 / 应用 / 状态` 横向表格，`应用` 列仅显示整数计数；3 字段新建弹窗、仅改显示名编辑弹窗、引用保护删除弹窗），升级 `ApplicationForm` 为下拉选环境 + 原地弹窗新建环境（保留草稿），同步升级应用概览与部署页 | 延续单一核心名词表头与紧凑 `↗` 外链图标，不使用 `<iframe>` |

---

## 2. `infra/k8s` 业务中立的子作用域命名空间与集群识别扩展

### 2.1 命名空间双层派生规则（`infra/k8s/namespace.go` & `secret.go`）

1. **项目默认命名空间（规则不变，函数名统一精简为 `NS`）**：
   - `WorkloadNSName(projectID string) (string, error)` 与 `(p *Pool) EnsureWorkloadNS(...)` → `"pcp-" + base32(sha256(projectID)[:10])`（固定 20 字符）。实施前先通过 GitNexus `impact` 分析上游影响，同步迁移 `CloudRun` 与 `DevOps` 全部既有调用点。
   - 用途：`CloudRun` 工作负载、管理集群存放项目级 `RepoConn` / `Application` / `Env` CR 以及 Tekton PaC / `PipelineRun` 构建任务。
2. **通用子作用域工作负载命名空间（新增）**：
   - 在 `infra/k8s/secret.go` 新增元数据键常量：
     - `MetadataKeyProduct = MetadataDomain + "/product"`（`"plateau.dev/product"`）
     - `MetadataKeyScope = MetadataDomain + "/scope"`（`"plateau.dev/scope"`）
   - `ScopedWorkloadNSName(projectID, product, scope string) (string, error)`：
     - 校验 `projectID` 非空无 `/` 非 `-`，校验 `product` 与 `scope` 均为合法 DNS-1123 Label（如 `"devops"`、`"prod"`）；
     - 对 `projectID + "\x00" + product + "\x00" + scope` 计算 SHA-256（`\x00` 分隔符从数学上消除分段拼接歧义，且绝不与不含 `\x00` 的项目默认命名空间碰撞），编码为 `"pcp-" + base32(sum[:10])`（依然固定 **20 字符**）。
   - `(p *Pool) EnsureScopedWorkloadNS(ctx context.Context, locationID, product, projectID, scope string) (string, error)`：
     - 在 `locationID` 对应目标集群幂等创建或校验该 Namespace：
       - Annotations：`plateau.dev/project-id: <projectID>`、`plateau.dev/product: <product>`、`plateau.dev/scope: <scope>`；
       - Labels：`plateau.dev/workload-namespace: "true"`、`plateau.dev/managed-by: "plateau"`、`plateau.dev/product: <product>`、`plateau.dev/scope: <scope>`（若 `projectID` 符合 Label 值语法同步写入 `plateau.dev/project-id`）；
     - 若同名 Namespace 已存在但上述三项归属 Annotation 任一不匹配，立即返回 `ErrNamespaceConflict`，拒绝劫持。
   - `(p *Pool) DeleteScopedWorkloadNS(ctx context.Context, locationID, product, projectID, scope string) error`：
     - 先读取目标集群该 Namespace：若 `NotFound` 直接返回 `nil`；
     - **安全校验**：必须同时满足 `Labels["plateau.dev/managed-by"] == "plateau"` 且三项归属 Annotation（`project-id`、`product`、`scope`）完全匹配才执行 `Delete`，否则返回 `ErrNamespaceConflict`，从根源杜绝误删非受管或项目主命名空间。

### 2.2 集群本地/远端属性读取（`infra/k8s/pool.go`）

为让控制器区分「管理集群自身（Argo CD 内置 `https://kubernetes.default.svc`，无需生成 Argo 集群 Secret）」与「外部远端集群（由 `ClusterSecretReconciler` 投影 `argocd/Secret/cluster-<location>`）」，在 `*Pool` 新增只读方法：

```go
// IsInCluster reports whether locationID enabled for product targets the local management cluster itself.
func (p *Pool) IsInCluster(locationID, product string) (bool, error)
```

- 当命中的 `clusterEntry` 来自 `localFallback` 或源 Secret 显式携带 `plateau.dev/in-cluster: "true"` 标签时返回 `(true, nil)`；
- 当命中的是携带外部 `kubeconfig` 的远端 Cluster Secret 时返回 `(false, nil)`；
- 未注册或未对 `product` 启用时返回 `(false, ErrLocationNotFound)`。

---

## 3. Protobuf API 契约设计（`proto/plateau/devops/v1/`）

### 3.1 新增 `proto/plateau/devops/v1/env.proto`

遵循 AIP-191 单包多 Service（`package plateau.devops.v1`），并自动纳入 DevOps OpenAPI 生成：

- **`EnvService`**：
  - `CreateEnv`：`POST /v1/devops/{parent=projects/*}/envs`（`body: "env"`, `method_signature: "parent,env,env_id"`，`can_manage_devops`，开启审计）
  - `GetEnv`：`GET /v1/devops/{name=projects/*/envs/*}`（`can_view_devops`，关闭读审计）
  - `ListEnvs`：`GET /v1/devops/{parent=projects/*}/envs`（`can_view_devops`，关闭读审计，支持 `page_size`、`page_token`、`filter`、`order_by`；默认排序 `create_time asc, name asc`）
  - `UpdateEnv`：`PATCH /v1/devops/{env.name=projects/*/envs/*}`（`body: "env"`, `method_signature: "env,update_mask"`，`can_manage_devops`，开启审计）
  - `DeleteEnv`：`DELETE /v1/devops/{name=projects/*/envs/*}`（支持 `etag`、`allow_missing`，`can_manage_devops`，开启审计）
- **错误枚举与资源消息（零 `tier` 枚举）**：
  ```proto
  enum EnvErrorReason {
    option (servora.errors.v1.default_code) = 500;

    ENV_ERROR_REASON_UNSPECIFIED = 0;
    ENV_ERROR_REASON_NOT_FOUND = 1 [(servora.errors.v1.code) = 404];
    ENV_ERROR_REASON_LOCATION_NOT_FOUND = 2 [(servora.errors.v1.code) = 404];
    ENV_ERROR_REASON_ALREADY_EXISTS = 3 [(servora.errors.v1.code) = 409];
    ENV_ERROR_REASON_ETAG_MISMATCH = 4 [(servora.errors.v1.code) = 409];
    ENV_ERROR_REASON_CONFLICT = 5 [(servora.errors.v1.code) = 409];
    ENV_ERROR_REASON_IN_USE = 6 [(servora.errors.v1.code) = 409];
    ENV_ERROR_REASON_INVALID_SPEC = 7 [(servora.errors.v1.code) = 400];
    ENV_ERROR_REASON_CLUSTER_UNAVAILABLE = 8 [(servora.errors.v1.code) = 503];
  }

  message Env {
    option (google.api.resource) = {
      type: "devops.plateau.dev/Env"
      pattern: "projects/{project}/envs/{env}"
      singular: "env"
      plural: "envs"
    };

    string name = 1 [(google.api.field_behavior) = IDENTIFIER];
    string uid = 2 [(google.api.field_behavior) = OUTPUT_ONLY];
    optional string display_name = 3 [
      (google.api.field_behavior) = OPTIONAL,
      (buf.validate.field).string.max_len = 64
    ];
    optional string location = 4 [
      (google.api.field_behavior) = REQUIRED,
      (google.api.field_behavior) = IMMUTABLE,
      (buf.validate.field).string = {
        min_len: 1
        max_len: 63
      }
    ];
    string target_namespace = 5 [(google.api.field_behavior) = OUTPUT_ONLY];
    repeated string referenced_by = 6 [(google.api.field_behavior) = OUTPUT_ONLY];
    int64 generation = 7 [(google.api.field_behavior) = OUTPUT_ONLY];
    int64 observed_generation = 8 [(google.api.field_behavior) = OUTPUT_ONLY];
    bool reconciling = 9 [(google.api.field_behavior) = OUTPUT_ONLY];
    repeated Condition conditions = 10 [(google.api.field_behavior) = OUTPUT_ONLY];
    google.protobuf.Timestamp create_time = 11 [(google.api.field_behavior) = OUTPUT_ONLY];
    string etag = 12;
  }
  ```

### 3.2 `proto/plateau/devops/v1/application.proto` 破坏性瘦身演进（`0.x` 零 `reserved`）

1. **`ApplicationErrorReason`**：将原 `APPLICATION_ERROR_REASON_LOCATION_NOT_FOUND = 2` 直接替换为 `APPLICATION_ERROR_REASON_ENV_NOT_FOUND = 2 [(servora.errors.v1.code) = 404];`。
2. **`DeliveryTarget`**：移除重复的 `location` 字段，将 `environment` 简名为 `env` 并重新顺排字段号：
   ```proto
   message DeliveryTarget {
     optional string env = 1 [
       (google.api.field_behavior) = REQUIRED,
       (buf.validate.field).string = {
         min_len: 1
         max_len: 40
       }
     ];
     optional string conn_ref = 2 [
       (google.api.field_behavior) = REQUIRED,
       (buf.validate.field).string = {
         min_len: 1
         max_len: 63
       }
     ];
     optional string target_revision = 3 [
       (google.api.field_behavior) = OPTIONAL,
       (buf.validate.field).string.max_len = 256
     ];
     optional string path = 4 [
       (google.api.field_behavior) = REQUIRED,
       (buf.validate.field).string = {
         min_len: 1
         max_len: 512
       }
     ];
     optional bool auto_sync = 5 [(google.api.field_behavior) = OPTIONAL];
   }
   ```
3. **`DeliveryTargetStatus`**：聚合回显对应 `Env` 的元数据（由 `application_repo.go` 在投影时结合同命名空间 `Env` 列表或 `Status.Targets` 补齐，避免前端 N+1 请求）：
   ```proto
   message DeliveryTargetStatus {
     string env = 1 [(google.api.field_behavior) = OUTPUT_ONLY];
     string env_display_name = 2 [(google.api.field_behavior) = OUTPUT_ONLY];
     string location = 3 [(google.api.field_behavior) = OUTPUT_ONLY];
     string target_namespace = 4 [(google.api.field_behavior) = OUTPUT_ONLY];
     string argo_application = 5 [(google.api.field_behavior) = OUTPUT_ONLY];
     string argo_url = 6 [(google.api.field_behavior) = OUTPUT_ONLY];
   }
   ```

---

## 4. CRD 模型与 Operator 控制器设计（`controller/`）

### 4.1 极简 CRD 定义（零冗余字段）

遵循 Kubernetes Operator 最小化字段原则：**`Spec` 只存用户期望且不可推导的真值，`Status` 只存控制器观测/派生且不可廉价实时查得的事实**：

1. **新增 `controller/api/devops/v1alpha1/env_types.go`**（Kind `Env`，plural `envs`，Finalizer `devops.plateau.dev/env`）：
   - **`EnvSpec`（仅 2 个字段，环境 ID 即 `metadata.name`）**：
     - `DisplayName string`（`json:"displayName,omitempty"`, `+optional`, `+kubebuilder:validation:MaxLength=64`）
     - `Location string`（`json:"location"`, `+kubebuilder:validation:MinLength=1`, `+kubebuilder:validation:MaxLength=63`, **`+kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec.location is immutable"`** —— 在 K8s API Server CRD 准入层用 CEL 锁死不可变性，即使绕过 `app/devops` 用 `kubectl edit` 改 `location` 也会被 K8s 原生拒绝）
   - **`EnvStatus`（不冗余存储 `clusterServer`）**：
     - `ObservedGeneration int64`
     - `Conditions []metav1.Condition`（`ClusterReady`、`NamespaceReady`、`Ready`）
     - `TargetNamespace string`（派生的 20 字符目标集群工作负载命名空间，如 `pcp-7k3m9x2q4v8n5wbc`）
     - `ReferencedBy []string`（`+listType=set`，当前同命名空间引用该环境的 `Application` 名称集合）
   - 说明：不把 `clusterServer` 冗余落入 `EnvStatus`——`AppReconciler` 与 `syncProjectAppProject` 已注入同一个内存热加载的 `*k8s.Pool`，可直接按 `env.Spec.Location` 瞬时解析真实 API Server 地址，既免去远端集群地址变更时的双处状态漂移，也让 `Env` CR 更精简。

2. **精简 `controller/api/devops/v1alpha1/application_types.go`**：
   - `DeliveryTarget`：将 `Environment` 改名为 `Env`（`json:"env"`）并删除 `Location string`，仅保留 `Env`、`ConnRef`、`TargetRevision`、`Path`、`AutoSync`。
   - `DeliveryTargetStatus`：将 `Environment` 改名为 `Env`（`json:"env"`），保留 `Location`、`TargetNamespace`、`ArgoApplication`。

3. **控制器 RBAC 补齐**：
   - `EnvReconciler` 需要在目标集群创建/更新/删除受管环境工作负载 `Namespace`，将控制器对 `namespaces` 的 RBAC 从 `get;list;watch` 升级为 `get;list;watch;create;update;patch;delete`，并新增 `devops.plateau.dev/envs`、`envs/status`、`envs/finalizers` 权限（执行 `just controller::generate && just controller::manifests` 自动刷新 `deploy/k8s/controller/`）。

### 4.2 三个协同控制器与命名收敛（`controller/internal/controller/devops/`）

控制器包内维持扁平清晰的四文件职责分工（不新建 `cluster/` 子包）：
- `repoconn_controller.go`（`RepoConnReconciler`，不变）
- `cluster_secret_controller.go`（**新增 `ClusterSecretReconciler`**，约 60 行）
- `env_controller.go`（**新增 `EnvReconciler`**）
- `app_controller.go`（由 `application_controller.go` 简化重命名为 **`AppReconciler`**，对齐 `EnvReconciler` / `RepoConnReconciler` 风格）

#### A. `ClusterSecretReconciler`（1:1 远端集群 Secret 单向投影）
- Watch 范围：管理集群 `PLATFORM_NAMESPACE`（默认 `"plateau"`）下带 `plateau.dev/secret-type=cluster` 标签的 `Secret`。
- 对账逻辑：
  - 目标产物固定为 `argocd` 命名空间下的 `Secret/cluster-<location>`（其中 `location` 取自源 Secret 的 `plateau.dev/location` 标签，若缺失则取源 Secret 名称）。
  - 当源 Secret 被删除、处于删除中、带 `plateau.dev/in-cluster: "true"` 或未标记 `capability.plateau.dev/devops: "true"` 时，删除对应的 `argocd/Secret/cluster-<location>`（`NotFound` 忽略）。
  - 否则解析源 Secret 的 `kubeconfig`（`RESTConfig`），若使用容器内不可移植的 `ExecProvider` / `AuthProvider` / 本地文件路径且无内联字节，记录错误并拒绝投影；否则在 `argocd` 命名空间幂等 `CreateOrUpdate` `Secret/cluster-<location>`：
    - Labels：`argocd.argoproj.io/secret-type: cluster`、`plateau.dev/managed-by: plateau`、`plateau.dev/location: <location>`；
    - `stringData.name`：`<location>`；
    - `stringData.server`：`restCfg.Host`；
    - `stringData.config`：JSON 序列化的 Argo CD 集群认证与 TLS 配置（`bearerToken` / `username` / `password` / `tlsClientConfig`）。

#### B. `EnvReconciler`（环境生命周期、目标集群命名空间与镜像凭据自愈）

```mermaid
stateDiagram-v2
  [*] --> FinalizerAttached: 创建 Env CR\n附加 devops.plateau.dev/env
  FinalizerAttached --> EvaluatingCluster: 读取项目 Namespace 的 plateau.dev/project-id\n统计同命名空间 Application 引用列表 referencedBy
  EvaluatingCluster --> ClusterFailed: location 未注册 / 未启用 devops /\n远端认证方式不可移植
  ClusterFailed --> EvaluatingCluster: 运维修复 Cluster Secret 触发重调谐
  EvaluatingCluster --> PreparingNamespace: local -> 管理集群自身\n远端 -> 复用 ClusterSecretReconciler 投影结果
  PreparingNamespace --> NamespaceFailed: 远端集群不可达 / Namespace 归属冲突 /\n签发 plateau-registry 失败
  NamespaceFailed --> PreparingNamespace: 集群恢复或凭据自愈重试
  PreparingNamespace --> Ready: 目标集群 20 字符 pcp-* 命名空间\n与 Secret/plateau-registry 就绪\n同步刷新 AppProject (destinations + 角色规则)
  Ready --> DeletingBlockedInUse: 收到删除请求但 referencedBy 非空\n(Ready=False, Reason=DeletingBlockedInUse)
  DeletingBlockedInUse --> DeletingCleanup: 所有 Application 解绑该环境 (referencedBy 归零)
  Ready --> DeletingCleanup: 收到删除请求且 referencedBy 为空
  DeletingCleanup --> [*]: 级联删除目标集群专属 pcp-* 命名空间\n刷新 AppProject.destinations\n移除 Finalizer
```

- 校验目标集群：通过 `*k8s.Pool` 检查 `pool.IsInCluster(loc, "devops")` 与 `pool.RESTConfigFor(loc, "devops")`（远端集群同时检查是否含不可移植的本地 `ExecProvider`/`AuthProvider`，未注册、未启用或认证不支持时置 `ClusterReady=False`，**绝不回退到本地集群**）。
- 准备目标集群环境命名空间与镜像拉取凭据：
  - 调用 `pool.EnsureScopedWorkloadNS(ctx, loc, "devops", projectID, env.Name)` 获得 20 字符 `targetNS`；
  - 使用 `pool.ClientFor(loc, "devops")` 检查目标集群 `targetNS` 下 `Secret/plateau-registry` 是否存在且非空：缺失时复用已有 `RegistryCredentialProvisioner.EnsureRegistryDockerConfig(ctx, projectID, registryHost)` 写入（同项目的构建主空间与多个环境运行空间共用同一套项目级 `devops-registry` 机器账号，零重复建号）。
- Watch 触发：`Env`（主资源）、同命名空间 `Application`（更新 `referencedBy` 并解封待删除环境）、管理集群 `plateau` 命名空间带 `plateau.dev/secret-type=cluster` 标签的 `Secret`。

#### C. `AppReconciler` 与统一 `syncProjectAppProject`
- 抽离共享函数 `syncProjectAppProject(ctx, c, pool, argoNS, projectNS, projectID)` 供 `EnvReconciler` 与 `AppReconciler` 共用（消除双控制器竞态覆写）：
  - **`sourceRepos`**：汇总同命名空间所有未删除 `Application.spec.delivery.targets[]` 引用的 `RepoConn.spec.repoURL`（含 `.git` 变体）；
  - **`destinations`**：汇总同命名空间所有未删除且 `TargetNamespace != ""` 的 `Env`，结合 `pool` 实时解析 `(server, targetNamespace)` 排序去重写入；
  - **`roles`（「顶层受管只读、子资源排障放行」策略，基于 Argo CD v3.3.10 细粒度子资源规则：允许编辑者热修子资源与删异常 Pod，禁止修改或删除顶层受管 `Application`）**：当 `projectID != ""` 时声明固定双角色：
    - `name: "viewer"`，`groups: [openfga.RelationGroup("project", projectID, "can_view_devops")]`（即 `"project:<projectID>:can_view_devops"`），`policies`：
      - `p, proj:<projectNS>:viewer, applications, get, <projectNS>/*, allow`
      - `p, proj:<projectNS>:viewer, logs, get, <projectNS>/*, allow`
    - `name: "editor"`，`groups: [openfga.RelationGroup("project", projectID, "can_manage_devops")]`（即 `"project:<projectID>:can_manage_devops"`），`policies`：
      - `p, proj:<projectNS>:editor, applications, get, <projectNS>/*, allow`
      - `p, proj:<projectNS>:editor, logs, get, <projectNS>/*, allow`
      - `p, proj:<projectNS>:editor, applications, sync, <projectNS>/*, allow`
      - `p, proj:<projectNS>:editor, applications, action/*, <projectNS>/*, allow`
      - `p, proj:<projectNS>:editor, applications, override, <projectNS>/*, allow`
      - `p, proj:<projectNS>:editor, applications, update/*, <projectNS>/*, allow`
      - `p, proj:<projectNS>:editor, applications, delete/*, <projectNS>/*, allow`
- `AppReconciler` Watch：`Application`（主资源）、同命名空间 `RepoConn`、同命名空间 `Env`（环境就绪后自动唤醒等待中的 `Application` 派生 `argoproj.io/Application`，其 `spec.destination` 精确写入 `{server: resolvedServer, namespace: env.Status.TargetNamespace}`）、项目主命名空间 `Secret/plateau-registry`。
- 当 `controller/cmd/main.go` 启动时，基于管理集群 `*rest.Config` 初始化 `*k8s.Pool`（监听 `PLATFORM_NAMESPACE` 默认 `"plateau"`，`local_fallback: true`）并同时注册 `RepoConnReconciler`、`ClusterSecretReconciler`、`EnvReconciler`、`AppReconciler`。

---

## 5. `app/devops/service` 业务层与 RBAC 接入

- **新增 `EnvService` 全链路**：
  - `internal/data/env_repo.go`：复用 `servora/infra/k8s/crud`、`ResourceMapper`、`SpecMapper` 与 `slicecrud.List` 实现对 `devopsv1alpha1.Env` 的 CRUD，按 `create_time asc, name asc` 作为默认列表排序；删除前同时检查同命名空间 `ApplicationList` 确认无引用（有引用返回 `ENV_ERROR_REASON_IN_USE` / `409`）。
  - `internal/biz/env.go`：利用 `servora/crud.ResourcePlan` 与 `PreparedUpdate.ApplyTo` 校验必填、DNS-1123 环境 ID（1–40 字符）、`location` 在 `k8s.Pool` 中对 `devops` 启用，以及 `IMMUTABLE` 禁止修改 `location`。
  - `internal/service/env.go`：实现 `devopsv1.EnvServiceServer`，挂载 OpenFGA 权限与审计注解，更新 `internal/server/grpc.go`、`http.go` 与 `cmd/server/wire.go`。
- **迁移 `ApplicationService` 与 `application_repo.go`**：
  - 校验每个 `DeliveryTarget.env` 对应同命名空间 `Env` 存在（不存在返回 `APPLICATION_ERROR_REASON_ENV_NOT_FOUND`）且不重复；
  - 映射 `DeliveryTargetStatus` 时联合读取同命名空间 `Env` 填充 `env_display_name`、`location`、`target_namespace`、`argo_application`、`argo_url`。
- **K8s ServiceAccount RBAC 同步**：
  - 更新 `deploy/k8s/apps/rbac.yaml`，为 `devops-service` 补齐 `devops.plateau.dev` API 组下的 `envs` 资源读写权限。

---

## 6. Identity `argocd` 客户端 OIDC `groups` Claim 与清单清理

### 6.1 Identity OIDC 按需签发项目角色组（`app/identity/service/`）

1. **受控开放 `groups` Scope**：
   - 在 `internal/oidc/contracts.go` 定义 `const ScopeGroups = "groups"`，纳入 `provider.go` 的 `supportedScopes` 与 `supportedDiscoveryClaims`。
   - **安全防枚举与防膨胀约束**：
     - 外部免注册客户端（`internal/oidc/op_client.go` 中 `newCIMDClient`）默认回退 scope 列表保持 `openid, profile, email, offline_access`（**不含** `groups`）；
     - `internal/biz/oauth_client.go` 校验 `allowed_scopes` 时，仅允许 `trusted == true` 的客户端声明 `groups` scope；
     - `configs/oidc.yaml` **仅在 `client_id: argocd`** 的 `allowed_scopes` 下增加 `- groups`（`OIDCInitializer` 启动时自动对账更新 PostgreSQL `oauth_clients` 表，同步更新 `cmd/server/config_test.go` 断言）；`console`、`admin`、`forgejo`、`zot` 与 `api.plateau.*` 均不请求也不携带 `groups`。
2. **配置驱动 OpenFGA 关系映射构造 `groups` Claim（零业务硬编码）**：
   - 在私有配置 `internal/conf/identity_oidc.proto` 为静态 `OAuthClient` 新增 `repeated GroupMapping group_mappings`（`resource_type`、`relations`、`first_match`），并在 `configs/oidc.yaml` 的 `client_id: argocd` 下声明 `resource_type: project`、`relations: [can_manage_devops, can_view_devops]`、`first_match: true`（同步在 `cmd/server/config_test.go` 校验引用关系全部存在于 `manifests/openfga/*.fga`）。
   - 在 `security/authz/openfga/authz.go` 提供共享纯函数 `RelationGroup(resourceType, resourceID, relation)` 统一输出 `<resource_type>:<resource_id>:<relation>`；在 `internal/biz/oauth.go` 定义领域中立端口 `OIDCGroupsResolver`；`internal/oidc` 通过可选 `WithGroupsResolver` 注入（保持零 OpenFGA 与零下游业务依赖，不改动既有单测签名），`internal/data/oidc_groups.go` 实现 `NewGroupsResolver` 按目标 `client_id` 调 `authorizer.ListAllowed`（开启 `first_match: true` 时同一资源按顺序命中首条关系即止，避免重复膨胀令牌）；
   - 在 `internal/oidc/claims.go` 的 `populateUserinfo(ctx, userinfo, userID, clientID, scopes)` 中：仅当 `slices.Contains(scopes, ScopeGroups)` 时调用 `storage.groups(ctx, entity.ID, clientID)` 并 `userinfo.AppendClaims("groups", groups)`（因 `argocd` 客户端 `trusted: true`，`zitadel/oidc` 自动同步写入 ID Token 与 `/userinfo`）。

### 6.2 Argo CD 部署清单清理（`deploy/k8s/`）

- `deploy/k8s/devops/argocd.yaml`：
  - `oidcConfig.requestedScopes` 更新为 `[openid, profile, email, groups]`；
  - `spec.rbac.scopes` 更新为 `"[groups, sub, email]"`；
  - 移除 `spec.rbac.policy` 中的 `role:demo-viewer` / `role:demo-admin` 演示策略，并删除静态 `AppProject/demo`（保留 `ReferenceGrant`）。
- `deploy/k8s/overlays/local/kustomization.yaml`：
  - `ArgoCD` patch 中的 `spec.rbac.policy` 仅保留本地超级管理员映射 `g, admin@plateau.local, role:admin`。
- `deploy/k8s/overlays/prod/kustomization.yaml`：
  - 同步移除针对 `AppProject/demo`（`argocd` 命名空间）的 Kustomize patch，确保 `just k8s::validate` 对 `local` 与 `prod` 两个 overlay 均干净通过。

---

## 7. Console 前端路由与交互设计（`app/console/web`）

1. **模块注册表与路由（`src/modules/registry.ts` & `src/routes/_console/projects/$projectId/devops/`）**：
   - `registry.ts` 项目侧栏在 `artifacts` 之后新增 `environments = { label: "环境", icon: Globe, to: "/projects/$projectId/devops/environments" }`，`⌘K` 命令面板自动获得 `DevOps · 环境`，更新 `registry.test.ts`。
   - 新增路由 `environments.index.tsx`：
     - 顶部 `PageHeader`（标题 `环境`，右侧操作按钮 `新建环境`）+ 搜索框（按环境 ID / 显示名称 / 地域过滤）；
     - 紧凑横向表格，单一核心名词表头：`环境` | `地域` | `应用` | `状态` | 右侧操作（`编辑`、`删除`）；
     - `环境` 列展示显示名称（副行 `id · targetNamespace` 可复制），**`应用` 列仅展示当前引用该环境的应用数量**（如 `2` 或 `0`，不渲染应用跳转芯片）。
2. **环境增删改弹窗（`src/features/devops/components/env-dialogs.tsx`）**：
   - `EnvFormDialog`（新建 & 编辑复用）：
     - 新建态：仅 3 个字段——`环境 ID`（DNS-1123 校验）、`显示名称`（选填）、`地域`（消费 `useDevOpsLocations(projectId)` 默认选中首项）；支持 `onCreated?: (env: Env) => void` 回调供 `ApplicationForm` 原地调用；
     - 编辑态：`环境 ID` 与 `地域` 锁定只读，使用 `buildUpdatePatch(EnvUpdateFields, editing, fields)` 仅提交变更的 `displayName` 与 `etag`。
   - `DeleteEnvDialog`：
     - 若 `env.referencedBy?.length > 0`：禁用删除按钮并提示当前被 `N` 个应用引用（列出占用应用 ID），引导先在对应应用设置中解绑；
     - 若无应用引用：明确提示「删除后将同步清理目标集群上的环境工作负载命名空间 `<targetNamespace>` 及其内残留资源」，主按钮文案保持简短自然：「删除环境」。
3. **应用表单、概览与部署页升级**：
   - `application-form.tsx`：移除 `target.location` 输入与校验，将 `environment` 切换为 `env`，新增 `EnvField`（下拉选择项目已有 `Env`，选项展示 `${displayName || id} · ${location}`，旁配 `新建环境` 按钮打开 `EnvFormDialog` 并回填当前行，完整保留表单其余草稿；防止同一应用重复选择同一环境）。
   - `applications.$applicationId.overview.tsx` 与 `applications.$applicationId.deployments.tsx`：结合 `app.targetStatuses` 展示环境显示名称、所属地域、目标命名空间以及与制品页一致的紧凑 `↗`（`<ExternalLink className="size-3.5" />`）Argo CD 跳转按钮。
