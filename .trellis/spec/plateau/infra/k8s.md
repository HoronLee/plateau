# Kubernetes 多集群连接池、工作负载 Namespace 与 Locations 处理器

适用于平台级 `infra/k8s`（单集群/多集群客户端构造、Labeled Cluster Secret 热加载连接池、租户项目工作负载 Namespace 按需幂等初始化）以及后端中立的 `infra/location`（平台原生零 `Any` 的 `plateau.location.v1` 共享只读地域处理器）。

## Scenario: 多集群凭据发现、项目工作负载沙箱初始化与地域只读暴露

### 1. Scope / Trigger

- Trigger：新增或修改地域化云产品（如 `cloudrun`、`cloudsql`、`compute`、`pke`）的集群客户端注入、跨集群地域发现、租户项目工作负载 Namespace 初始化，或在服务内挂载 `ListLocations` / `GetLocation` 接口。

### 2. Signatures

- 配置源：[config.proto](../../../../proto/plateau/infra/k8s/v1/config.proto)（`package plateau.infra.k8s.v1`，`message Cluster`，`section = true` 对应 `cluster:` 段，仅含 `kubeconfig`、`namespace`、`local_fallback`）。
- 基础客户端与连接池（`infra/k8s`）：
  - `NewRESTConfig(cfg *k8spb.Cluster, opts ...Option) (*rest.Config, error)`
  - `RESTConfigFromKubeconfig(raw []byte, opts ...Option) (*rest.Config, error)`
  - `New(cfg *k8spb.Cluster, opts ...Option) (kubernetes.Interface, error)`
  - `NewOptional(cfg *k8spb.Cluster, opts ...Option) (kubernetes.Interface, error)`
  - `NewPool(ctx context.Context, cfg *k8spb.Cluster, logger *slog.Logger, opts ...PoolOption) (*Pool, func(), error)`
  - `NewPoolOptional(ctx context.Context, cfg *k8spb.Cluster, logger *slog.Logger, opts ...PoolOption) (*Pool, func(), error)`
  - `(*Pool).ClientFor(locationID, product string) (kubernetes.Interface, error)`
  - `(*Pool).RESTConfigFor(locationID, product string) (*rest.Config, error)`
  - `(*Pool).ClusterUID(ctx context.Context, locationID, product string) (string, error)`
  - `(*Pool).IsInCluster(locationID, product string) (bool, error)`
  - `NewClientCache[T any](pool *Pool, product string, factory ClientFactory[T]) (*ClientCache[T], error)`
  - `(*ClientCache[T]).ClientFor(locationID string) (T, error)`
  - `WorkloadNSName(projectID string) (string, error)`
  - `(*Pool).EnsureWorkloadNS(ctx context.Context, locationID, product, projectID string) (string, error)`
  - `ScopedWorkloadNSName(projectID, product, scope string) (string, error)`
  - `(*Pool).EnsureScopedWorkloadNS(ctx context.Context, locationID, product, projectID, scope string) (string, error)`
  - `(*Pool).DeleteScopedWorkloadNS(ctx context.Context, locationID, product, projectID, scope string) error`
  - 元数据常量：`MetadataKeyProduct`（`plateau.dev/product`）、`MetadataKeyScope`（`plateau.dev/scope`）
  - `ProtoTimestamp(t time.Time) *timestamppb.Timestamp`
- 后端中立地域只读处理器（`infra/location`，契约源 [location.proto](../../../../proto/plateau/location/v1/location.proto)）：
  - `type Provider interface { ListLocations(product string) []Descriptor; GetLocation(locationID, product string) (Descriptor, bool) }`
  - `type MetadataBuilder func(desc Descriptor) (map[string]string, error)`
  - `NewHandler(provider Provider, product string, opts ...Option) (*Handler, error)`
  - `(*Handler).ListLocations(ctx context.Context, req *locationv1.ListLocationsRequest) (*locationv1.ListLocationsResponse, error)`
  - `(*Handler).GetLocation(ctx context.Context, req *locationv1.GetLocationRequest) (*locationv1.Location, error)`

### 3. Contracts

