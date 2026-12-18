# Plateau 平台共用架构

> [PlateauRoadMap](prd.md) 维护产品顺序。本文保留各业务共用的安装、网关、授权、集群和运维约定。DevOps 的[交付顺序](../DevOpsRoadMap/prd.md)与[业务设计](../DevOpsRoadMap/design.md)单独维护。

平台统一运行在 Kubernetes 上，使用 Kustomize 管理清单，开发环境通过 Tilt 在 OrbStack 或 k3s 上运行。服务发现使用 Servora 的 Kubernetes 注册中心。Account Center、ResourceManager、Admin、Audit 和 Cloud Console 为各底座产品与上层场景业务提供统一身份、租户治理、审计和可按部署场景灵活裁剪的工作台入口。

### 小团队自部署

团队管理员应能按一份安装指南或脚本完成 Plateau 自举。具体安装工具和支持规格待实测。[Tilt 快速启动](../../../deploy/k8s/README.md#L32-L41)用于平台开发，正式自部署应使用已发布的镜像与安装资产，不要求编译源码或运行 Tilt。发行前按组件与分发方式核查许可证和再分发义务。

1. **先检查，再变更**。区分新装 K3s 与复用已有集群。检查节点架构、可分配 CPU 和内存、磁盘、持久存储、镜像源、DNS、证书信任和入口端口。K3s 默认 [Traefik 和 ServiceLB](https://docs.k3s.io/networking/networking-services/) 可能占用 80、443。新装按现有网关方案预留端口；复用时报告冲突和可选操作，不自动移除已有入口。
2. **管理员只提供环境特有的信息**。选择入口域名或内网地址、可用存储和必要凭据。由安装流程按依赖顺序准备共享设施、控制器、默认构建环境与测试部署目标，检查组件就绪并提供首次登录方式。重复执行不能重置管理员、仓库、密钥或持久数据。
3. **以真实首发确定容量**。记录平台空闲、一次构建并部署测试应用时的 CPU、内存与磁盘峰值、可用构建并发和硬件架构。按实测公布建议规格。[K3s 自身的最低要求](https://docs.k3s.io/installation/requirements)不含整套 Plateau 和用户工作负载。自部署验收需另用支持的 Linux/K3s 拓扑验证，不能从本地 Tilt 结果推断。

### 集群组件的安装与运维

Kustomize 组织分环境清单。需要长期自动处理组件升级、修复或配置变更时，再增加负责该组件的 [Operator](https://kubernetes.io/docs/concepts/extend-kubernetes/operator/)。同一资源的期望配置只交给一方维护。判断依据是平台需要接管哪些日常运维工作。

| 组件 | 目标选型 | 管理范围 |
| --- | --- | --- |
| PostgreSQL、Redis、ClickHouse | 开发环境沿用现有清单。生产可接入外部实例，由提供方管理生命周期。平台配置地址、凭据和所需初始化 | 自管数据服务出现明确的备份恢复、扩容或升级需求时，逐项评估对应 Operator |
| Knative Serving | 切换到 [Knative Operator](https://knative.dev/docs/install/operator/knative-with-operators/)，由 `KnativeServing` 管理 Serving 和 `net-gateway-api` | 保留 Envoy Gateway 和现有服务。迁移步骤见[基础设施任务](../12-18-devops-infra/implement.md#b-knative-接管) |
| Tekton | Kustomize 安装 Operator 并提交配置 CR，由 Operator 维护选定的组件。PaC 按上游安装方式独立部署 | 固定版本后核对 profile、组件启停和清理方式，详见 [Tekton 组件取舍](../DevOpsRoadMap/design.md#tekton-组件取舍) |
| Argo CD | Kustomize 安装 [Argo CD Operator](https://argocd-operator.readthedocs.io/en/latest/install/manual/)，以 `ArgoCD` CR 管理一套控制面 | 该实例可[注册多个目标集群](https://argo-cd.readthedocs.io/en/stable/operator-manual/cluster-management/)。每个 `argoproj.io/Application` 指向一个集群与目标 Namespace，实例数和组件副本数独立规划 |
| Plateau Controller | 一个独立 Manager 维护平台 Application 等自研资源，Go 类型与现有服务共用根模块 | 权限范围、故障隔离或发布节奏确实需要独立时再拆分进程 |

**Knative 接管**。原 [bootstrap](../../../just/k8s.just#L36-L46) 分别安装 Serving CRD、核心组件和网络层。迁移时由 `KnativeServing.spec.version` 指定受支持的 Serving 版本，启用 `spec.ingress.gateway-api.enabled`。[七组现有配置](../../../deploy/k8s/knative/configmaps.yaml#L1-L95)转入 `spec.config`，停止直接管理对应 ConfigMap。保留各环境的域名、路由和观测配置。

**Revision 留存**。本地和生产统一把 `spec.config.gc.retain-since-create-time` 设为 `72h`。最近活跃保护期仍为 `15h`，每个 Configuration 保留的非活跃版本数仍为最少 5 个、最多 50 个。三天是按创建时间判断是否可回收的阈值。应用日志的 [ClickHouse TTL](../../../deploy/k8s/otel/configs/otel-application-logs.yaml#L83) 和 PCR 查询窗口仍为七天。旧 Revision 回收后，PCR 可能无法再通过该版本回查尚未过期的日志。详见[接管与回收规则](../12-18-devops-infra/design.md#revision-回收策略)。

[Operator 管理 Serving 和 Gateway API 适配层](https://knative.dev/docs/install/operator/configuring-serving-cr/)。Envoy Gateway、内外 Gateway、DNS 和证书仍由平台提供。迁移验收需核对 `spec.config.gateway` 中两套 Gateway 名称和服务地址，分别验证公开域名、内部路由和缩零唤醒。

## 1. 南北向网关拓扑：控制面策略收敛与租户数据面隔离

相关调研：[公网接入、云负载均衡与 PCR 域名路由](research/public-internet.md)。

- **控制面域名与同源拓扑**：
  - `id.plateau.*`：统一身份与 OIDC Provider（Plateau Account Center）。
  - `admin.plateau.*`：内部平台运营管理台（挂载 `admin-oidc-policy`）。
  - `console.plateau.*`：面向租户客户的统一云控制台（`Plateau Cloud Console`，挂载 `console-oidc-policy`；同源转发 `/v1/<service>` 至后端控制面服务，避免浏览器跨域 CORS 预检）。
  - `api.plateau.*`：面向 CLI、SDK、Terraform 与机器身份的统一控制面 API 入口（挂载唯一的 `cloud-api-jwt-policy`）。
- **单一控制面受众（Audience）与常数级安全策略**：
  - `resourcemanager`、`cloudrun` 和规划中的 `devops` 统一使用控制面受众 `https://api.plateau.*`，按 `/v1/<service>` 分发至对应微服务。Forgejo 的浏览器登录使用独立 OIDC 客户端，Git 协议、OCI 客户端和 Webhook 各自使用对应的认证方式。
  - 全平台控制面 `SecurityPolicy` 维持常数级（2 条控制台 `oidc` + 1 条云 API `jwt`），新增云产品微服务仅在 `cloud-api-route`、`cloud-api-docs-route` 与 `console-app-route` 追加路由规则，不随服务数线性膨胀策略文件。
- **租户数据面与控制面隔离**：
  - 平台统一管理 Envoy Gateway 和 TLS 证书。`plateau-gateway` 对接唯一的上游负载均衡器，控制面与租户工作负载使用不同的域名、监听器和证书。`plateau-internal-gateway` 仅通过 `ClusterIP` 提供集群内部访问。
  - 控制面监听器只接收同一 Namespace 的路由（`from: Same`）。租户监听器通过 `allowedRoutes.namespaces.from: Selector` 仅允许标有 `plateau.dev/workload-namespace: "true"` 的受管 Namespace 挂载 `HTTPRoute`。产品微服务不得在运行时修改集群 `Gateway` 或 TLS 证书。
- **MCP 路由与边缘流量治理（`BackendTrafficPolicy`）**：
  - MCP 入口独立于浏览器 OIDC 策略之外，由共享层 `transport/server/mcp` 处理 RFC 8707 受众令牌与 RFC 9728 `WWW-Authenticate` 元数据响应头。
  - 全局 `BackendTrafficPolicy` 统一维护连接/请求默认超时、本地限流以及网关本地 `401`/`429` 标准 JSON 错误覆写（限定 `source: Local`，不触碰后端业务错误响应）；对容器实时日志流（SSE）等长连接子路由，通过 `HTTPRoute` 具名规则 + `BackendTrafficPolicy.targetRefs[].sectionName` 精确豁免全局 30s 请求总超时而不放宽同服务一元接口。

## 2. 三主体正交身份、OpenFGA 状态排除与 AIP 多段资源名鉴权

- **三类执行主体严格隔离（对标 GCP IAM，禁止将租户机器账号与平台内部服务合并）**：

| 主体（`ActorType`） | OpenFGA 类型 | 归属与生命周期 | 允许调用面 |
| --- | --- | --- | --- |
| `human` | `user:<id>` | 自然人账号，由 `identity` 托管 | 公开云控制面 API、控制台、个人中心、经授权的 Admin |
| `service_account` | `service_account:<id>` | 归属租户 `projects/{project}/serviceAccounts/{sa}`，由客户自助创建赋权 | 公开云控制面 API（与 `human` 共同组成 `TenantClaims`，在业务 `.fga` 中并列授权） |
| `service` | `service:<client_id>` | 归属云平台自身的微服务身份（对标 GCP Service Agent），静态配置编排 | 仅限集群内东西向平台内部特权 RPC；公开租户 API 严格拒绝该类型以防越权 |

- **OpenFGA 模块化项目权限扩展与租户状态排除（免跨服务同步查询）**：
  - 在 `manifests/openfga/resourcemanager.fga` 中通过 `frozen`（组织被平台冻结）与 `deleted`（项目被软删除）配合 OpenFGA 原生 `but not` 差集运算定义有效权限（如项目写权限排斥 `deleted or frozen from organization`，常规读权限排斥 `deleted`），由 `resourcemanager` 在冻结/解冻、软删/恢复时幂等同步状态元组。
  - 当云产品以 `Project` 为最小授权单位时，优先在独立模块文件（如 `cloudrun.fga`）中通过 `extend type project` 派生领域动作（如 `can_view_<product>: can_view`、`can_manage_<product>: can_edit`），免除单资源实例级 OpenFGA Tuple 双写；仅在确有单实例独立分享授权需求时再引入子资源 `type`。
  - 各下游云产品（`cloudrun`、`compute` 等）无需在每次写请求中跨服务 RPC 回调 `resourcemanager` 查询组织/项目状态，仅凭标准 OpenFGA 鉴权检查即可统一阻断不存在项目、已软删除项目与已冻结组织的非法操作（按公有云惯例返回 `403 PERMISSION_DENIED`）。
- **基于 `go.einride.tech/aip/resourcename` 的统一资源名解析与中间件鉴权**：
  - 代码生成插件基于 Go 官方 `google.golang.org/protobuf/compiler/protogen` 构建（不引入已停更的 `protoc-gen-star`）；凡涉及 AIP-122 资源名模板校验、扫描与变量提取，在 `protoc-gen-plateau-crud`、`protoc-gen-plateau-authz` 与 `security/authz/openfga` 运行时中统一复用 `go.einride.tech/aip/resourcename`，消除手写路径解析轮子。
  - `AuthzRule` 支持为多级资源路径字段（如 `projects/{project}/locations/{location}/services/{service}`）声明资源名匹配模板提取目标裸 ID（如 `{project}`，支持非提取段使用 `-` 通配符如 `locations/-`），使下游云产品在路由中间件层一步完成身份提取与 OpenFGA 鉴权，免除 `biz` 层重复鉴权样板；对 Kratos `kgrpc.Server` 一元拦截器未覆盖的内部 gRPC 服务端流 RPC（`returns (stream ...)`），服务端必须在 `ActorFrom(stream.Context())` 缺失时显式补齐 `ServiceClaims` + OpenFGA 校验以防流式端口裸奔。
- **微服务 Kubernetes RBAC 最小权限隔离**：
  - 遵循每个微服务独立 K8s `ServiceAccount` 与最小权限原则：凡需操作 Kubernetes API 的云产品服务（如 `cloudrun`、`compute`）必须声明专属 K8s `ServiceAccount` 与最小范围 `Role` / `ClusterRole`，绝不与无集群编排职责的控制面服务共享高权限凭据。

## 3. 东西向隔离与安全职责分层（Cilium eBPF + 应用层 ReBAC）

- **CNI 与网格取舍**：
  - **不引入 Istio Sidecar 服务网格**，避免双倍 Envoy 内存开销与本地开发集群割裂。
  - 本地单机开发保持 CNI 无关（OrbStack / 默认 k3s Flannel 开箱即用）；自建服务器与生产多租户集群优先采用 **Cilium eBPF**（eBPF Socket 级负载均衡取代 `kube-proxy`、按需开启 WireGuard 节点间透明加密）。
  - **多租户网络隔离与 Egress 私网封禁（后期安全加固，不阻塞前期业务开发）**：在多租户工作负载正式对外开放前，通过 `NetworkPolicy` 同时收敛入向（保护 `plateau` 控制面与中间件端口）与租户 Namespace 出向 Egress（放行公网、封禁 `10.0.0.0/8`、`172.16.0.0/12`、`192.168.0.0/16`、`169.254.169.254` 等集群私网段，防 SSRF 横向渗透）。
- **运维网络层与应用安全层的正交分工**：
  - **运维/CNI 层（Cilium）**：负责「链路防窃听加密」与「Pod/Namespace 端口级连通白名单」，微服务代码零内网 TLS 证书管理负担。
  - **应用安全层（JWT + OpenFGA）**：负责 CNI/mTLS 无法替代的三大能力——① 基于资源层级、继承与组织冻结状态的细粒度图关系授权（ReBAC）；② 跨跳终端操作者（`human` / `service_account`）身份传递与审计归因；③ 南北向外部调用方（无集群内网格证书）与本地开发环境的完全一致鉴权体验。

## 4. 镜像仓库双轨物理隔离

- 开发与底座镜像仓（开发机 `127.0.0.1:5000`、生产外部 `ghcr.io` 或独立运维仓）和 DevOps 的业务制品仓分开。内建 OCI 仓库选用 Zot，已有企业仓库可按项目接入。
- 集群冷启动与控制面组件严禁依赖运行在集群内且依赖 `identity` OIDC 鉴权的业务镜像仓，从根源消除自举死锁。

## 5. 多集群、地域与声明式调谐

- **`Locations` Mixin 与 Argo CD 式 Labeled Cluster Secret 连接池**：
  - `Organization` 与 `Project` 为纯逻辑多租户归属与权限单位，与地理位置完全解耦；`Location` 路径段承载 `Region`（`1 Region = 1 独立 K8s 集群 / *rest.Config`）或 `Zone`（集群内带 `topology.kubernetes.io/zone` 标签的物理节点组）。
  - **不设独立 Location 微服务，不引入 Rancher 等重型多集群管理平台**（避免重叠的身份/RBAC 体系与代理转发开销）：
    - **对外 API**：借鉴并优化 GCP AIP Locations 设计（消除 `google.protobuf.Any`，严禁直接 import 或 vendor `google.cloud.*`），定义平台原生 `plateau.location.v1`（`ListLocations` / `GetLocation`），通过平台后端中立包 `infra/location` 的共享只读处理器内嵌至各地域化云产品服务（统一采用项目级路径 `projects/{project}/locations/{location}`），按产品过滤返回可用地域及 `map<string, string>` 元数据。
    - **底层连接池与工作负载沙箱**：参照 Argo CD / Cluster API 工业实践，在管理集群通过带 `plateau.dev/secret-type: cluster` 标签与 `capability.plateau.dev/<product>: "true"` 产品白名单的原生 K8s `Secret`（标准 `kubeconfig` / `value` YAML）声明各工作负载集群凭据与地域元数据，由 `infra/k8s` 基于 `k8s.io/client-go` `SharedInformer` 动态热加载 `*rest.Config` 路由池（本地单集群开发默认零配置回退 `rest.InClusterConfig()` 暴露 `"local"`）并提供 `ClientCache[T]` 泛型 CRD 客户端热轮换缓存；每个租户 Project 在目标地域集群按需幂等初始化唯一共享的 20 字符定长工作负载 Namespace（`pcp-<16位小写base32(sha256(project_id)[:10])>`，打上 `plateau.dev/workload-namespace: "true"` 标签并在 `plateau.dev/project-id` 注解固化归属）。
- **资源归属与声明式状态投影**
  - 对由集群控制器持续调谐的资源，产品的 PostgreSQL 库仅保存**目录索引与乐观锁元数据**，用于 `entcrud.List` 游标分页、过滤排序与 `locations/-` 跨地域检索。实时配置与运行状态按需直读目标地域集群，不在数据库双写或维护跨集群 CRD Informer 缓存。单地域失联时，`List` 用 `Condition` 标注不可达，单资源操作返回 `503`。
  - DevOps 的项目级 Application 由平台管理，Argo CD 管理具体目标的 GitOps 同步。Tekton 和 Results 已维护的执行状态不再包装为 Asynq 任务或 LRO。跨产品查询保留授权，按[不可变标识](../DevOpsRoadMap/design.md#跨组件版本追踪)建立关联。
  - **异步模型分层（K8s 声明式状态投影 + Asynq 通用队列传输 + 零 `Any` 强类型 `plateau.lro.v1`）**：
    - 对 K8s Operator 持续调谐的常规配置变更，通过资源自身的 `reconciling`、`observed_generation` 与 `conditions` 返回进度，不额外创建长任务。
    - **第一层通用任务队列（`infra/asynq` + `transport/server/asynq`）**：采用 100% MIT 开源的 `hibiken/asynq` 直接复用 `infra/redis` `*redis.Client`（保持 `../servora` 微内核零 Redis 依赖，不设多余 YAML 配置段），按代码级 `<namespace>:<queue>` 强制隔离多服务队列，直接透传原生 `asynq.Option` / `Inspector` / `asynq.Config`，支撑即发即忘短任务、多条同类型声明式周期定时任务（Cron）及按需扩展的 `asynq.Group` 批处理聚合。
    - **第二层可追踪长任务（`infra/lro`）**：用于由平台自身执行的系统镜像导入、云盘快照与克隆、云盘扩容等长耗时操作。以零 `Any` 强类型 `plateau.lro.v1` 表达状态。消费服务通过 `infra/lro/ent` 的 `OperationMixin` 在自身 PostgreSQL 库持久化 `operations`，事务提交后按 `asynq.TaskID(opID)` 幂等入队，并以 15s 兜底补投自愈。Redis Pub/Sub 支持单副本和多副本下的 `Get/List/Cancel/Watch`（SSE 实时流）。

## 6. 产品技术选型索引

| 产品 / 模块 | 核心技术选型 |
| --- | --- |
| [CloudRun](../12-13-cloudrun-roadmap/design.md) | 暂停产品功能开发，保留 API、实现和诊断。共用 Knative 迁移只验证兼容性。PCR 和 GitOps 资源分别授权，各自管理。 |
| [DevOps](../DevOpsRoadMap/prd.md) | 下一交付目标。按子路线图推进原生组件验证、应用管理、CI、CD 和版本追踪。 |
| 未来方向 | 团队项目管理流与 CMDB 在交付数据可靠后评估。其他方向见[平台规划](prd.md#渐进式上层场景业务)。 |

RustFS 仅作内部对象存储（供镜像制品、云盘快照与存档备份等内部消费），不单独对外提供 Cloud Storage。托管关系型数据库（Cloud SQL）、托管 Kubernetes 集群（PKE）、边缘 CDN（Edge）、AI API 中转、企业 API 变现治理及大数据与 BI 不在 PCP 产品范围内。
