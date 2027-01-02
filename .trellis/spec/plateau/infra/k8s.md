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
  - `ProjectNsRule{Product, Prefix}`：`Name(projectID)`、`Verify(obj, projectID, location)`、`Get(ctx, client, projectID, location)`、`Ensure(ctx, client, projectID, location)`。
  - `ScopedNsRule{Product, Prefix}`：`Name(projectID, scope)`（`scope` 最长 `MaxNamespaceScopeLength = 40`）；`Get`、`Ensure` 和 `Delete` 接受 `(ctx, client, projectID, scope, location, ownerUID)`。两类 `Get` / `Ensure` 返回 `(*corev1.Namespace, error)`，`Delete` 返回 `(gone bool, err error)`。
  - `IdentityCode(parts ...string) string`：每段 UTF-8 前写大端 4 字节长度，SHA-256 前 10 字节转小写无填充 Base32。多字段派生名始终包含摘要，避免单纯拼接造成歧义；归属仍按原始身份验证。
  - 元数据常量：`MetadataKeyProduct`（`plateau.dev/product`）、`MetadataKeyScope`（`plateau.dev/scope`）
  - `ProtoTimestamp(t time.Time) *timestamppb.Timestamp`
  - 容器日志流式分批读取（`infra/k8s/pod_logs.go`）：
    - `StreamPodLogs(ctx context.Context, client kubernetes.Interface, opts PodLogStreamOptions, onPing func() error, emit func(PodLogChunk) error) (sent bool, truncated bool, err error)`
    - `ReadLineUnbounded(r *bufio.Reader) (string, error)`（无 `bufio.Scanner` 64 KiB 单行上限）
- 后端中立地域只读处理器（`infra/location`，契约源 [location.proto](../../../../proto/plateau/location/v1/location.proto)）：
  - `type Provider interface { ListLocations(product string) []Descriptor; GetLocation(locationID, product string) (Descriptor, bool) }`
  - `type MetadataBuilder func(desc Descriptor) (map[string]string, error)`
  - `NewHandler(provider Provider, product string, opts ...Option) (*Handler, error)`
  - `(*Handler).ListLocations(ctx context.Context, req *locationv1.ListLocationsRequest) (*locationv1.ListLocationsResponse, error)`
  - `(*Handler).GetLocation(ctx context.Context, req *locationv1.GetLocationRequest) (*locationv1.Location, error)`

### 3. Contracts

- **配置克隆与长流安全**：`NewRESTConfig` / `NewPool` 先深克隆 `cfg` 再执行 `Apply()`，不修改调用方输入对象；`rest.Config` 代码级默认注入 `QPS=50, Burst=100`（可由 `WithQPS` 覆盖），**禁止设置全局 `rest.Config.Timeout`**，避免截断 `SharedInformer` 长连接 Watch 与 `Pods().GetLogs` 容器实时日志流。`StreamPodLogs` 默认按 `64` 行或 `80ms` 攒批刷新、每 `20s` 触发心跳回调、单流上限 `8 MiB` 安全截断，支持 `Follow`、`Previous`、`TailLines` 与 `Timestamps`。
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
  - `internal/ns` 声明产品规则。项目码 `H` 为不可变项目 ID 的 SHA-256 前 10 字节转无填充小写 Base32。管理 `ns.DevOps` → `pdo-H`，构建 `ns.DevOpsCI` → `pdoi-H`，部署 `ns.DevOpsCD` → `pdod-H-<envID>`（环境 ID 最长 40，总长最多 62），运行 `ns.CloudRun` → `pcr-H`。纯读只用 `Get` / `Verify`，项目创建不分配空间。
  - 名称和 `plateau.dev/` 下的 `managed-by=plateau`、`product` 标签及完整 `project-id` 注解必须匹配。合规 `project-id`（`<=63` 字符标签值）在首次创建时额外写入筛选标签，不通过额外 `Update` 回补既有空间标签。管理和 CI 传空地域，地域工作负载（`pdod-*`、`pcr-*`）带 `location` 注解和 `workload-namespace=true` 标签。CD 额外核对 `scope` 标签与 `owner-uid` 注解，首次绑定后在 `EnvStatus` 记录目标物理集群 `targetClusterUID`。
  - `Ensure` 遇并发创建重读核验归属。`Delete` 仅以已核验的 Namespace `metadata.uid` 作为 `Preconditions{UID}` 发起条件删除，仍在终止时返回 `gone=false`，只有已确认目标集群返回 `NotFound` 才算回收完毕。来源不可核实或集群失联时保留 Finalizer。
  - **本地集群判定（`Pool.IsInCluster`）**：校验地域与产品准入后，返回该地域是否复用管理集群本地凭据（`local_fallback` 合成的 `"local"` 或显式标注 `plateau.dev/in-cluster: "true"` 的 Secret）。
