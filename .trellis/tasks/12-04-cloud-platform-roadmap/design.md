# Plateau 云平台跨阶段核心架构设计

> **维护原则**：本文件仅沉淀跨多个演进阶段复用的架构契约与职责划分；保持精炼，决策变更时原地修订，不堆砌具体业务字段或代码实现。

## 1. 南北向网关拓扑：控制面策略收敛与租户数据面隔离

- **控制面域名与同源拓扑**：
  - `id.plateau.*`：统一身份与 OIDC Provider（Plateau Account Center）。
  - `admin.plateau.*`：内部平台运营管理台（挂载 `admin-oidc-policy`）。
  - `console.plateau.*`：面向租户客户的统一云控制台（`Plateau Cloud Console`，挂载 `console-oidc-policy`；同源转发 `/v1/<service>` 至后端控制面服务，避免浏览器跨域 CORS 预检）。
  - `api.plateau.*`：面向 CLI、SDK、Terraform 与机器身份的统一控制面 API 入口（挂载唯一的 `cloud-api-jwt-policy`）。
- **单一控制面受众（Audience）与常数级安全策略**：
  - `resourcemanager`、`cloudrun`、`cloudsql`、`compute` 等所有面向租户的云产品 API 统一使用单一控制面受众（`https://api.plateau.*`），按正交的 `/v1/<service>` 路径前缀（如 `/v1/resourcemanager`、`/v1/cloudrun`）分发到对应微服务。
  - 全平台控制面 `SecurityPolicy` 维持常数级（2 条控制台 `oidc` + 1 条云 API `jwt`），新增云产品微服务仅在 `cloud-api-route`、`cloud-api-docs-route` 与 `console-app-route` 追加路由规则，不随服务数线性膨胀策略文件。
- **租户容器数据面域名与静态跨 Namespace 网关挂载**：
  - **二级子域空间隔离（免购第二根域名）**：租户托管工作负载的默认访问入口统一收敛在同一根域名下的 `*.run.<domain>`（本地开发 `*.run.plateau.localhost`，多地域集群可按需采用 `*.<region>.run.<domain>`），与控制面官方子域物理隔离，防止保留前缀抢占与主域 Cookie 污染；采用单层连字符扁平模板（`{{.Name}}-{{.Namespace}}.run.<domain>` 及灰度预览 `{{.Tag}}---...`），使单张 `*.run.<domain>` 通配符 TLS 证书即可覆盖全部服务与流量标签。
  - **静态基础设施放行（常数级「1 外 + 1 内」网关）**：全集群对外仅单 `Gateway/plateau-gateway` 对接唯一上游 LB（控制面 `https` 窗口保持 `from: Same`，数据面 `run-https` 窗口绑定独立泛域名 `Certificate` 并通过 `allowedRoutes.namespaces.from: Selector` 仅放行带有 `plateau.dev/workload-namespace: "true"` 标签的租户工作负载 Namespace 自动挂载 `HTTPRoute`），另设纯内网 `ClusterIP` `Gateway/plateau-internal-gateway` 承接 Knative `local-gateways`（`cluster-local` 私有流量）；严禁控制面微服务在运行时动态修改集群 `Gateway` 或 TLS 证书资源。
- **MCP 路由与边缘流量治理（`BackendTrafficPolicy`）**：
  - MCP 入口独立于浏览器 OIDC 策略之外，由共享层 `transport/server/mcp` 处理 RFC 8707 受众令牌与 RFC 9728 `WWW-Authenticate` 元数据响应头。
  - 全局 `BackendTrafficPolicy` 统一维护连接/请求默认超时、本地限流以及网关本地 `401`/`429` 标准 JSON 错误覆写（限定 `source: Local`，不触碰后端业务错误响应）；对容器实时日志流（SSE）等长连接子路由，通过路由级 `BackendTrafficPolicy` 单独豁免全局 30s 请求总超时。

## 2. 三主体正交身份、OpenFGA 状态排除与 AIP 多段资源名鉴权

- **三类执行主体严格隔离（对标 GCP IAM，禁止将租户机器账号与平台内部服务合并）**：

| 主体（`ActorType`） | OpenFGA 类型 | 归属与生命周期 | 允许调用面 |
| --- | --- | --- | --- |
| `human` | `user:<id>` | 自然人账号，由 `identity` 托管 | 公开云控制面 API、控制台、个人中心、经授权的 Admin |
| `service_account` | `service_account:<id>` | 归属租户 `projects/{project}/serviceAccounts/{sa}`，由客户自助创建赋权 | 公开云控制面 API（与 `human` 共同组成 `TenantClaims`，在业务 `.fga` 中并列授权） |
| `service` | `service:<client_id>` | 归属云平台自身的微服务身份（对标 GCP Service Agent），静态配置编排 | 仅限集群内东西向平台内部特权 RPC；公开租户 API 严格拒绝该类型以防越权 |