- **配置克隆与长流安全**：`NewRESTConfig` / `NewPool` 先深克隆 `cfg` 再执行 `Apply()`，不修改调用方输入对象；`rest.Config` 代码级默认注入 `QPS=50, Burst=100`（可由 `WithQPS` 覆盖），**禁止设置全局 `rest.Config.Timeout`**，避免截断 `SharedInformer` 长连接 Watch 与 `Pods().GetLogs` 容器实时日志流。
- **`NewOptional` / `NewPoolOptional` 三态语义**：`cfg == nil` 返回 `(nil, ... , nil)`；已配置但参数非法或凭据加载失败返回错误；成功返回实例与清理函数。
- **Labeled Cluster Secret 标准契约**（管理集群 `cfg.namespace` 下，服务端过滤 `plateau.dev/secret-type=cluster`）：
  - `metadata.labels["plateau.dev/location"]`：必填，合法小写 DNS-1123 标签（如 `asia-east1`）；
  - `metadata.labels["capability.plateau.dev/<product>"] = "true"`：显式云产品准入白名单；未标注该产品的远端集群不出现在该产品 `Locations` 列表且拒绝 `ClientFor` / `RESTConfigFor`；
  - `metadata.labels["plateau.dev/in-cluster"] = "true"`：可选，复用管理集群凭据（用于精细覆盖本地集群的产品白名单与展示元数据）；
  - `metadata.annotations["plateau.dev/display-name"]` 与可选 `metadata.annotations["plateau.dev/location-labels"]`（JSON `map[string]string`）；
  - `data.kubeconfig`（回退兼容 Cluster API `data.value`）：标准 Kubernetes `kubeconfig` YAML，经 `clientcmd.RESTConfigFromKubeConfig` 解析。
  - 当 `local_fallback=true`（默认）且不存在 `location="local"` 的显式 Secret 时，自动暴露当前管理集群为 `"local"`（`"Local"`，对全产品开放）；独立控制面生产集群设 `local_fallback: false`。
- **泛型 CRD 客户端热轮换缓存（`ClientCache[T]`）**：地域化云产品需要维护第三方 CRD 客户端（如 `knative.dev/serving`、`CloudNativePG`）时，统一在 `data` 层通过 `k8s.NewClientCache(pool, product, factory)` 绑定连接池与产品白名单；`ClientFor(locationID)` 直接复用 `Pool` 快照中的底层 `*rest.Config` 引用与 Secret `kubeconfig` 指纹做 O(1) 命中校验，在凭据未变化时零深拷贝、零哈希重算复用长连接客户端，在 Cluster Secret 凭据热轮换时自动失效重建并清理已下线地域条目，避免各业务服务重复手写读写锁、缓存字典与 `rest.Config` 指纹函数。
- **租户工作负载 Namespace 平台规范**（按需同步幂等初始化）：
  - **项目级共享命名空间**（`WorkloadNSName` / `EnsureWorkloadNS`）：粒度 `1 (Project, 地域集群) = 1 K8s Namespace`（同项目下 `cloudrun`、`cloudsql` 及 DevOps 项目控制面共享）；定长命名 `pcp-<16位无填充小写base32(sha256(project_id)[:10])>`（固定 **20 字符**，兼容 36 位 UUIDv7 并为 `<tag>---<service>-<namespace>.run.<domain>` 63 字符 DNS 标签上限预留 42 字符余量）；强制写入 Labels `plateau.dev/workload-namespace: "true"`、`plateau.dev/managed-by: "plateau"`（及合规 `plateau.dev/project-id`），在 Annotation `plateau.dev/project-id` 固化权威原始 `project_id`。
  - **产品子作用域命名空间**（`ScopedWorkloadNSName` / `EnsureScopedWorkloadNS` / `DeleteScopedWorkloadNS`）：供需要按项目内子作用域隔离工作负载的产品（如 DevOps 按环境隔离 `product="devops", scope="<env>"`）使用；定长命名 `pcp-<16位无填充小写base32(sha256(project_id + "\x00" + product + "\x00" + scope)[:10])>`（同样固定 **20 字符**，与项目级命名空间零碰撞），强制写入 `plateau.dev/managed-by: "plateau"` 及 `plateau.dev/project-id`、`plateau.dev/product`、`plateau.dev/scope` 三项归属 Labels/Annotations；`DeleteScopedWorkloadNS` 删除前强校验 `managed-by=plateau` 与三项归属 Annotation，任一不匹配返回 `ErrNamespaceConflict`，目标不存在按幂等成功处理。
  - **本地集群判定（`Pool.IsInCluster`）**：校验地域与产品准入后，返回该地域是否复用管理集群本地凭据（`local_fallback` 合成的 `"local"` 或显式标注 `plateau.dev/in-cluster: "true"` 的 Secret）。
- **地域查询挂载契约**：`infra/location` 与 `infra/k8s` 解耦（`infra/k8s` 零 Kratos 依赖，`*k8s.Pool` 实现 `location.Provider`）；全平台地域化云产品统一采用项目级路径 `projects/{project}/locations/{location}`，通过在各自 `proto/plateau/<product>/v1/location.proto` 引用平台原生零 `Any` 的 `plateau.location.v1` 消息（严禁直接 import 或 vendor `google.cloud.location`）并结合 `project` 级 `AuthzRule.resource_name` 挂载 `*location.Handler`。

