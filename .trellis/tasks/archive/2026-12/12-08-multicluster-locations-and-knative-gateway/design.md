# 技术设计：多集群连接池、Locations Mixin 与 Knative 数据面网关底座就绪

## 1. 架构概览与分层职责

遵循仓库「底层 SDK 客户端适配（`infra/k8s`）与后端中立协议处理器（`infra/location`）子包解耦，且避免根目录膨胀」的规范，本次任务分为三个正交模块，单向依赖、职责单一：

```text
proto/plateau/infra/k8s/v1/config.proto (message Cluster，仅 3 个真实运维字段)
                   │
                   ▼
api/gen/go/plateau/infra/k8s/v1
                   │
                   ▼
infra/k8s/ (纯 Kubernetes 基础设施适配包，零 Kratos / google.cloud.location 依赖)
├── client.go     (基础客户端：New / NewOptional / NewRESTConfig + 函数式 Option)
├── secret.go     (Labeled Cluster Secret 标准契约解析与校验)
├── pool.go       (NewPool / NewPoolOptional：SharedInformer 热更新池 + 本地回退)
└── namespace.go  (pcp-<16位base32> 定长命名 + EnsureWorkloadNamespace 按需幂等初始化)
                   │
                   │ 实现 location.Provider 只读地域数据源接口
                   ▼
infra/location/ (后端中立 AIP Locations Mixin 包，与 infra/k8s 平级解耦，不增加根目录项)
└── handler.go    (复用 google.cloud.location 标准消息的只读 ListLocations / GetLocation 处理器)

deploy/k8s/ & just/k8s.just (常数级「1 外 + 1 内」网关与离线控制器底座)
├── vendor/       (cert-manager v1.21.3 / envoy-gateway v1.10.0 / knative-serving & net-gateway-api v1.24.1)
├── gateway/      (单外部 plateau-gateway 新增 run-https 窗口 + 纯内网 ClusterIP plateau-internal-gateway + 三层超时)
├── knative/      (本地开发 knative-serving ConfigMap：config-network / config-domain / config-gateway)
└── overlays/     (local 与 prod 新增 plateau-run-wildcard-tls 覆盖 *.run.<domain> + 生产 Operator 配置参考)
```

---

## 2. `infra/k8s` 基础客户端与多集群连接池设计

### 2.1 极简配置契约（`proto/plateau/infra/k8s/v1/config.proto`）

严格剔除 `qps`、`burst`、全局 `request_timeout`（注：`client-go` 全局 `rest.Config.Timeout` 会截断 `Watch` 与 `GetLogs` 流，单次请求超时应由调用方 `ctx` 控制）以及冗余的默认地域名字段，与 `Redis`、`Kafka`、`OpenFGA` 等保持一致命名为 `message Cluster`：

```proto
syntax = "proto3";

package plateau.infra.k8s.v1;

import "servora/conf/v1/annotations.proto";

option go_package = "github.com/HoronLee/plateau/api/gen/go/plateau/infra/k8s/v1;k8spb";

// Cluster configures Kubernetes client access and multi-cluster discovery.
message Cluster {
  option (servora.conf.v1.section) = true;

  // Optional path to a kubeconfig file for out-of-cluster local debugging.
  // When empty, uses in-cluster service account credentials (falling back to KUBECONFIG / ~/.kube/config).
  string kubeconfig = 1;

  // Namespace in the management cluster storing Labeled Cluster Secrets.
  string namespace = 2 [(servora.conf.v1.field) = {default: "plateau"}];

  // Expose the management cluster itself as the default "local" workload region
  // when no explicit Cluster Secret overrides "local". Set false on dedicated prod control-plane clusters.
  bool local_fallback = 3 [(servora.conf.v1.field) = {default: "true"}];
}
```

### 2.2 基础客户端构造（`infra/k8s/client.go`）

对齐 `infra/redis`、`infra/meilisearch` 的 `New` / `NewOptional` 约定，并通过 Go 函数式 `Option` 提供代码级扩展而不污染配置文件：

- `type Option func(*clientOptions)`：
  - `WithQPS(qps float32, burst int) Option`（代码级默认 `QPS=50, Burst=100`）
  - `WithUserAgent(ua string) Option`
  - `WithRESTConfig(cfg *rest.Config) Option`（供单测注入内存/fake 配置）