- **OpenFGA 租户冻结与软删除排除（免跨服务同步查询）**：
  - 在 `manifests/openfga/resourcemanager.fga` 中通过 `frozen`（组织被平台冻结）与 `deleted`（项目被软删除）配合 OpenFGA 原生 `but not` 差集运算定义有效权限（如项目写权限排斥 `deleted or frozen from organization`，常规读权限排斥 `deleted`），由 `resourcemanager` 在冻结/解冻、软删/恢复时幂等同步状态元组。
  - 各下游云产品（`cloudrun`、`cloudsql` 等）无需在每次写请求中跨服务 RPC 回调 `resourcemanager` 查询组织/项目状态，仅凭标准 OpenFGA 鉴权检查即可统一阻断不存在项目、已软删除项目与已冻结组织的非法操作（按公有云惯例返回 `403 PERMISSION_DENIED`）。
- **基于 `go.einride.tech/aip/resourcename` 的统一资源名解析与中间件鉴权**：
  - 代码生成插件基于 Go 官方 `google.golang.org/protobuf/compiler/protogen` 构建（不引入已停更的 `protoc-gen-star`）；凡涉及 AIP-122 资源名模板校验、扫描与变量提取，在 `protoc-gen-plateau-crud`、`protoc-gen-plateau-authz` 与 `security/authz/openfga` 运行时中统一复用 `go.einride.tech/aip/resourcename`，消除手写路径解析轮子。
  - `AuthzRule` 支持为多级资源路径字段（如 `projects/{project}/locations/{location}/services/{service}`）声明资源名匹配模板提取目标裸 ID（如 `{project}`），使下游云产品在路由中间件层一步完成身份提取与 OpenFGA 鉴权，免除 `biz` 层重复鉴权样板。
- **微服务 Kubernetes RBAC 最小权限隔离**：
  - 遵循每个微服务独立 K8s `ServiceAccount` 与最小权限原则：凡需操作 Kubernetes API 的云产品服务（如 `cloudrun`、`cloudsql`、`pke`）必须声明专属 K8s `ServiceAccount` 与最小范围 `Role` / `ClusterRole`，绝不与无集群编排职责的控制面服务共享高权限凭据。

## 3. 东西向隔离与安全职责分层（Cilium eBPF + 应用层 ReBAC）