- **地域查询挂载契约**：`infra/location` 与 `infra/k8s` 解耦（`infra/k8s` 零 Kratos 依赖，`*k8s.Pool` 实现 `location.Provider`）；全平台地域化云产品统一采用项目级路径 `projects/{project}/locations/{location}`，通过在各自 `proto/plateau/<product>/v1/location.proto` 引用平台原生零 `Any` 的 `plateau.location.v1` 消息（严禁直接 import 或 vendor `google.cloud.location`）并结合 `project` 级 `AuthzRule.resource_name` 挂载 `*location.Handler`。

### 4. Validation & Error Matrix

| 条件 | 行为 |
| --- | --- |
| `NewOptional` / `NewPoolOptional` 输入 `cfg == nil` | 返回 `(nil, nil)` / `(nil, nil, nil)` |
| 单个 Cluster Secret 缺少 `plateau.dev/location`、标签语法非法、JSON 注解损坏或 `kubeconfig` 解析失败 | 记录 `slog.Error` 并跳过该 Secret，不阻塞控制面启动与其他健康地域 |
| 多个 Cluster Secret 声明相同 `plateau.dev/location` | 按 `secret.Name` 字典序升序保留首个有效 Secret，其余记录 `slog.Warn` 忽略 |
| 请求未开放对应 `product` 或不存在的 `locationID` | `ClientFor` / `RESTConfigFor` 返回 `ErrLocationNotFound`；`location.Handler.GetLocation` 返回 `404 NOT_FOUND` |
| 同名 Namespace 的受管标记、项目、产品、地域、作用域或 `owner-uid` 不匹配 | `ErrNamespaceConflict`；拒绝接管或清理，不能按缺失资源处理 |
| `ListLocations` / `GetLocation` 资源路径非相对项目路径、含首尾 `/`、携带通配符 `"-"`、非法 `filter` 或跨项目复用 `page_token` | 返回 `400 INVALID_ARGUMENT` |

### 5. Good / Base / Bad Cases

- **Good**：CloudRun 首次写入时校验地域能力，使用 `ns.CloudRun.Ensure`；DevOps 仅部署时创建管理与环境空间，不创建 CI 空间。
- **Base**：本地单集群开发不创建任何 Cluster Secret，保持默认 `local_fallback: true`，所有云产品自动发现 `"local"` 地域并复用 `InClusterConfig`。
- **Bad**：根据名称前缀认领资源、让 ResourceManager 为所有项目预建空间或在查询时调用 `Ensure`。

### 6. Tests Required

- `GOWORK=off go test -race -count=1 ./infra/k8s/... ./internal/ns ./infra/location/...` 及 `just controller::test`：
  - 断言 `New` / `NewOptional` 与 `NewPool` / `NewPoolOptional` 不修改输入配置消息，且严格区分未配置与配置错误；
  - 断言 Cluster Secret 动态增删改热更新、产品白名单过滤、`local` 回退与同名 Secret 覆盖、坏 Secret 隔离及重复 `location` 字典序择优生效；
  - 断言名称跨用途隔离，超长项目 ID 仅写注解，普通查询不写入；触发并发创建、同名异主冲突与 UID 条件删除及 `Terminating` 等待，核对不会覆盖或误删；保留 `IsInCluster` 本地与远端判定；
  - 断言 `location.Handler` 项目级路径校验、游标作用域绑定、`metadata` 注入与 `400`/`404` 状态码映射。

### 7. Wrong vs Correct

#### Wrong

```go
// 错误 1：拼出名称便直接写入，未核对来源；
// 错误 2：在全局 rest.Config 上写死 Timeout，导致 Informer Watch 与容器日志流被 30s 强制断开。
namespace := "project-" + projectID
rc.Timeout = 30 * time.Second
```

#### Correct

```go
// 在写路径选定客户端并校验受管空间；单次超时由调用方 ctx 控制。
client, err := pool.ClientFor(locationID, ns.CloudRun.Product)
if err != nil {
    return err
}
space, err := ns.CloudRun.Ensure(ctx, client, projectID, locationID)
if err != nil {
    return err
}
```