- `NewRESTConfig(cfg *k8spb.Cluster, opts ...Option) (*rest.Config, error)`：
  - `cfg == nil` 时返回明确配置错误；克隆并执行 `cfg.Apply()`；
  - 若 `cfg.GetKubeconfig() != ""`，使用 `clientcmd.BuildConfigFromFlags("", path)` 加载指定文件；
  - 否则优先 `rest.InClusterConfig()`，在非集群宿主机环境回退读取 `KUBECONFIG` 环境变量或 `~/.kube/config`；
  - 应用 `clientOptions`（不设全局 `rest.Config.Timeout` 以保护长连接 Watch 与日志流）。
- `RESTConfigFromKubeconfig(raw []byte, opts ...Option) (*rest.Config, error)`：直接委托 `clientcmd.RESTConfigFromKubeConfig(raw)` 解析 kubeconfig YAML 字节流并应用 `Option`。
- `New(cfg *k8spb.Cluster, opts ...Option) (kubernetes.Interface, error)`：必选构造，返回 `*kubernetes.Clientset`。
- `NewOptional(cfg *k8spb.Cluster, opts ...Option) (kubernetes.Interface, error)`：可选降级构造——当 `cfg == nil` 时返回 `(nil, nil)`；已配置但凭据非法时返回 `(nil, err)`。

### 2.3 Labeled Cluster Secret 标准契约（`infra/k8s/secret.go`）

管理集群指定 `namespace`（默认 `plateau`）下的集群注册 `Secret` 契约：

| 位置 | 键名 | 必填 | 语义说明 |
| --- | --- | :---: | --- |
| Label | `plateau.dev/secret-type` | 是 | 固定值 `"cluster"`，供 Informer 服务端 `LabelSelector` 过滤 |
| Label | `plateau.dev/location` | 是 | 地域 ID（如 `asia-east1`），须满足小写 RFC 1123 标签语法 `[a-z0-9]([-a-z0-9]*[a-z0-9])?` 且非 `"-"` |
| Label | `capability.plateau.dev/<product>` | 按需 | 值为 `"true"` 时表示该地域集群准入对应云产品（如 `cloudrun`、`cloudsql`）；显式 Secret 采用严格白名单准入 |
| Label | `plateau.dev/in-cluster` | 否 | 值为 `"true"` 时复用当前管理集群 `*rest.Config`（供运维通过 Secret 精细覆盖本地集群的产品白名单与展示元数据） |
| Annotation | `plateau.dev/display-name` | 否 | 人类可读名称（如 `"华东 1（上海）"` 或 `"Asia East"`），为空时回退为 `location_id` |
| Annotation | `plateau.dev/location-labels` | 否 | JSON 对象 `map[string]string`，透出至对外 `Location.labels` |
| Data | `kubeconfig`（回退 `value`） | 条件必填 | 标准 Kubernetes `kubeconfig` YAML 字节流（`in-cluster != "true"` 时必填；`value` 键兼容 Cluster API `<cluster>-kubeconfig` Secret） |

### 2.4 动态热更新连接池与极简故障隔离（`infra/k8s/pool.go`）

- **构造入口**：
  - `NewPool(ctx context.Context, cfg *k8spb.Cluster, logger *slog.Logger, opts ...PoolOption) (*Pool, func(), error)`（必选）
  - `NewPoolOptional(ctx context.Context, cfg *k8spb.Cluster, logger *slog.Logger, opts ...PoolOption) (*Pool, func(), error)`（`cfg == nil` 时返回 `(nil, nil, nil)`）
  - `PoolOption` 支持 `WithManagementClient(kubernetes.Interface)`、`WithClientOptions(...Option)` 等测试与定制注入。
