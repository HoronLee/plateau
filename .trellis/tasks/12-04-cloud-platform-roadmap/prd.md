# Plateau 云平台业务演进与技术选型路线图

> **定位说明**：本任务为独立的迭代式路线图文档（Living Roadmap），仅用于锚定 Plateau 面向云计算平台的业务产品方向、阶段演进顺序与大致技术选型；不绑定父子子任务树（因每个阶段本身都会衍生多个大型独立任务），也不在此展开具体实现方法。后续随各阶段推进持续修订。

## Goal

在 Plateau 现有平台控制面（`identity`、`resourcemanager`、`admin`、`audit`、OpenFGA、AIP 契约与代码生成工具链）之上，对标 **Google Cloud Platform (GCP)** 核心云基础设施体系，循序渐进构建一套架构扎实的多租户云计算平台，同时持续检验并演进 Servora 框架能力。

## Business Scope & Direction

### 纳入演进主线的核心云产品

1. **Cloud Run（无服务器容器服务与批处理任务）**
   - 面向租户 `Project -> Location` 提供声明式容器托管（`Service`）与批处理任务（`Job`）。
   - 核心能力：不可变 `Revision` 版本模型、按百分比的灰度流量切分（Traffic Splitting）、基于请求并发的自动扩缩容与缩容到 0（Scale-to-Zero + 冷启动唤醒）、实时日志流与自定义域名绑定。
2. **Cloud SQL（托管关系型数据库）**
   - 优先交付托管 PostgreSQL（后续按需扩展 MySQL），挂载于 `Project -> Location`。
   - 核心能力：实例规格升降配、主从高可用自动故障切换、库与数据库账号管理、自动物理备份与时间点恢复（PITR）、运行监控指标采集。
3. **Compute Engine（IaaS 虚拟机、块存储与虚拟网络）**
   - 面向租户提供底层计算与网络隔离能力，挂载于 `Project -> Location`。
   - 核心能力：租户级虚拟私有网络（VPC / 子网 / 防火墙安全组）、持久化云盘与快照、虚拟机生命周期（创建/启停/销毁/重装）及 Web VNC/SSH 控制台。
4. **Cloud Load Balancing & Cloud CDN（边缘路由与内容加速）**
   - 为平台托管工作负载提供统一的北向公网流量入口、自定义域名接入、ACME 自动 TLS 证书签发、边缘缓存策略、按路径/标签主动缓存失效（Purge）与访问统计。
5. **GKE（托管 Kubernetes 集群）**
   - 在底层虚拟化与租户网络能力成熟后，按需为租户交付独立隔离的托管 Kubernetes 集群（托管控制面 + 租户独占工作节点池）。

### 明确不做或仅作内部支撑的方向

- **不单独对外包装售卖 Cloud Storage（对象存储产品线）**：**RustFS** 仅作为平台内部共享对象存储基础设施（供 Cloud SQL 物理备份/WAL 归档、镜像与制品存储等内部消费）。
- **不做 AI API 中转站**。
- **不做企业 API 变现治理与大数据/BI 产品**（如 Apigee、BigQuery、Looker）。

## High-Level Technical Choices

1. **全面 K8s-Native 运行与开发环境（淘汰 Docker Compose、Traefik 与 Consul）**
   - 放弃 `docker-compose` 开发与部署链路；下线 Consul，服务间注册与发现统一使用 **Servora 内置 Kubernetes 服务发现**（`registry.kubernetes`）。
   - 开发与实验集群支持本地单机 Kubernetes（如 **OrbStack**）与标准 Kubernetes 集群（如 **`k3s --disable=traefik`**，配合 `cert-manager` Let's Encrypt DNS-01 自动签发可信泛域名证书）；部署清单前期采用 Kustomize，后续产品化对外分发时可按需扩展 Helm Chart。