### 4. Validation & Error Matrix

| 条件 | 行为 |
| --- | --- |
| `NewOptional` / `NewPoolOptional` 输入 `cfg == nil` | 返回 `(nil, nil)` / `(nil, nil, nil)` |
| 单个 Cluster Secret 缺少 `plateau.dev/location`、标签语法非法、JSON 注解损坏或 `kubeconfig` 解析失败 | 记录 `slog.Error` 并跳过该 Secret，不阻塞控制面启动与其他健康地域 |
| 多个 Cluster Secret 声明相同 `plateau.dev/location` | 按 `secret.Name` 字典序升序保留首个有效 Secret，其余记录 `slog.Warn` 忽略 |
| 请求未开放对应 `product` 或不存在的 `locationID` | `ClientFor` / `RESTConfigFor` 返回 `ErrLocationNotFound`；`location.Handler.GetLocation` 返回 `404 NOT_FOUND` |
| 集群已存在同名 `pcp-*` Namespace，但缺少归属注解（`plateau.dev/project-id`，子作用域另含 `plateau.dev/product` 与 `plateau.dev/scope`）或值不符 | `EnsureWorkloadNS` / `EnsureScopedWorkloadNS` / `DeleteScopedWorkloadNS` 返回 `ErrNamespaceConflict`，拒绝劫持复用或误删 |
| `ListLocations` / `GetLocation` 资源路径非相对项目路径、含首尾 `/`、携带通配符 `"-"`、非法 `filter` 或跨项目复用 `page_token` | 返回 `400 INVALID_ARGUMENT` |

### 5. Good / Base / Bad Cases

- **Good**：`app/cloudrun` 启动期通过 `k8s.NewPool` 注入多集群池并构造 `location.NewHandler(pool, "cloudrun")`，在首次部署 `Service` 时调用 `pool.EnsureWorkloadNS(ctx, loc, "cloudrun", projectID)` 获取受控 20 字符 Namespace；DevOps `EnvReconciler` 调用 `pool.EnsureScopedWorkloadNS(ctx, loc, "devops", projectID, envID)` 为每个环境派生隔离的 20 字符命名空间。
- **Base**：本地单集群开发不创建任何 Cluster Secret，保持默认 `local_fallback: true`，所有云产品自动发现 `"local"` 地域并复用 `InClusterConfig`。
- **Bad**：直接将 36 位 UUIDv7 拼接为 `pcp-proj-<uuid>`（45 字符），导致 `<tag>---<service>-<namespace>.run.<domain>` 突破 RFC 1123 单段 63 字符上限，或让全局逻辑服务 `resourcemanager` 持有集群写权限预建 Namespace。

### 6. Tests Required

- `GOWORK=off go test -race -count=1 ./infra/k8s/... ./infra/location/...`：
  - 断言 `New` / `NewOptional` 与 `NewPool` / `NewPoolOptional` 不修改输入配置消息，且严格区分未配置与配置错误；
  - 断言 Cluster Secret 动态增删改热更新、产品白名单过滤、`local` 回退与同名 Secret 覆盖、坏 Secret 隔离及重复 `location` 字典序择优生效；
  - 断言 `WorkloadNSName` 与 `ScopedWorkloadNSName` 均输出定长 20 字符合法 DNS-1123 名称且零碰撞，`EnsureWorkloadNS` / `EnsureScopedWorkloadNS` 幂等创建与缺失标签补齐、`DeleteScopedWorkloadNS` 归属核验及异主 `ErrNamespaceConflict` 防劫持，以及 `IsInCluster` 本地与远端判定；
  - 断言 `location.Handler` 项目级路径校验、游标作用域绑定、`metadata` 注入与 `400`/`404` 状态码映射。

### 7. Wrong vs Correct

#### Wrong

```go
// 错误 1：直接拼接 36 位 UUID 作为 Namespace，叠加服务名与 Tag 后突破 63 字符 DNS 标签上限；
// 错误 2：在全局 rest.Config 上写死 Timeout，导致 Informer Watch 与容器日志流被 30s 强制断开。
ns := "pcp-proj-" + projectID
rc.Timeout = 30 * time.Second
```

#### Correct

```go
// 正确：通过共享连接池按产品白名单校验地域并幂等初始化 20 字符定长受控 Namespace；
// 单次 API 调用超时通过调用方 ctx 控制，保持底层 rest.Config 长流可用。
ns, err := pool.EnsureWorkloadNS(ctx, locationID, "cloudrun", projectID)
if err != nil {
    return err
}
```