- **服务端过滤 Informer 与原子快照**：
  - 使用 `informers.NewSharedInformerFactoryWithOptions(mgmtClient, 0, informers.WithNamespace(ns), informers.WithTweakListOptions(...LabelSelector: "plateau.dev/secret-type=cluster"))` 仅监听目标 Secret，首次 `WaitForCacheSync` 完成后就绪，返回的 `cleanup` 函数关闭 Informer `stopCh`。
  - 每次 Secret `Add` / `Update` / `Delete` 事件重算当前 Lister 快照：
    1. 按 `secret.Name` 字典序升序遍历；
    2. 单个 Secret 缺少必填项、语法非法或 `kubeconfig` 解析失败时，记录 `slog.Error` 并跳过，**不阻塞主程序启动、不影响其他健康地域**；
    3. 同一 `location_id` 出现重复 Secret 时，保留字典序最前者并输出 `slog.Warn`；
    4. 若 `cfg.GetLocalFallback()` 为 `true` 且显式 Secret 中无 `"local"`，注入本地回退条目（`LocationID: "local"`, `DisplayName: "Local"`, 对全产品开放）；
    5. 凭据 SHA-256 指纹未变的地域直接复用已缓存的 `*rest.Config` 与 `kubernetes.Interface`，通过 `atomic.Pointer[poolSnapshot]` 原子切换快照（不预置超前的代际 Context 取消回调）。
- **核心查询与客户端获取方法**：
  - `RESTConfigFor(locationID, product string) (*rest.Config, error)`：返回 `rest.CopyConfig` 深拷贝（供后续 `app/cloudrun` 构造 Knative Client 或 `app/cloudsql` 构造 CNPG Client）；
  - `ClientFor(locationID, product string) (kubernetes.Interface, error)`：返回标准 K8s Typed Client（地域不存在或未对该产品开放统一返回 `ErrLocationNotFound`）；
  - 同时直接实现 `location.Provider` 的只读地域列表与单查方法。

---

## 3. 租户项目工作负载 Namespace 规范与按需幂等初始化（`infra/k8s/namespace.go`）

> **实现性质说明**：此处**不编写任何后台 Namespace Controller**，而是提供供下游地域化云产品在业务写请求路径中按需调用的同步幂等初始化方法 `EnsureWorkloadNamespace`。

1. **确定性定长命名算法**：
   - `WorkloadNamespaceName(projectID string) (string, error)`：
     - 去除首尾空白后校验 `projectID` 非空且不含 `'/'`；
     - 计算 `sum := sha256.Sum256([]byte(projectID))`，取前 10 字节（80 bits）采用小写无填充 RFC 4648 Base32（`a-z2-7`）编码为固定 16 字符；
     - 返回 `"pcp-" + encoded`（固定 **20 字符**，100% 满足 RFC 1123 DNS Label，为 `<tag>---<service>-<namespace>.run.<domain>` 63 字符单段上限留出 **42 字符**余量）。
2. **按需幂等创建与防劫持校验**：
   - `(*Pool).EnsureWorkloadNamespace(ctx context.Context, locationID, product, projectID string) (string, error)`：
     1. 计算 `nsName, err := WorkloadNamespaceName(projectID)` 并通过 `pool.ClientFor(locationID, product)` 获取目标地域客户端；
     2. `Namespaces().Get(ctx, nsName, ...)`：
        - 若 `apierrors.IsNotFound(err)`：直接 `Create` 携带标准 Labels 与 Annotation 的 `corev1.Namespace`并返回；若并发请求触发 `apierrors.IsAlreadyExists(err)`，重新 `Get` 进入下一步校验；
     3. **防劫持归属校验**：核对既有 Namespace 的 `Annotations["plateau.dev/project-id"]`——若缺失或不等于 `projectID`，立即返回 `ErrNamespaceConflict` 拒绝复用；
     4. **缺失标签幂等补齐**：核对受控 Labels（`plateau.dev/workload-namespace: "true"`、`plateau.dev/managed-by: "plateau"`，以及当 `validation.IsValidLabelValue(projectID) == nil` 时的 `plateau.dev/project-id: projectID`）；若已齐全则零写入直接返回，若缺失则 `Update` 补齐受控键值（保留其他已有 Labels/Annotations 不变）。

---

## 4. 后端中立的共享只读 `Locations` 处理器（`infra/location` 包）

将 Google AIP `Locations` 协议处理器独立于 `infra/k8s` 之外，置于同层级的 `infra/location/`（既避免项目根目录膨胀，又保持与 K8s 客户端解耦）：

1. **后端中立数据源接口（`infra/location/handler.go`）**：
   ```go
   // Descriptor describes one available location exposed by an infrastructure backend.
   type Descriptor struct {
       LocationID  string
       DisplayName string
       Labels      map[string]string
   }

   // Provider supplies available locations filtered by cloud product identifier.
   type Provider interface {
       ListLocations(product string) []Descriptor
       GetLocation(locationID, product string) (Descriptor, bool)
   }
   ```
   `*k8s.Pool` 直接实现 `location.Provider`（拷贝返回不可变 `Descriptor`），未来非 K8s 基础设施底座（如 PVE）亦可独立实现同一接口。
