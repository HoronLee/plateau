# PCP（Plateau Cloud Platform）业务演进与技术选型路线图

> **定位说明**：本任务为独立的迭代式路线图文档（Living Roadmap），通过分工保持精简防膨胀：`prd.md` 仅锚定品牌层级、产品范围、高层技术选型与阶段演进顺序；[`design.md`](design.md) 仅沉淀跨阶段共用的核心架构约定（原地修订，不记流水账，不写具体实现细节）。

## Goal

在集团底座 **Plateau** 现有公共控制面（`identity` 统一通行证、`resourcemanager`、`admin` 运营台、`audit`、OpenFGA、AIP 契约与代码生成工具链）之上，对标 **Google Cloud Platform (GCP)** 构建旗下云计算大产品线 **PCP（Plateau Cloud Platform）**，循序渐进交付架构扎实的多租户云基础设施，同时持续检验并演进 Servora 框架能力（集团门户官网 `www.plateau.*` 延后至云核心产品成型后按需建设）。

## Business Scope & Direction

### 纳入演进主线的 PCP 核心云产品（代码包名保持清晰领域词）

1. **PCR — Plateau Cloud Run（`cloudrun`，无服务器容器服务与批处理任务）**
   - 面向租户 `Project -> Location` 提供声明式容器托管（`Service`）与批处理任务（`Job`）。
   - 核心能力：不可变 `Revision` 版本模型、按百分比的灰度流量切分（Traffic Splitting）、基于请求并发的自动扩缩容与缩容到 0（Scale-to-Zero + 冷启动唤醒）、实时日志流与自定义域名绑定。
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
2. **统一边缘网关与单一控制面规范：Envoy Gateway + Kubernetes Gateway API**
   - 采用 CNCF **Envoy Gateway** 作为全平台唯一北向入口与数据面流量编排底座（`GatewayClass` / `Gateway` / `HTTPRoute` / `BackendTrafficPolicy`）。
   - 全平台 `SecurityPolicy` 保持常数级收敛（`admin` 与 `console` 两套浏览器 OIDC 策略 + 全云产品共用的单条 `cloud-api-jwt-policy`，详见 [`design.md`](design.md)）；复用 `HTTPRoute` 原生权重分流支撑 Cloud Run 灰度发布。
   - 东西向网络隔离与生产 CNI 优先采用 **Cilium eBPF**（执行 `NetworkPolicy` 隔离租户与控制面网络、取代 `kube-proxy` 并按需开启 WireGuard 透明加密），不引入重型 Istio Sidecar 网格；本地开发集群保持 CNI 无关。
3. **异步长任务机制（LRO）：平台共享库 + PostgreSQL + River**
   - 遵循 Google AIP-151（`google.longrunning.Operation`），**不设中心化 LRO 微服务**，抽成平台级 Go 共享库供各云产品服务内嵌使用。
   - 各业务服务在自身 PostgreSQL 库维护 `operations` 状态表，异步调度采用 **`riverqueue/river`**（PostgreSQL 本地事务原子入队），并结合 K8s Informer / Controller 调谐循环推进状态就绪。
4. **地域与可用区拓扑（Location）：元数据配置 + AIP 资源路径段**
   - **不设独立 Location 微服务**；采用配置元数据加标准资源路径段 `projects/{project}/locations/{location}/...` 建模 Region 与 Zone，支撑单一控制面跨多集群/多节点池路由调度。
5. **三主体正交身份与项目级机器账号（Project Service Account）**
   - 严格区分自然人（`human`）、租户项目级机器身份（`service_account`，`projects/{project}/serviceAccounts/{sa}`）与平台内部微服务身份（`service`，对标 GCP Service Agent），三者绝不混用合并（详见 [`design.md`](design.md)）。
   - `service_account` 与 `human` 共同作为公开云控制面 API 的合法调用主体并参与业务 OpenFGA 授权；凭据签发复用 `identity` OAuth2 / OIDC。
6. **云产品底层引擎选型方向（随具体阶段细化，统一遵循免套娃 CRD 原则见 [`design.md`](design.md)）**
   - **PCR（`cloudrun`）**：无服务器 `Service` 基于 **Knative Serving**（通过 `net-gateway-api` 复用 Envoy Gateway，明确裁剪使用范围见 [`design.md`](design.md)）；批处理 `Job` 基于 Kubernetes 原生 `batch/v1 Job`。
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