2. **统一边缘网关与认证卸载：Envoy Gateway + Kubernetes Gateway API**
   - 采用 CNCF **Envoy Gateway** 作为全平台唯一北向入口与数据面流量编排底座（`GatewayClass` / `Gateway` / `HTTPRoute`）。
   - 利用 Envoy Gateway `SecurityPolicy` CRD 在边缘完成浏览器端 OIDC 会话卸载（`oidc` + `forwardAccessToken: true`）与 API/CLI 端本地缓存 JWKS 的无状态 `jwt` 验签；复用 `HTTPRoute` 原生权重分流支撑 Cloud Run 灰度发布。
3. **异步长任务机制（LRO）：平台共享库 + PostgreSQL + River**
   - 遵循 Google AIP-151（`google.longrunning.Operation`），**不设中心化 LRO 微服务**，抽成平台级 Go 共享库供各云产品服务内嵌使用。
   - 各业务服务在自身 PostgreSQL 库维护 `operations` 状态表，异步调度采用 **`riverqueue/river`**（PostgreSQL 本地事务原子入队），并结合 K8s Informer / Controller 调谐循环推进状态就绪。
4. **地域与可用区拓扑（Location）：元数据配置 + AIP 资源路径段**
   - **不设独立 Location 微服务**；采用配置元数据加标准资源路径段 `projects/{project}/locations/{location}/...` 建模 Region 与 Zone，支撑单一控制面跨多集群/多节点池路由调度。
5. **项目级机器身份（Project Service Account）**
   - 在 `resourcemanager` 下建模归属客户项目的 `projects/{project}/serviceAccounts/{service_account}`，在 OpenFGA 中引入独立主体类型 `service_account` 参与授权；凭据签发复用 `identity` OAuth2 / OIDC（外部密钥换取短时效 JWT + 集群内 Workload Identity Token Exchange）。
6. **云产品底层引擎选型方向（随具体阶段细化）**
   - **Cloud Run**：Go K8s Operator/Reconciler + Envoy Gateway `HTTPRoute`（按需结合或参考 Knative Serving 缩零唤醒机制）。
   - **Cloud SQL**：基于 **CloudNativePG (CNPG)** Operator 编排实例、高可用与基于内部 RustFS 的备份恢复。
   - **Compute Engine**：不手写底层 Libvirt 虚拟化实现，后续在该阶段从 **KubeVirt**（统一 K8s 调度 KVM + CNI VPC + 块存储）或 **Proxmox VE (PVE) API Go 控制器**等成熟虚拟化底座中进一步评估定型。
   - **GKE**：基于 **Cluster API (CAPI)** + **Kamaji / vCluster**（托管控制面）。
7. **租户工作台与平台运维入口**
   - **Plateau Dashboard**：面向租户用户的统一云工作台（组织/项目切换、成员与 Service Account 管理、各云产品控制台），部署于 Envoy Gateway OIDC 保护之后；具体功能需求待后续独立任务细化。
   - **Admin 租户治理演进**：基础租户巡检与冻结/解冻已在 `app/admin` 落地，后续按合规需要评估限 `super_admin` 的受控应急恢复接口（见 `TODO.md`）。

## Iterative Phases（演进阶段顺序，非父子任务绑定）

1. **阶段一：基础设施 K8s-Native 化与 Envoy Gateway 迁移**（当前推进任务：`12-04-k8s-native-envoy-gateway`）
2. **阶段二：控制面公共支撑与工作台启动**（共享 LRO 库、`locations` 多集群配置抽象、项目级 `ServiceAccount`、`Plateau Dashboard` 需求定义与初版搭建）
3. **阶段三：Cloud Run**（无服务器容器服务与批处理任务）
4. **阶段四：Cloud SQL**（托管关系型数据库）
5. **阶段五：Compute Engine**（虚拟机、块存储与租户网络）
6. **阶段六：Cloud Load Balancing / CDN 与 GKE**（边缘缓存加速与托管 K8s 集群）