2. **标准消息签名与 AIP 语义（`infra/location/handler.go`）**：
   - 直接复用 `google.golang.org/genproto/googleapis/cloud/location`：
     - `type MetadataBuilder func(desc Descriptor) (*anypb.Any, error)`
     - `NewHandler(provider Provider, product string, opts ...Option) (*Handler, error)`
     - `(h *Handler) ListLocations(ctx context.Context, req *locationpb.ListLocationsRequest) (*locationpb.ListLocationsResponse, error)`
     - `(h *Handler) GetLocation(ctx context.Context, req *locationpb.GetLocationRequest) (*locationpb.Location, error)`
   - 使用 `go.einride.tech/aip/resourcename`（前置拦截前导/尾随 `/`）：
     - `ListLocations` 校验 `req.GetName()` 匹配 `"projects/{project}"`（非空且非 `"-"`），返回 `Location.name = "projects/{project}/locations/{location}"`；支持 `location_id` 升序排列、`page_size`（默认 100、上限 1000）+ Base64URL 不透明 `page_token` 分页，以及确定性轻量过滤（`location_id="<id>"`）；非法参数返回 Kratos `400 INVALID_ARGUMENT`；
     - `GetLocation` 校验 `req.GetName()` 匹配 `"projects/{project}/locations/{location}"`（均非空且非 `"-"`）；不存在或未对该产品开放返回 Kratos `404 NOT_FOUND`。
3. **下游云产品混入挂载方式**：
   - 阶段三 `app/cloudrun` 等服务在 `proto/plateau/<product>/v1/location.proto` 声明引用 `google.cloud.location` 消息的 `LocationService`（标注 `/v1/<product>/{name=projects/*}/locations` 与 `project#can_view` `AuthzRule.resource_name`），Go `service` 层直接嵌入 `*location.Handler` 即可零样板获得 HTTP、gRPC、OpenAPI、TypeScript 客户端与统一鉴权。

---

## 5. Knative 离线集成、常数级内外网关拓扑与三层超时治理

### 5.1 离线控制器清单与 `just/k8s.just`

- 在 `just/k8s.just` 增加 `KNATIVE_VERSION := env("KNATIVE_VERSION", "knative-v1.24.1")`，`just k8s::vendor` 下载固化至 `deploy/k8s/vendor/`：
  1. `knative-serving-crds.yaml`（上游 `serving-crds.yaml`）
  2. `knative-serving-core.yaml`（上游 `serving-core.yaml`）
  3. `knative-net-gateway-api.yaml`（上游 `net-gateway-api.yaml`）
  - 不引入上游 `gateway-api.yaml`（`v1.4.1`），沿用 `envoy-gateway.yaml`（`v1.10.0`）内置的 Gateway API `v1.6.1` CRD。
- `just k8s::bootstrap` 按 `cert-manager` -> `envoy-gateway` -> `knative-serving-crds` -> `knative-serving-core` -> `knative-net-gateway-api` 顺序幂等应用并 `kubectl wait` 就绪。

### 5.2 常数级「1 外 + 1 内」Envoy Gateway 拓扑与固定 Service 名

在 `deploy/k8s/gateway/gateway.yaml` 通过 `EnvoyProxy` 固定底层代理 Service 名称：

1. **唯一外部公网入口（对接唯一上游 LB）**：
   - `EnvoyProxy/plateau-envoy-proxy`（`namespace: plateau`）：`envoyService.type: LoadBalancer`、`name: envoy-plateau-gateway`，由 `GatewayClass/plateau-envoy` 引用。
   - `Gateway/plateau-gateway`：
     - `http`（`port: 80`, `protocol: HTTP`, `allowedRoutes.namespaces.from: Same`）：仅挂载 `plateau/http-to-https-redirect`，使外部 `http://*.run.*` 与 `http://*.plateau.*` 统一返回 `301 -> https://`；
     - `https`（`port: 443`, `protocol: HTTPS`, `hostname: "*.plateau.localhost"`, `certificateRefs: [plateau-wildcard-tls]`, `allowedRoutes.namespaces.from: Same`）：承载平台控制面路由；
     - `run-https`（`port: 443`, `protocol: HTTPS`, `hostname: "*.run.plateau.localhost"`, `certificateRefs: [plateau-run-wildcard-tls]`, `allowedRoutes.namespaces.from: Selector` 匹配 `plateau.dev/workload-namespace: "true"`）：承载租户容器公网 HTTPS 流量。
