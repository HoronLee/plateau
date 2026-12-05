# Plateau 云平台跨阶段核心架构设计

> **维护原则**：本文件仅沉淀跨多个演进阶段复用的架构契约与职责划分；保持精炼，决策变更时原地修订，不堆砌具体业务字段或代码实现。

## 1. 南北向单一控制面网关与策略收敛

- **域名与同源拓扑**：
  - `id.plateau.*`：统一身份与 OIDC Provider（Plateau Account Center）。
  - `admin.plateau.*`：内部平台运营管理台（挂载 `admin-oidc-policy`）。
  - `console.plateau.*`：面向租户客户的统一云控制台（`Plateau Cloud Console`，挂载 `console-oidc-policy`；同源转发 `/v1/*` 至后端控制面服务，避免浏览器跨域 CORS 预检）。
  - `api.plateau.*`：面向 CLI、SDK、Terraform 与机器身份的统一控制面 API 入口（挂载唯一的 `cloud-api-jwt-policy`）。
- **单一控制面受众（Audience）与策略常数级规模**：
  - `resourcemanager`、`cloudrun`、`cloudsql`、`compute` 等所有面向租户的云产品 API 统一使用单一控制面受众（`https://api.plateau.*`），按正交的 AIP 资源路径前缀（`/v1/organizations*`、`/v1/projects/*/locations/*`）路由到对应微服务。
  - 全平台 `SecurityPolicy` 维持常数级（2 条控制台 `oidc` + 1 条云 API `jwt`），新增云产品微服务仅追加 `HTTPRoute` 路径规则，不随服务数线性膨胀策略文件。
- **MCP 路由与边缘流量治理（`BackendTrafficPolicy`）**：
  - MCP 入口独立于浏览器 OIDC 策略之外，由共享层 `transport/server/mcp` 处理 RFC 8707 受众令牌与 RFC 9728 `WWW-Authenticate` 元数据响应头。
  - 限流、超时、请求体上限及网关本地错误响应格式对齐（通过 `BackendTrafficPolicy` 的 `responseOverride` 配合 `source: Local`，仅将 Envoy 自身拦截产生的纯文本 `401`/`429` 覆写为平台标准 JSON 错误结构，不触碰后端业务错误响应）统一归口于 `deploy/k8s/gateway/` YAML 清单，业务代码零感知。

## 2. 三主体正交身份模型（对标 GCP IAM）

平台严格隔离三类执行主体，禁止将租户机器账号与平台内部服务合并：

| 主体（`ActorType`） | OpenFGA 类型 | 归属与生命周期 | 允许调用面 |
| --- | --- | --- | --- |
| `human` | `user:<id>` | 自然人账号，由 `identity` 托管 | 公开云控制面 API、控制台、个人中心、经授权的 Admin |
| `service_account` | `service_account:<id>` | 归属租户 `projects/{project}/serviceAccounts/{sa}`，由客户自助创建赋权 | 公开云控制面 API（与 `human` 共同组成 `TenantClaims`，在业务 `.fga` 中并列授权） |
| `service` | `service:<client_id>` | 归属云平台自身的微服务身份（对标 GCP Service Agent），静态配置编排 | 仅限集群内东西向平台内部特权 RPC；公开租户 API 严格拒绝该类型以防越权 |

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

## 5. 多集群调度拓扑、免套娃 CRD 原则与 Knative 使用范围

- **`Org / Project` 与 `Region / Zone` 物理映射**：
  - `Organization` 与 `Project` 为纯逻辑多租户归属与权限单位，与地理位置完全解耦；`Location` 路径段承载 `Region`（`1 Region = 1 独立 K8s 集群 / *rest.Config`）或 `Zone`（集群内带有 `topology.kubernetes.io/zone` 标签的物理节点组）。
  - **声明式多集群连接池**：不设中心化“K8s 代理微服务”（避免单点瓶颈与跨业务类型耦合），也不将高特权集群 `kubeconfig` 落库至无状态的 `admin` 服务；通过 K8s `ConfigMap`（地域元数据）+ `Secret`（集群凭据）声明式挂载公共 `*rest.Config` 路由池（单集群开发直接映射 `InClusterConfig`），供各云产品服务按 `location` 直连。
- **免套娃自造 CRD 原则（薄封装下游 Operator）**：
  - 业务元数据的唯一真相源保存在各云微服务自身的 PostgreSQL 库中（向底层 K8s 提交资源时仅通过 `plateau.dev/*` Labels/Annotations 打标关联）。
  - 凡底层已有成熟开源 Operator（Knative Serving、CNPG、KubeVirt、CAPI）的产品，控制面微服务像调用 OpenFGA / Redis 一样在自身 `internal/data/` 薄封装官方 Typed Client 与 Informer 直接编排原生 CR，**不用 `kubebuilder` 重复包裹二层业务 CRD（如 `PlateauCloudApp`）**，消除 PostgreSQL 与 etcd 双数据源同步复杂性。
- **PCR（`cloudrun`）中 Knative 的严格裁剪范围**：
  - 集群侧仅启用 **`Knative Serving + net-gateway-api`** 以直接驱动现有 `Envoy Gateway`；明确**不引入** `Knative Eventing`、集群侧 `Functions` 组件、`kn` CLI 封装及额外网关（开发试运行经 `deploy/k8s/vendor/` 离线安装，生产交由 `Knative Operator` 托管）；批处理 `Job` 直接映射为 K8s 原生 `batch/v1 Job`。
  - `knative.dev/serving` 客户端严格封闭在 `app/cloudrun/service/internal/` 内部，不下沉至根 `infra/`；包含 `admin` 在内的其他服务一律通过公开 Proto gRPC/HTTP 接口访问 `app/cloudrun`，严禁跨服务直接读写底层 Knative CR。