### 阶段二：PCP 控制面公共支撑与控制台启动（进行中）
- **任务 2.1：项目级机器身份与单一控制面网关对齐**（已归档：`12-05-service-account-and-cloud-api-gateway`）
  - [x] 共享认证层新增 `ActorTypeServiceAccount` 与 `TenantClaims`（接纳 `human` + `service_account`，拒绝内部 `service`）
  - [x] `identity` 扩展机器账号凭据管理与 `actor_type="service_account"` 短期 JWT 签发/吊销
  - [x] `resourcemanager` 落地项目下属 `ServiceAccount` 生命周期、多密钥轮换与同组织内跨项目角色授权（OpenFGA `service_account`）
  - [x] 网关下线 `rm.plateau.*`，一步到位切换至 `api.<domain>`、单条 `cloud-api-jwt-policy` 与按服务子路径隔离的 `/docs/*`
- **任务 2.2：`Plateau Cloud Console` 初版搭建**（进行中：`12-06-plateau-cloud-console`）
  - [x] 初始化 `app/console/web` 前端工程与网关 `console-oidc-policy`（同源转发 `/v1/*` 消除跨域预检）
  - [x] 实现顶栏 `Organization / Project` 上下文切换器、个人/团队组织初始化与项目管理视图
  - [x] 实现项目 IAM 成员授权面板与 `ServiceAccount` 创建、启停及一次性密钥轮换界面
- **任务 2.3：平台共享异步长任务库（AIP-151 `lro/`）**
  - [ ] 封装根级共享包 `lro/`（PostgreSQL `operations` Ent Mixin + `google.protobuf.Any` 元数据/结果编解码）
  - [ ] 集成 `riverqueue/river` 本地事务原子入队与标准 `Operations` 查询/取消/等待处理器
- **任务 2.4：`locations` 多集群配置抽象与连接池**
  - [ ] 定义 Region / Zone 声明式配置结构（K8s `ConfigMap` 元数据 + `Secret` 集群凭据）
  - [ ] 实现公共多集群 `*rest.Config` 路由池（单集群默认直连 `InClusterConfig`）与 AIP `locations/{location}` 路径校验

### 阶段三：PCR — Plateau Cloud Run（`cloudrun`）
- **任务 3.1：Knative Serving 底座接入与 `Service` 核心控制面**
  - [ ] 在 `deploy/k8s/vendor/` 集成 `Knative Serving + net-gateway-api` 对接现有 Envoy Gateway
  - [ ] 交付 `app/cloudrun` 微服务：基于 LRO 编排容器部署、不可变 `Revision`、百分比灰度切流、`Tag` 预览域名与缩容到 0
- **任务 3.2：PCR 批处理 `Job`、自定义域名与控制台视图**
  - [ ] 基于 K8s `batch/v1 Job` 实现批处理任务执行与历史记录
  - [ ] 联动 `cert-manager` 实现自定义域名绑定、容器实时日志流查看及 `Plateau Cloud Console` PCR 管理页

### 阶段四：PCS — Plateau Cloud SQL（`cloudsql`）
- **任务 4.1：CNPG 底座集成与托管 PostgreSQL 实例生命周期**
  - [ ] 集成 `CloudNativePG` Operator，实现实例创建/升降配/高可用主从切换（LRO 驱动）及数据库/账号管理
- **任务 4.2：自动备份、PITR 时间点恢复与控制台视图**
  - [ ] 对接平台内部 RustFS 实现物理备份与 WAL 归档恢复，补齐监控指标与 Console PCS 管理页

### 阶段五：PCE — Plateau Compute Engine（`compute`）
- **任务 5.1：虚拟化底座定型、租户 VPC 网络与云主机/云盘生命周期**
  - [ ] 完成 KubeVirt / PVE 底座定型，实现租户子网/安全组、持久化云盘快照、VM 启停重装及 Web VNC/SSH 控制台

### 阶段六：PCN 与 PKE（`edge` & `pke`）
- **任务 6.1：PCN 边缘负载均衡与 CDN 缓存治理**
  - [ ] 实现北向公网自定义域名接入、ACME 自动证书、边缘缓存规则与按路径/标签主动失效（Purge）
- **任务 6.2：PKE 托管 Kubernetes 集群与上线前全局安全加固**
  - [ ] 基于 `Cluster API + Kamaji/vCluster` 交付托管控制面与租户工作节点池
  - [ ] 补齐全局网关 `BackendTrafficPolicy`（限流 + 本地 `401`/`429` JSON 覆写）及生产 Cilium `NetworkPolicy`（控制面防护 + 租户 Egress 私网封禁）