2. **集群内 `cluster-local` 私有入口（`ClusterIP`，不接上游 LB、零宿主机端口占用）**：
   - `EnvoyProxy/plateau-envoy-internal-proxy`（`namespace: plateau`）：`envoyService.type: ClusterIP`、`name: envoy-plateau-internal`，绑定 `GatewayClass/plateau-envoy-internal`。
   - `Gateway/plateau-internal-gateway`（`namespace: plateau`）：单 `http` Listener（`port: 80`, `Selector` 匹配 `plateau.dev/workload-namespace: "true"`），专供 Knative `local-gateways`。

### 5.3 数据面泛域名证书、Knative 配置分层与三层超时策略

1. **泛域名 TLS 证书（`Secret/plateau-run-wildcard-tls`）**：
   - `overlays/local/tls.yaml` 新增 `Certificate/plateau-run-wildcard-tls`（`*.run.plateau.localhost`，本地根 CA 签发），加入 `Tiltfile` `KEEP_LOCAL_TLS_OBJECTS` 与 `gateway_objects`；
   - `overlays/prod/certificate.yaml` 新增生产 `Certificate/plateau-run-wildcard-tls`（`*.run.example.com`），`overlays/prod/kustomization.yaml` 同步补充 `plateau-gateway` `https` / `run-https` Listener `hostname` 补丁。
2. **Knative 配置分层**：
   - 新增 `deploy/k8s/knative/`（仅由 `overlays/local` 引用），提供 `knative-serving` 的 `config-network`（`ingress-class: gateway-api.ingress.networking.knative.dev`、`domain-template: "{{.Name}}-{{.Namespace}}.{{.Domain}}"`、`tag-template: "{{.Tag}}---{{.Name}}"`、`default-external-scheme: "https"`、`external-domain-tls: "Disabled"`）、`config-domain`（`run.plateau.localhost: ""`）与 `config-gateway`（对接 `envoy-plateau-gateway` 与 `envoy-plateau-internal`，启用 `HTTPRouteRequestTimeout`）；
   - 新增 `deploy/k8s/overlays/prod/knative-serving.example.yaml` 供生产 `Knative Operator` 对齐，避免裸 ConfigMap 与生产 Operator 冲突。
3. **三层网关超时治理（`deploy/k8s/gateway/traffic-policy.yaml`）**：
   - 控制面常规 API：`plateau-gateway-traffic-policy` 维持指向 `plateau-gateway` `sectionName: https`（`requestTimeout: 30s`）；
   - 控制面流式子路由：新增 `plateau-streaming-traffic-policy` 指向 `HTTPRoute/admin-mcp-route`（`requestTimeout: 0s`、`maxStreamDuration: 0s`、`streamIdleTimeout: 300s`）；
   - 租户容器数据面：`run-https` 不挂载控制面 30s 策略，且 `config-gateway` 启用 `HTTPRouteRequestTimeout` 使租户 `HTTPRoute` 自动写入 `timeouts.request: 0s`，交由 Knative Revision `timeoutSeconds` 管控。

---

## 6. 关键权衡、兼容性与回滚考量

- **`infra/location/` 与 `infra/k8s/` 平级解耦**：既不增加仓库根目录长度，又使 `infra/k8s` 保持纯粹的 Kubernetes 客户端职责（与 `infra/openfga`、`infra/kafka`、`infra/cache` 分层一致），同时让 `infra/location` 可被任何基础设施后端复用。
- **不设全局 `rest.Config.Timeout`**：避免误杀 `SharedInformer` 长连接 Watch 与后续任务 3.1 的 `Pods().GetLogs` 容器实时日志流。
- **回滚方式**：`proto/plateau/infra/k8s/v1`、`infra/k8s` 与 `infra/location` 为纯新增包，未改动现有 5 个微服务代码；集群侧可通过卸载 `vendor/knative-*.yaml` 与回退 `deploy/k8s/gateway/` 恢复原单控制面网关状态。
