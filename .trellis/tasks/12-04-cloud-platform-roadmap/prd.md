# PCP（Plateau Cloud Platform）业务演进与技术选型路线图

> **定位说明**：本任务为独立的迭代式路线图文档（Living Roadmap），通过分工保持精简防膨胀：`prd.md` 仅锚定品牌层级、产品范围、高层技术选型与阶段演进顺序；[`design.md`](design.md) 仅沉淀跨阶段共用的核心架构约定（原地修订，不记流水账，不写具体实现细节）。

## Goal

在集团底座 **Plateau** 现有公共控制面（`identity` 统一通行证、`resourcemanager`、`admin` 运营台、`audit`、OpenFGA、AIP 契约与代码生成工具链）之上，对标 **Google Cloud Platform (GCP)** 构建旗下云计算大产品线 **PCP（Plateau Cloud Platform）**，循序渐进交付架构扎实的多租户云基础设施，同时持续检验并演进 Servora 框架能力（集团门户官网 `www.plateau.*` 延后至云核心产品成型后按需建设）。

## Business Scope & Direction

### 纳入演进主线的 PCP 核心云产品（代码包名保持清晰领域词）

1. **PCR — Plateau Cloud Run（`cloudrun`，无服务器容器托管）**
   - 面向租户 `Project -> Location` 主线提供声明式无状态容器服务托管（`Service` / `Revision`）。
   - 核心能力：v1 聚焦镜像部署（含私有仓凭据）、环境变量/端口/资源配额到可用 HTTPS 域名的极简交付闭环、不可变 `Revision` 版本模型、按百分比的流量切分（Traffic Splitting）、启动异常事件与容器实时日志流排障；基于请求并发的自动扩缩容与缩容到 0 完全委托底层 Knative Serving KPA 原生驱动，后续主线补齐控制台工作台与自定义域名绑定（不对租户业务容器强加平台级数据面 OIDC 调用鉴权）。
   - **非主线后置扩展（按需演进，不阻塞后续主线云产品）**：① 作为 `plateau.cloudrun.v1` 平行子类型扩展定时/一次性任务（`Cron` / `Job`，执行完毕退出）与无 HTTP 入站端口的后台常驻工作池（`Worker` / `WorkerPool`）；② 在运行面上游按需扩展基于 [`moby/buildkit`](https://github.com/moby/buildkit) + BuildKit Client Go SDK 的在线镜像构建管线（复用内部 S3/Registry + `infra/lro`）。
2. **PCS — Plateau Cloud SQL（`cloudsql`，托管关系型数据库）**
   - 优先交付托管 PostgreSQL（后续按需扩展 MySQL），挂载于 `Project -> Location`。
   - 核心能力：实例规格升降配、主从高可用自动故障切换、库与数据库账号管理、自动物理备份与时间点恢复（PITR）、运行监控指标采集。
3. **PCE — Plateau Compute Engine（`compute`，IaaS 虚拟机、块存储与虚拟网络）**
   - 面向租户提供底层计算与网络隔离能力，挂载于 `Project -> Location`。
   - 核心能力：租户级虚拟私有网络（VPC / 子网 / 防火墙安全组）、持久化云盘与快照、虚拟机生命周期（创建/启停/销毁/重装）及 Web VNC/SSH 控制台。
4. **PCN — Plateau Cloud Network（`edge`，边缘负载均衡与 CDN 内容加速）**
   - 为平台托管工作负载提供统一的北向公网流量入口、自定义域名接入、ACME 自动 TLS 证书签发、边缘缓存策略、按路径/标签主动缓存失效（Purge）与访问统计。
5. **PKE — Plateau Kubernetes Engine（`pke`，托管 Kubernetes 集群）**
   - 在底层虚拟化与租户网络能力成熟后，按需为租户交付独立隔离的托管 Kubernetes 集群（托管控制面 + 租户独占工作节点池）。

### 明确不做或仅作内部支撑的方向

- **不单独对外包装售卖 Cloud Storage（对象存储产品线）**：**RustFS** 仅作为平台内部共享对象存储基础设施（供 Cloud SQL 物理备份/WAL 归档、镜像与制品存储等内部消费）。
- **不做 AI API 中转站**。
- **不做企业 API 变现治理与大数据/BI 产品**（如 Apigee、BigQuery、Looker）。

## High-Level Technical Choices

1. **全面 K8s-Native 运行与开发环境（淘汰 Docker Compose、Traefik 与 Consul）**
   - 放弃 `docker-compose` 开发与部署链路；下线 Consul，服务间注册与发现统一使用 **Servora 内置 Kubernetes 服务发现**（`registry.kubernetes`）。
   - 开发与实验集群支持本地单机 Kubernetes（如 **OrbStack**）与标准 Kubernetes 集群（如 **`k3s --disable=traefik`**，配合 `cert-manager` Let's Encrypt DNS-01 自动签发可信泛域名证书）；部署清单前期采用 Kustomize，后续产品化对外分发时可按需扩展 Helm Chart。
2. **统一边缘网关、控制面策略收敛与租户数据面隔离：Envoy Gateway + Kubernetes Gateway API**
   - 采用 CNCF **Envoy Gateway** 作为全平台唯一北向入口与数据面流量编排底座（`GatewayClass` / `Gateway` / `HTTPRoute` / `BackendTrafficPolicy`）。
   - 控制面 `SecurityPolicy` 保持常数级规模（`admin` 与 `console` 两套浏览器 OIDC 策略 + 全云产品共用的单条 `cloud-api-jwt-policy`）；租户容器数据面统一隔离至同根域名下的二级子域空间 `*.run.<domain>`（本地 `*.run.plateau.localhost`），通过基础设施静态声明的 Namespace Label Selector 放行跨命名空间 `HTTPRoute`（详见 [`design.md`](design.md)）。
   - 东西向网络隔离与生产 CNI 优先采用 **Cilium eBPF**（执行 `NetworkPolicy` 隔离租户与控制面网络、取代 `kube-proxy` 并按需开启 WireGuard 透明加密），不引入重型 Istio Sidecar 网格；本地开发集群保持 CNI 无关。
3. **异步模型分层：声明式状态调谐 + 平台两层异步队列与零 `Any` 强类型 LRO（Asynq + PostgreSQL）**
   - **常规资源期望态变更（如 CloudRun `Service` 部署切流）**：底层已有 Knative 等 K8s Operator 实时调谐时，直接采用资源自身的声明式状态模型（`reconciling`、`observed_generation` 与 `conditions`），免除双状态机开销。
   - **第一层 — 通用分布式任务队列（`infra/asynq` + `transport/server/asynq`，100% MIT 开源）**：直接复用集群现有 `infra/redis`（`go-redis/v9`，不新增独立 YAML 配置段）构建无付费锁定的通用队列客户端与 Kratos `transport.Server`（按代码级 `<namespace>:<queue>` 隔离，直接透传原生 `asynq.Option` 与 `WithConfig` 扩展口），支撑即发即忘短任务、周期定时调度（Cron）及按需扩展的 `asynq.Group` 聚合批处理。
   - **第二层 — 可追踪长耗时操作 LRO（`plateau.lro.v1` + `infra/lro`）**：面向备份导出、PITR 时间点恢复、主从切换、快照克隆等需持久化历史与实时进度的租户长任务，在第一层 Asynq 调度之上叠加各微服务 PostgreSQL `OperationMixin` 台账（默认永久保留历史，标准数据库事务落库后幂等入队 + 15s 兜底补投自愈）；彻底摒弃 `google.longrunning.Operation` 的 `google.protobuf.Any`、`google.rpc.Status` 与别扭的 `WaitOperation` 长轮询，提供零 `Any` 强类型 `Operation` 及正交的 `Get/List/Cancel/Watch`（Redis Pub/Sub 驱动 SSE 实时流）共享 `Handler`。
4. **地域与多集群连接池：原生零 `Any` `plateau.location.v1` + Argo CD 式 Cluster Secret**
   - **不设中心化 Location 微服务，不引入 Rancher 等重型多集群管理平台**。
   - **对外契约**：借鉴并优化 GCP AIP Locations 设计（消除 `google.protobuf.Any`，不直接 import `google.cloud.*`），定义平台原生 `plateau.location.v1`（`ListLocations` / `GetLocation`），由各地域化云产品在自身路由前缀下内嵌 `infra/location` 共享只读处理器暴露可用地域与产品元数据。
   - **底层连接池**：采用 Argo CD / Cluster API 通用的 **Labeled Cluster Secret（`plateau.dev/secret-type: cluster`）+ `k8s.io/client-go` SharedInformer** 模式，在管理集群动态热加载各 Region `*rest.Config`（单集群开发默认零配置回退 `rest.InClusterConfig()`），提供 `k8s.ClientCache[T]` 泛型 CRD 客户端热轮换缓存，并按租户 Project 隔离工作负载 Namespace（详见 [`design.md`](design.md)）。
5. **三主体正交身份、OpenFGA 状态排除与基于 `einride/aip` 的多段资源名鉴权**
   - 严格区分自然人（`human`）、租户项目级机器身份（`service_account`，`projects/{project}/serviceAccounts/{sa}`）与平台内部微服务身份（`service`，对标 GCP Service Agent），三者绝不混用合并；各具备集群编排职责的微服务在 K8s 层同样绑定各自独立的 `ServiceAccount` 与最小权限 `Role` / `ClusterRole`。
   - 在 OpenFGA `resourcemanager` 模型中通过 `but not` 排除关系编码组织 `frozen` 与项目 `deleted` 状态，结合基于 `go.einride.tech/aip/resourcename` 统一的 `protoc-gen-plateau-crud` 与 `protoc-gen-plateau-authz` 多级资源路径变量提取能力，在中间件层一步完成认证、父级/实例鉴权与冻结/软删除拦截（详见 [`design.md`](design.md)）。
6. **云产品底层引擎选型方向（随具体阶段细化，统一遵循免套娃 CRD 原则见 [`design.md`](design.md)）**
   - **PCR（`cloudrun`）**：主线无服务器 `Service` 基于 **Knative Serving**（通过 `net-gateway-api` 复用 Envoy Gateway，扩缩容映射 Knative KPA 注解，控制面与 `queue-proxy` 请求指标经 `config-observability` OTLP 直推 `otel-collector`，v1 实时日志直接走 K8s `Pods().GetLogs` 流式读取）。非主线后置扩展中，定时与一次性任务（`Cron` / `Job`）基于 Kubernetes 原生 `batch/v1 CronJob` & `Job`，后台常驻工作池（`Worker` / `WorkerPool`）采用无 HTTP 端口的常驻工作负载编排；在线镜像构建明确采纳 **[`moby/buildkit`](https://github.com/moby/buildkit)**（Kubernetes 独立部署 `buildkitd` 工作负载，实施阶段探讨定型是否启用 Rootless 模式，不引入 `kpack` CRD 控制器或已归档的 Kaniko），后端异步任务通过 **BuildKit Client Go SDK**（`github.com/moby/buildkit/client`）经 gRPC 自动化驱动远程构建与推送。
   - **PCS（`cloudsql`）**：基于 **CloudNativePG (CNPG)** Operator 编排实例、高可用与基于内部 RustFS 的备份恢复。
   - **PCE（`compute`）**：不手写底层 Libvirt 虚拟化实现，后续在该阶段从 **KubeVirt**（统一 K8s 调度 KVM + CNI VPC + 块存储）或 **Proxmox VE (PVE) API Go 控制器**等成熟虚拟化底座中进一步评估定型。
   - **PKE（`pke`）**：基于 **Cluster API (CAPI)** + **Kamaji / vCluster**（托管控制面）。
7. **租户工作台与平台运维入口**
   - **Plateau Cloud Console**（`console.plateau.*`）：面向云计算租户用户的统一工作台（组织/项目切换、成员与 Service Account 管理、各 PCP 云产品控制台），部署于 Envoy Gateway OIDC 保护之后；具体功能需求在独立任务细化。
   - **Admin 租户治理演进**：基础租户巡检与冻结/解冻已在 `app/admin` 落地，后续按合规需要评估限 `super_admin` 的受控应急恢复接口（见 `TODO.md`）。

## Dynamic Roadmap & Task Tracker（阶段 → 推荐任务 → 具体交付项）

> 随独立任务创建、归档动态更新勾选状态。

### 阶段一：基础设施 K8s-Native 化与 Envoy Gateway 迁移（已完成）
- **任务 1.1：全栈 K8s-Native、Envoy Gateway 与 Tilt 迁移**（已归档：`12-04-k8s-native-envoy-gateway`）
  - [x] 下线 `docker-compose`、Traefik、Consul 与 `process-compose`，切入 Servora `kuberegistry` 与 Kustomize 清单
  - [x] 落地 Envoy Gateway + `cert-manager` 自签开发根 CA + `admin` 无状态 OIDC 网关保护
  - [x] `identity` 初始管理员密码切换为 K8s `Secret` 声明式注入并消除明文日志

### 阶段二：PCP 控制面公共支撑与控制台启动（已完成）
- **任务 2.1：项目级机器身份与单一控制面网关对齐**（已归档：`12-05-service-account-and-cloud-api-gateway`）
  - [x] 共享认证层新增 `ActorTypeServiceAccount` 与 `TenantClaims`（接纳 `human` + `service_account`，拒绝内部 `service`）
  - [x] `identity` 扩展机器账号凭据管理与 `actor_type="service_account"` 短期 JWT 签发/吊销
  - [x] `resourcemanager` 落地项目下属 `ServiceAccount` 生命周期、多密钥轮换与同组织内跨项目角色授权（OpenFGA `service_account`）
  - [x] 网关下线 `rm.plateau.*`，一步到位切换至 `api.<domain>`、单条 `cloud-api-jwt-policy` 与按服务子路径隔离的 `/docs/*`
- **任务 2.2：`Plateau Cloud Console` 初版搭建与全局边缘流量治理**（已归档：`12-06-plateau-cloud-console`）
  - [x] 初始化 `app/console/web` 前端工程与网关 `console-oidc-policy`（同源转发 `/v1/*` 消除跨域预检）及全局 `BackendTrafficPolicy`
  - [x] 实现顶栏 `Organization / Project` 上下文切换器、个人/团队组织初始化与项目管理视图
  - [x] 实现项目 IAM 成员授权面板与 `ServiceAccount` 创建、启停及一次性密钥轮换界面
- **任务 2.3：基于 `einride/aip` 的代码生成资源名统一与 OpenFGA 租户状态排除**（已归档：`12-08-aip-resourcename-and-openfga-state-exclusion`）
  - [x] 将 `protoc-gen-plateau-crud` 中的手写资源名模板解析重构切换至 `go.einride.tech/aip/resourcename`，保持生成契约兼容
  - [x] 扩展 `protoc-gen-plateau-authz` 与 `security/authz/openfga` 路由中间件，基于 `resourcename` 支持从多段 AIP 资源路径按模板提取目标裸 ID
  - [x] 在 `manifests/openfga/resourcemanager.fga` 增加组织 `frozen` 与项目 `deleted` 的 `but not` 排除关系，并在 `resourcemanager` 冻结/解冻、软删/恢复链路同步关系元组
- **任务 2.4：多集群连接池、`Locations` Mixin 与 Knative 数据面网关底座就绪**（已归档：`12-08-multicluster-locations-and-knative-gateway`）
  - [x] 实现基于 Labeled Cluster Secret + `client-go` Informer 的公共多集群连接池（本地默认 `InClusterConfig`，含 `ClientCache[T]` 泛型 CRD 客户端缓存）、租户项目工作负载 Namespace 幂等初始化及零 `Any` `plateau.location.v1` 共享只读 `Locations` 处理器
  - [x] 在 `deploy/k8s/vendor/` 离线集成 `Knative Serving + net-gateway-api` 对接 Envoy Gateway
  - [x] 在 `deploy/k8s/` 静态配置 `*.run.<domain>`（本地 `*.run.plateau.localhost`）泛域名证书、基于 Namespace Label Selector 跨命名空间放行的数据面网关入口及流式路由超时豁免策略
- **任务 2.5：平台共享分布式任务队列与零 `Any` 强类型 LRO 底座**（已归档：`12-09-asynq-and-typed-lro`）
  - [x] 交付基于 `hibiken/asynq`（MIT）与现有 `infra/redis` 的第一层通用任务队列：`infra/asynq` 入队客户端（直接复用原生 `asynq.Option` / `Inspector` 与双模编解码）与 `transport/server/asynq` Kratos `transport.Server`（声明式单任务、周期 Cron 与原生 `asynq.Config` 扩展口）
  - [x] 交付第二层零 `Any` 强类型 LRO：共享契约 `proto/plateau/lro/v1/{operation,errors}.proto`、`protoc-gen-plateau-crud` 异步返回豁免切换、`infra/lro/ent` `OperationMixin` 及 `infra/lro` `Manager`（PG 持久化真相源 + 15s 幂等补投自愈 + Redis Pub/Sub 驱动的 `Get/List/Cancel/Watch` 共享 `Handler`）
  - [x] 在 `@horonlee/plateau-utils` 补充前端 `./lro` 终态判定、SSE 进度订阅与错误转换辅助，并同步开发规范

### 阶段三：PCR — Plateau Cloud Run（`cloudrun`）（进行中）
- **任务 3.1：`app/cloudrun` `Service` 核心控制面与实时排障闭环（v1）**（已归档：`12-10-cloudrun-service-control-plane`）
  - [x] 配置 `cloudrun-service` 独立 K8s `ServiceAccount` / 最小权限 RBAC、`manifests/openfga/cloudrun.fga`（`extend type project` 零 Tuple 双写）及网关 `/v1/cloudrun` + `cloudrun-stream` 流式超时豁免路由，内嵌暴露 `plateau.location.v1` 地域查询接口
  - [x] 基于 PostgreSQL 薄目录索引表 `services` + 官方 `knative.dev/serving` 实时直读投影（支持 `locations/-` 跨地域列表与局部集群失联优雅降级），交付容器部署、受管 K8s `Secret` 敏感环境变量与私有仓凭据零明文托管、不可变 `Revision`、百分比流量切分、`Tag` 预览域名、KPA 扩缩容护栏映射、K8s 事件聚合及双端鉴权的 `user-container` 多实例实时日志流（SSE / gRPC Stream）
- **任务 3.2：PCR 控制台工作台与自定义域名**
  - [ ] 在 `Plateau Cloud Console` 落地项目地域选择器、Cloud Run `Service` 部署/版本切流/状态事件与实时日志终端界面
  - [ ] 联动网关路由与 `cert-manager` 支持 `Service` 自定义域名绑定
- **PCR 非主线后置扩展（按需排期，不阻塞阶段四～六核心产品线）**
  - [ ] 扩展 `Cron` / `Job`（基于 K8s `batch/v1 CronJob` & `Job` + PG 执行历史）与无 HTTP 入站端口的后台常驻 `Worker`（`WorkerPool`）子类型
  - [ ] 扩展在线镜像构建管线：基于 Kubernetes [`moby/buildkit`](https://github.com/moby/buildkit)（评估定型 Rootless 模式）+ BuildKit Client Go SDK + `infra/s3` + `infra/lro` 实现自动化构建与制品推送

### 阶段四：PCS — Plateau Cloud SQL（`cloudsql`）
- **任务 4.1：CNPG 底座集成与托管 PostgreSQL 实例生命周期**
  - [ ] 集成 `CloudNativePG` Operator，基于声明式状态调谐实现实例创建/升降配/高可用主从切换及数据库/账号管理
- **任务 4.2：自动备份、PITR 时间点恢复与控制台视图**
  - [ ] 对接平台内部 RustFS 实现物理备份与 WAL 归档恢复，补齐监控指标与 Console PCS 管理页

### 阶段五：PCE — Plateau Compute Engine（`compute`）
- **任务 5.1：虚拟化底座定型、租户 VPC 网络与云主机/云盘生命周期**
  - [ ] 完成 KubeVirt / PVE 底座定型，实现租户子网/安全组、持久化云盘快照、VM 启停重装及 Web VNC/SSH 控制台

### 阶段六：PCN 与 PKE（`edge` & `pke`）
- **任务 6.1：PCN 边缘负载均衡与 CDN 缓存治理**
  - [ ] 实现北向公网自定义域名接入、ACME 自动证书、边缘缓存规则与按路径/标签主动失效（Purge）
- **任务 6.2：PKE 托管 Kubernetes 集群与上线前多租户网络加固**
  - [ ] 基于 `Cluster API + Kamaji/vCluster` 交付托管控制面与租户工作节点池（产出的集群 `Secret` 无缝对接多集群连接池）
  - [ ] 补齐生产 Cilium `NetworkPolicy`（控制面与中间件入向防护 + 租户工作负载 Namespace 出向 Egress 私网段封禁）