- **CNI 与网格取舍**：
  - **不引入 Istio Sidecar 服务网格**，避免双倍 Envoy 内存开销与本地开发集群割裂。
  - 本地单机开发保持 CNI 无关（OrbStack / 默认 k3s Flannel 开箱即用）；自建服务器与生产多租户集群优先采用 **Cilium eBPF**（eBPF Socket 级负载均衡取代 `kube-proxy`、按需开启 WireGuard 节点间透明加密）。
  - **多租户网络隔离与 Egress 私网封禁（后期安全加固，不阻塞前期业务开发）**：在多租户工作负载正式对外开放前，通过 `NetworkPolicy` 同时收敛入向（保护 `plateau` 控制面与中间件端口）与租户 Namespace 出向 Egress（放行公网、封禁 `10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`169.254.169.254` 等集群私网段，防 SSRF 横向渗透）。
- **运维网络层与应用安全层的正交分工**：
  - **运维/CNI 层（Cilium）**：负责「链路防窃听加密」与「Pod/Namespace 端口级连通白名单」，微服务代码零内网 TLS 证书管理负担。
  - **应用安全层（JWT + OpenFGA）**：负责 CNI/mTLS 无法替代的三大能力——① 基于资源层级、继承与组织冻结状态的细粒度图关系授权（ReBAC）；② 跨跳终端操作者（`human` / `service_account`）身份传递与审计归因；③ 南北向外部调用方（无集群内网格证书）与本地开发环境的完全一致鉴权体验。

## 4. 镜像仓库双轨物理隔离

- **开发与底座镜像仓**（如开发机 `127.0.0.1:5000` KEP-1755 本地回环 Registry、生产外部 `ghcr.io` 或独立运维仓）与未来**面向租户的业务制品仓**（Artifact Registry / Harbor）严格分离。
- 集群冷启动与控制面组件严禁依赖运行在集群内且依赖 `identity` OIDC 鉴权的业务镜像仓，从根源消除自举死锁。

## 5. 多集群连接池、`Locations` Mixin、声明式调谐与 Knative 使用范围

- **`Locations` Mixin 与 Argo CD 式 Labeled Cluster Secret 连接池**：
  - `Organization` 与 `Project` 为纯逻辑多租户归属与权限单位，与地理位置完全解耦；`Location` 路径段承载 `Region`（`1 Region = 1 独立 K8s 集群 / *rest.Config`）或 `Zone`（集群内带 `topology.kubernetes.io/zone` 标签的物理节点组）。
  - **不设独立 Location 微服务，不引入 Rancher 等重型多集群管理平台**（避免重叠的身份/RBAC 体系与代理转发开销）：
    - **对外 API**：对齐 `googleapis` `google.cloud.location.Locations`（`ListLocations` / `GetLocation`）Mixin，通过平台后端中立包 `infra/location` 的共享只读处理器内嵌至各地域化云产品服务（统一采用项目级路径 `projects/{project}/locations/{location}`），按产品过滤返回可用地域及产品专属元数据。
    - **底层连接池与工作负载沙箱**：参照 Argo CD / Cluster API 工业实践，在管理集群通过带 `plateau.dev/secret-type: cluster` 标签与 `capability.plateau.dev/<product>: "true"` 产品白名单的原生 K8s `Secret`（标准 `kubeconfig` / `value` YAML）声明各工作负载集群凭据与地域元数据，由 `infra/k8s` 基于 `k8s.io/client-go` `SharedInformer` 动态热加载 `*rest.Config` 路由池（本地单集群开发默认零配置回退 `rest.InClusterConfig()` 暴露 `"local"`）；每个租户 Project 在目标地域集群按需幂等初始化唯一共享的 20 字符定长工作负载 Namespace（`pcp-<16位小写base32(sha256(project_id)[:10])>`，打上 `plateau.dev/workload-namespace: "true"` 标签并在 `plateau.dev/project-id` 注解固化归属）。
- **免套娃自造 CRD 与声明式状态调谐优先（免双状态机）**：
  - 业务元数据的唯一真相源保存在各云微服务自身的 PostgreSQL 库中（向底层 K8s 提交资源时通过 `plateau.dev/*` Labels/Annotations 打标关联）。
  - 凡底层已有成熟开源 Operator（Knative Serving、CNPG、KubeVirt、CAPI）的产品，控制面在自身 `internal/data/` 薄封装官方 Typed Client 与 Informer 直接编排原生 CR，**不用 `kubebuilder` 重复包裹二层业务 CRD**。
  - **异步模型分层（K8s 声明式状态投影 + Asynq 通用队列传输 + 零 `Any` 强类型 `plateau.lro.v1`）**：
    - 底层由 K8s Operator 持续调谐的常规资源期望态变更（如 CloudRun `Service` 部署切流），直接通过资源自身的 `reconciling`、`observed_generation` 与 `conditions` 投影收敛进度，避免在 K8s 控制器外叠加数据库双状态机。
    - **第一层通用任务队列（`infra/asynq` + `transport/server/asynq`）**：采用 100% MIT 开源的 `hibiken/asynq` 直接复用 `infra/redis` `*redis.Client`（保持 `../servora` 微内核零 Redis 依赖，不设多余 YAML 配置段），按代码级 `<namespace>:<queue>` 强制隔离多服务队列，直接透传原生 `asynq.Option` / `Inspector` / `asynq.Config`，支撑即发即忘短任务、多条同类型声明式周期定时任务（Cron）及按需扩展的 `asynq.Group` 批处理聚合。
    - **第二层可追踪长任务（`plateau.lro.v1.Operation` + `infra/lro`）**：面向备份导出、PITR 恢复、主从切换、快照克隆等租户可感知长耗时操作，摒弃 `google.longrunning.Operation` 的 `google.protobuf.Any`（消除 OpenAPI / TypeScript / MCP 类型擦除）、`google.rpc.Status`（`OperationError` 直接对齐平台 Kratos `{ code, reason, message, metadata }` 契约）及长轮询 `WaitOperation`；各消费服务通过 `infra/lro/ent` `OperationMixin` 在自身 PostgreSQL 库维护 `operations` 持久化真相源（历史记录默认永久保留，Redis 队列临时态完成后快速过期），业务在数据库事务（对齐 Ent `sql/execquery` 与 `database/sql`）内落库后即时以幂等 `asynq.TaskID(opID)` 入队并辅以 15s 兜底补投自愈，同时复用 Redis Pub/Sub 原生提供单/多副本一致的 `Get/List/Cancel/Watch`（SSE 实时流）。
- **PCR（`cloudrun`）职责聚焦与 Knative 严格裁剪范围**：
  - 集群侧仅启用 **`Knative Serving + net-gateway-api`** 直接驱动现有 `Envoy Gateway`；明确**不引入** `Knative Eventing`、集群侧 `Functions` 组件、`kn` CLI 封装及额外网关（开发经 `deploy/k8s/vendor/` 离线安装，生产交由 `Knative Operator` 托管）；批处理 `Job` 直接映射为 K8s 原生 `batch/v1 Job`。
  - 自动扩缩容与缩容到 0 完全委托 Knative KPA 原生注解；v1 容器实时排障日志直接基于 K8s 原生 `Pods().GetLogs` 流式读取（配合 Knative 缩容 Pod 短暂保留窗口，不前置重型多租户日志采集管线）。
  - `knative.dev/serving` 客户端严格封闭在 `app/cloudrun/service/internal/` 内部，不下沉至根 `infra/`；包含 `admin` 在内的其他服务一律通过公开 Proto gRPC/HTTP 接口访问 `app/cloudrun`，严禁跨服务直接读写底层 Knative CR。
