# Knative Serving 与 CloudRun 架构联合探索笔记

> 本文档随联合探索持续更新，目标是把 Knative Serving 的底层机制、Google Cloud Run v2 的 API 抽象以及它们与 Plateau 现有基础设施（Envoy Gateway、`infra/k8s`、OpenFGA）的对应关系彻底摸透，作为后续编写 `proto/plateau/cloudrun/v1` 与 `app/cloudrun` 设计文档的依据。

---

## 1. Knative Serving 核心资源与数据面组件全景

Knative Serving（`serving.knative.dev/v1`）通过 **4 个控制面 CRD** 管理应用生命周期与流量，并通过 **3 个数据面运行时组件** 处理冷启动、并发控制与自动扩缩容：

```mermaid
flowchart TD
    subgraph ControlPlane["Knative 控制面 CRD (serving.knative.dev/v1)"]
        KService["Service (顶层协调入口: template + traffic)"]
        KConfig["Configuration (当前期望配置 HEAD)"]
        KRev1["Revision 00001 (不可变历史快照 v1)"]
        KRev2["Revision 00002 (不可变历史快照 v2)"]
        KRoute["Route (域名与 Revision 流量权重映射)"]
        KIngress["KIngress (ingresses.networking.internal.knative.dev)"]
        HTTPRoute["Gateway API HTTPRoute (net-gateway-api 自动翻译)"]
    end

    subgraph DataPlane["请求数据面 (Envoy Gateway + Knative 运行时)"]
        Envoy["Envoy Gateway (公网与内网双网关)"]
        Activator["Activator (零副本唤醒缓冲与突发保护)"]
        QP["Queue-Proxy Sidecar (并发计数、探针、优雅排空)"]
        UserContainer["租户业务容器 (监听 PORT=8080)"]
        KPA["KPA 自动扩缩器 (采集并发指标并调节 Deployment 副本数)"]
    end

    KService -->|"管理 spec.template"| KConfig
    KService -->|"管理 spec.traffic"| KRoute
    KConfig -->|"首次发布生成快照"| KRev1
    KConfig -->|"变更模板生成新快照"| KRev2
    KRoute -->|"按权重或 Tag 指向"| KRev1
    KRoute -->|"按权重或 Tag 指向"| KRev2
    KRoute -->|"生成内部抽象路由"| KIngress
    KIngress -->|"net-gateway-api 翻译"| HTTPRoute
    HTTPRoute -->|"挂载至允许的 Listener"| Envoy

    Envoy -->|"零副本冷启动或超载时"| Activator
    Activator -->|"触发扩容并暂存请求直到就绪"| QP
    Envoy -->|"副本充裕热态直连"| QP
    QP -->|"转发本地请求"| UserContainer
    KPA -.->|"拉取实时并发度并扩缩 Deployment"| QP
```

### 1.1 为什么要把 `Service` 拆成 `Configuration` + `Revision` + `Route`？
- **普通 K8s `Deployment` 的痛点**：改镜像即滚动替换，本身没有“把 10% 流量分给新版本、90% 留给旧版本，同时给新版本单独开一个 `https://canary---my-app...` 预览网址”的一等公民能力。
- **Knative 的解法**：
  - 用户日常只需要读写顶层的 **`Service`**。
  - `Service.spec.template` 交给同名 **`Configuration`**；每次模板变化（换镜像、改环境变量、改内存限制），`Configuration` 都会派生出一个**只读不可变的 `Revision`**，而不会原地篡改旧版本。
  - `Service.spec.traffic` 交给同名 **`Route`**；`Route` 可以把流量按百分比分给任意几个存活的 `Revision`，或者指定 `latestRevision: true` 始终跟随最新就绪的 `Revision`。因此**回滚或灰度切流只需改 `spec.traffic`，毫秒级改路由权重，无需重新构建或重启旧版本配置**。

---

## 2. 网络层与 `KIngress` 解密：为什么不需要 `net-kourier` / `net-istio` / `net-contour`？

### 2.1 官方文档里的 “Ingress ≠ Kubernetes Ingress” 是什么意思？
Knative 架构文档特别提示：*"Ingress in this case, does not refer to the Kubernetes Ingress Resource."*

原因在于早期 Kubernetes 原生的 `networking.k8s.io/v1 Ingress` 标准功能过于简陋（原生不支持按百分比切分流量权重、不支持复杂的重试与按 Tag 派生子路由）。因此：
1. Knative Serving 核心（`serving-core.yaml`）**自己不包含任何反向代理数据面**，而是定义了一个仅供内部解耦使用的抽象 CRD：**`ingresses.networking.internal.knative.dev`**（简称 **`KIngress`**）。
2. `Route` 控制器算出域名和百分比权重后，写出一张 `KIngress` 规则单；随后必须由某个 **`net-*` 网络层插件**监听 `KIngress`，把它翻译成具体网关认识的资源。

### 2.2 四大官方网络层插件对比与 Plateau 现状

| 插件 | 翻译产物 | 适用场景 | Plateau 是否需要 |
| --- | --- | --- | --- |
| `net-istio` | Istio `Gateway` + `VirtualService` | 已全量采用 Istio Service Mesh 的重型集群 | **不需要**（过重，且与现有网关重叠） |
| `net-contour` | Project Contour `HTTPProxy` | 以 Contour 作为集群入口网关的集群 | **不需要** |
| `net-kourier` | 自带独立 Envoy 控制面直接下发 xDS | 集群原本**没有任何网关**时的开箱即用轻量选择 | **不需要**（再装会出现两套 Envoy 抢入口） |
| **`net-gateway-api`** | Kubernetes 标准 **`gateway.networking.k8s.io/v1 HTTPRoute`** | 已部署支持 Gateway API 的现代网关（如 **Envoy Gateway**） | **已采用并配置完成** |

### 2.3 本项目仓库内已落地的完整网络链路核对

核对 `just/k8s.just`、`deploy/k8s/knative/configmaps.yaml` 与 `deploy/k8s/gateway/gateway.yaml`：
1. **离线组件齐全**：`just k8s::bootstrap` 已按顺序安装 `cert-manager` → `envoy-gateway` → `knative-serving-crds` → `knative-serving-core` → `knative-net-gateway-api`。
2. **公网与集群内双网关分流**：
   - `knative-serving/config-network` 已指定 `ingress-class: "gateway-api.ingress.networking.knative.dev"`，`domain-template: "{{.Name}}-{{.Namespace}}.{{.Domain}}"`，`tag-template: "{{.Tag}}---{{.Name}}"`。
   - `knative-serving/config-gateway` 将：
     - **公网外部流量（`external-gateways`）** 指向 `plateau/plateau-gateway`（对应 `LoadBalancer` Service `envoy-plateau-gateway`）。`plateau-gateway` 上的 `run-https` Listener 监听 `:443` + `*.run.plateau.localhost`，通过 `allowedRoutes.namespaces.from: Selector` 自动放行所有带 `plateau.dev/workload-namespace: "true"` 标签的租户工作负载 Namespace（`pcp-xxxx`）中由 `net-gateway-api` 生成的 `HTTPRoute`。
     - **仅集群内流量（`local-gateways`）** 指向 `plateau/plateau-internal-gateway`（对应纯集群内 `ClusterIP` Service `envoy-plateau-internal`）。当租户服务标记 `networking.knative.dev/visibility: cluster-local` 时，`net-gateway-api` 只将路由挂载到该内部网关，公网无法访问。
3. **产品 API 中的 `ingress` 字段重名辨析**：
   - Google Cloud Run v2 `Service` Proto 里也有一个叫 `ingress`（类型 `IngressTraffic`）的字段，它指的不是 K8s Ingress 控制器，而是**该服务的网络访问来源可见性（Visibility）**：在我们的架构下天然对应 **公网可访问（挂载 `plateau-gateway`）** 与 **仅集群内网可访问（打 `cluster-local` 标签，仅挂载 `plateau-internal-gateway`）** 两种模式。
4. **巡检发现的待修补项**：
   - `deploy/k8s/overlays/local/kustomization.yaml` 已包含 `- ../../knative`，但 `deploy/k8s/overlays/prod/kustomization.yaml` 目前只引入了 `../../apps` 与 `../../gateway`，尚未包含 `../../knative` 以及将 `config-domain` 中的 `run.plateau.localhost` 替换为生产 `run.example.com` 的 Kustomize patch，后续落地 `app/cloudrun` 部署清单时应一并补上。

---

## 3. 对照 `google/cloud/run/v2`：为什么同一个微服务里有三个 gRPC/HTTP Service？

遵循本项目 AIP-191 单包多 service 规范（与 `proto/plateau/resourcemanager/v1` 中同一微服务承载 `OrganizationService`、`ProjectService`、`ServiceAccountService` 一致），`package plateau.cloudrun.v1` 全部运行在**同一个 `app/cloudrun/service` 进程**内，按资源层级划分为三个接口组：

| Proto `service` | 对应 Google Cloud Run / Knative 资源 | 面向用户的核心作用 | 读写属性 |
| --- | --- | --- | --- |
| `LocationService` | `plateau.location.v1` | 控制台“创建服务”第一步列出并查询支持 CloudRun 的可用地域/集群（如 `local`、`asia-east1`）。直接装配现成的 `infra/location.NewHandler(pool, "cloudrun")`，零业务手写代码。 | 纯只读 |
| `ServiceService` | `google.cloud.run.v2.Services` ↔ Knative `kind: Service` | **唯一的核心写入口**：创建/查看/列出/更新/删除容器服务。无论是部署新镜像、调整环境变量与 CPU/内存/扩缩容范围（改 `template`），还是灰度切流、添加 Tag 预览链接、一键回滚流量（改 `traffic`），全部通过它完成。 | 读写（CRUD） |
| `RevisionService` | `google.cloud.run.v2.Revisions` ↔ Knative `kind: Revision` | 查看每次修改 `template` 后由 Knative 自动生成的不可变历史版本快照（镜像摘要、就绪条件、当前活跃副本数），并在灰度/回滚时作为目标版本来源；同时提供按版本归属的实时容器日志流（SSE）排障入口。 | 对租户只读（回收交给 Knative GC） |

---

## 4. `EnvVar` 与敏感配置：微服务项目 vs 云平台的 Secret Manager

1. **`EnvVar` 的归属**：
   - `EnvVar` 是租户为**自己的业务容器**注入的运行时环境变量（如 `DATABASE_URL`、`API_KEY`、`GIN_MODE`）。
   - Knative 系统自动注入并保留的环境变量主要是 `PORT`（默认 `8080`）以及只读元信息 `K_SERVICE`、`K_REVISION`、`K_CONFIGURATION`。
2. **独立 Secret Manager 是否必要？**
   - **平台自身微服务**（`identity`、`admin`、`cloudrun` 等）直接使用 K8s Secret + 环境变量，不需要自建 Secret Manager。
   - **独立的 Secret Manager 云产品**（如 GCP Secret Manager、AWS Secrets Manager）属于大型公有云中后期的独立计费产品（提供跨产品密钥版本管理、KMS 轮转与独立 IAM 审计），因此 Google Cloud Run v2 的 `EnvVar` 通过 `secret_key_ref` 跨服务引用 Secret Manager。
   - **轻量云平台 / 现代 PaaS（Vercel、Railway、Fly.io、Dokploy）的常见实践**：在尚未建设独立 Secret Manager 产品前，提供**应用内联敏感环境变量（Secret EnvVar）与私有镜像拉取凭据托管**：
     - 用户写入时通过 `INPUT_ONLY` 字段传入敏感值；
     - `cloudrun-service` 自动在该项目受管的工作负载 Namespace（`pcp-xxxx`）中创建/更新受管 K8s `Secret`（`Opaque` 用于敏感环境变量，`kubernetes.io/dockerconfigjson` 用于私有仓库 `imagePullSecrets`），并在 Knative `Service` 容器中以 `valueFrom.secretKeyRef` 引用；
     - 任何 `GetService` / `ListServices` / `GetRevision` 响应均不回显明文（只告知该变量已绑定受管密钥），删除服务时级联清理对应 K8s `Secret`。

---

## 5. 控制面数据存储、K8s 客户端与 `Informer` 概念澄清

### 5.1 PostgreSQL vs Knative：谁存什么？
- **实时运行态（Status）的唯一真相源是 K8s 集群内的 Knative，绝不落盘同步到 PostgreSQL**：
  - 服务的 `url`、`observed_generation`、`reconciling`、`conditions`、`latest_ready_revision`、实际流量分布 `traffic_statuses`、副本数以及 Pod 事件/日志，全部从目标地域 K8s 集群实时读取投影，彻底杜绝双写或状态同步滞后造成的“数据库显示运行中、集群其实已崩溃”等不一致问题。
- **PostgreSQL 若引入，仅作为跨集群的“薄服务目录索引表（Catalog）”**（待评估是否保留）：
  - 用途：支持本平台统一的 `entcrud.List` 游标分页、按名称/时间过滤排序、跨地域汇总列表（如列出某 Project 下所有地域的服务）以及在某个地域 K8s 集群短暂网络抖动时不阻塞项目服务目录页加载；仅存 `project_id`、`location_id`、`service_id`、`display_name`/`description`、`k8s_uid`、时间戳等轻量标识。
  - 备选对比：若首版不需要跨地域聚合列表且接受受限于 K8s 原生列表过滤能力，甚至可以探讨完全无 PG 的纯 K8s API 直通模式（但考虑到阶段 3.2 的 `Job` 执行历史在 K8s TTL 清理后仍需留存、自定义域名需全局唯一防抢注，`cloudrun` 数据库早晚会被使用）。

### 5.2 按需直连 K8s API vs `Informer` 本地内存缓存
- **`Informer` 是什么**：`client-go` 提供的 `List + Watch` 本地内存镜像机制，常用于集群内高频调谐的 Operator/Controller，将远端 K8s 资源全量同步缓存在当前 Go 进程内存中。
- **为什么 `app/cloudrun` 控制面首版不建议建 `Informer` 缓存**：
  1. 多集群连接池（`infra/k8s.Pool`）支持运行时动态增删改地域集群，为每个远端集群维护跨 Namespace 的 Knative Informer 生命周期复杂，且需要集群级 `ClusterRole` `watch` 权限；
  2. 用户刚调用 `CreateService` / `UpdateService` 紧接着刷新 `GetService` 时，异步 Watch 内存缓存可能尚未追上最新 `resourceVersion`（写后读陈旧）；
  3. 控制台与 API 请求频率远低于控制器调谐，直接通过目标集群 Typed Client 按需 `Get` / `List`（单 Namespace 作用域，毫秒级返回）既准确又无状态。

### 5.3 Knative Go 客户端选型：使用官方 `knative.dev/serving`，不手写/vendor 结构体
- **结论**：不手写或复制简化版 Knative Go 结构体，直接引入上游官方 `knative.dev/serving`（集群 `knative-v1.24.1` 对应 Go module 版本 `v0.51.1`），使用官方生成的 `knative.dev/serving/pkg/apis/serving/v1` 类型与 `knative.dev/serving/pkg/client/clientset/versioned` 强类型客户端。
- **待做验证**：仓库根 `go.mod` 当前使用 `k8s.io/{api,apimachinery,client-go} v0.37.3`，而 `knative.dev/serving v0.51.1` 声明 `v0.36.5`；需在规划期实测 Go MVS 统一升级至 `v0.37.3` 后的编译与类型兼容性。

---

## 6. 通配域名方案对比：`*.localhost` vs `nip.io` / `sslip.io` vs 生产自有域名

- **`nip.io` / `sslip.io` 的原理**：公开的免配置通配 DNS 反射服务。当查询 `foo.bar.127.0.0.1.sslip.io` 或 `app.203.0.113.10.nip.io` 时，其公共 DNS 服务器直接从域名文本中提取内嵌 IP 作为 `A` 记录返回。Knative 官方快速入门常用它，是为了让没有域名也没有证书的新手在临时环境跑通明文 HTTP。
- **对比本项目已落地的 `*.run.plateau.localhost`（本地）+ `*.run.<domain>`（生产）**：
  1. **本地开发（`*.run.plateau.localhost` 全面优于 `sslip.io`）**：依据 RFC 6761，操作系统与浏览器在本地直接把任意层级 `*.localhost` 解析回环地址，**零外部网络依赖**（离线可用、不受公共 DNS 污染或限流影响），且已配合本地 `cert-manager` 自签根 CA 实现全链路真实 HTTPS（`deploy/k8s/overlays/local/tls.yaml`）；而 `sslip.io` 属于所有人共用的公共后缀，无法安全签发泛域名公共证书且存在跨站共享父域风险。
  2. **无域名的临时公网测试服务器（`sslip.io` 的唯一适用场景）**：若在尚未购买正式域名时将平台部署到某台公网云主机临时演示（`.localhost` 无法跨机器访问），可将 `config-domain` 临时设为 `<公网IP>.sslip.io`；正式环境则使用自有域名 `*.run.<domain>` + Let's Encrypt DNS-01 通配符证书（`deploy/k8s/overlays/prod/certificate.yaml`）。

---

## 7. 深度拆解：K8s vs Knative vs GCP Cloud Run、自动扩缩容与缩零机制

### 7.1 我们是否需要修改 Knative 或编写自研 CRD / Controller？GCP 是怎么做的？
1. **Plateau 完全不需要改动 Knative，也不需要编写自研 CRD 或 K8s Operator/Controller**：
   - Knative Serving 自身已经是一整套成熟的 Kubernetes CRD + Controller（包含 `controller`、`autoscaler`、`activator`、`webhook` 与 `net-gateway-api-controller`）。
   - `app/cloudrun` 的定位是**多租户云产品控制面（API 契约翻译、多集群路由、权限治理与排障聚合层）**：负责鉴权、初始化租户 `pcp-xxxx` Namespace 与受管 K8s Secret、将面向租户的高层 Protobuf 请求翻译为标准 `serving.knative.dev/v1 Service` 下发至对应地域集群，并实时投影状态与日志。在 Knative 之上再包一层自研 CRD 只会造成状态二次同步与套娃复杂度。
2. **GCP Cloud Run 的底层真实架构对比**：
   - **API 同源**：Knative 本身就是 Google 于 2018 年将内部 Serverless 容器抽象开源的产物，因此 Google Cloud Run 的核心概念（`Service`、`Revision`、`TrafficTarget`、缩零与按请求并发扩缩）与 Knative 完全同源（Cloud Run Admin API v1 直接兼容 Knative Serving YAML，v2 则演进为强类型 AIP Protobuf）。
   - **运行时差异**：
     - **GCP 全托管 Cloud Run（Fully Managed）**：控制面接收请求后，底层不跑在常规 K8s 上，而是直接调度到 Google 内部集群管理系统 **Borg**，并用 **gVisor**（Go 编写的用户态 Linux 系统调用沙箱内核）包裹租户容器实现强多租户内核隔离。
     - **Cloud Run for Anthos / GKE（以及 IBM Cloud Code Engine、阿里云 ASK Knative、OpenShift Serverless）**：底层完全就是 **Kubernetes + Knative Serving**。Plateau 采用的正是这条标准云原生架构；若未来需要增强不可信租户代码的内核隔离，仅需在 K8s 节点安装 `gVisor` / Kata Containers `RuntimeClass` 并在 Knative 开启 `PodSpec.runtimeClassName`，无需推翻 `app/cloudrun` 控制面代码。

### 7.2 K8s 本身有没有扩缩容？Knative 到底比原生 K8s 多做了什么？
- **原生 K8s 的分工**：
  - `Deployment` / `ReplicaSet` 控制器纯粹是“期望状态追赶器”：只负责维持 `spec.replicas = N`，不感知业务流量。
  - `kube-scheduler` 负责**节点放置（Node Placement）**：当出现待调度的 Pod 时，根据集群各 Node 的剩余 CPU/内存、亲和性与拓扑分布策略（`topologySpreadConstraints`），决定把 Pod 放到哪台具体机器上。
  - K8s 原生虽然自带 **`HPA`（HorizontalPodAutoscaler）**，但 HPA 主要依赖 `metrics-server` 轮询 **CPU / 内存使用率**（默认 15s 周期，对突发 HTTP 流量滞后明显），且 **HPA 原生无法缩容至 `0`**（缩到 0 后原生 K8s `Service` 没有请求暂存组件，首个请求会直接连接失败）。
- **Knative 的核心价值 = 控制面编排翻译 + HTTP 流量感知数据面**：
  1. **控制面翻译**：把单一 `Knative Service` 自动拆解为按版本不可变的 `Revision`（每个对应一套底层 K8s `Deployment`）以及支持百分比灰度切流与预览子域名的 `Route`（自动生成 `HTTPRoute`）。
  2. **数据面闭环（`Activator` + `Queue-Proxy` + `KPA`）**：补齐了原生 K8s 缺失的**毫秒级请求并发感知**与**零副本无损唤醒**能力。

### 7.3 关键职责辨析：`Activator` vs `KPA` vs `kube-scheduler`

| 组件 | 真实职责 | 常见误区澄清 |
| --- | --- | --- |
| **`Activator`** | **纯数据面 HTTP 请求缓冲与唤醒哨兵**。当 Revision 处于 `0` 副本（或突发流量超过 `target-burst-capacity`）时，网关将请求发给 `Activator`；它**按住 HTTP 连接不断开**，同时通知 `KPA` 有流量到达，等新 Pod 就绪后再把暂存的请求转发过去。 | `Activator` **不负责**创建或拉起 `Deployment`，它不写工作负载副本数。 |
| **`KPA` (`autoscaler`)** | **总副本数计算器**。每 2 秒汇总 `Activator` 与各 Pod 内 `Queue-Proxy` 上报的实时请求并发数（或 RPS），算出当前该 Revision 总共需要几个 Pod（整数 `N`），并将底层 `Deployment.spec.replicas` 更新为 `N`。 | `KPA` **不负责**决定 Pod 在各个物理 Node 之间的分配比例；算完总个数 `N` 后，具体落到哪个 Node 完全由 K8s 原生 **`kube-scheduler`** 决定。 |
| **`Queue-Proxy`** | 注入在每个业务 Pod 内的轻量反向代理 Sidecar。负责统计该 Pod 当前正在处理的并发请求数供 `KPA` 采集、执行 `containerConcurrency` 硬并发限流、代跑就绪探针，并在缩容停机前优雅排空在途请求。 | 租户无需感知它，但它会占用少量 Pod CPU/内存预算。 |

```mermaid
sequenceDiagram
    participant Client as 外部客户端
    participant Envoy as Envoy Gateway
    participant Act as Activator (数据面缓冲)
    participant KPA as KPA (Autoscaler)
    participant K8s as K8s Deployment + Scheduler + Kubelet
    participant Pod as 新 Pod (Queue-Proxy + 业务容器)

    Note over Envoy,Pod: 初始状态：60s 无流量，副本数为 0，HTTPRoute 后端指向 Activator
    Client->>Envoy: 发起首个 HTTPS 请求
    Envoy->>Act: 转发请求
    Note over Act: Hold 住连接（挂起等待，不返回 502）
    Act->>KPA: 上报并发指标（0 -> 1 唤醒信号）
    KPA->>K8s: 修改 Deployment spec.replicas = 1
    K8s->>Pod: kube-scheduler 选定 Node，kubelet 拉起容器并通过就绪探针
    Pod-->>Act: 端点 Ready
    Act->>Pod: 转发暂存的首个 HTTP 请求
    Pod-->>Client: 返回业务响应（用户仅感知冷启动耗时，零报错）
    Note over Envoy,Pod: 流量充裕热态：KPA 将直连路由切回 Pod Service（突发超载时再切回 Activator）
```

### 7.4 无请求多久缩至 `0`？高并发扩容上限由什么决定？（基于仓库 `knative-v1.24.1` 实测默认配置）

直接核对仓库内置 `deploy/k8s/vendor/knative-serving-core.yaml` 中的 `config-autoscaler` 默认值：

1. **完全无请求时缩至 `0` 的时间：默认约 `60s ~ 90s`**
   - **`stable-window: "60s"`（稳定观察窗口）**：最后一个请求结束后，KPA 需确认过去连续 **60 秒**窗口内的平均并发降为 0，才触发缩零决策（避免偶发间隔几秒的请求反复冷启动）。
   - **`scale-to-zero-grace-period: "30s"`（网络交接宽限上限）+ `scale-to-zero-pod-retention-period: "0s"`（额外驻留时间）**：决定缩零后，先将网关路由无缝切回 `Activator`，确认网络规则生效（上限最多等 30 秒，Envoy Gateway 通常数秒内完成）后立即回收最后一个 Pod。
   - *(注：新建 Revision 默认 `initial-scale: "1"` 会先拉起 1 个 Pod 验证启动健康；若需常驻免冷启动，设置单服务 `min-scale >= 1` 即可永不缩零。)*

2. **高流量扩容机制与四层上限**
   - **何时扩容**：默认按**并发请求数（Concurrency）**而非单纯 QPS 计算（`container-concurrency-target-default: "100"` × `target-percentage: "70%"` = **单 Pod 目标维持约 70 个并发在途请求**）。若 `6s` 紧急窗口（`panic-window-percentage: "10%"`）内并发达到目标的 `200%`（140 并发），立即进入 **Panic 紧急模式**，每 2 秒最多按 `max-scale-up-rate: "1000.0"` 倍速极速扩容。
   - **扩容上限由以下 4 层从内到外共同决定（取最小值）**：
     1. **单服务 `autoscaling.knative.dev/max-scale`**：注意 Knative 原生默认值为 `"0"`（代表**无上限**！）。**重要工程结论**：在多租户云平台中，若不设默认上限，租户死循环调用或遭攻击可能耗尽全集群资源；因此 `app/cloudrun` 应参考 Google Cloud Run（默认限制单服务最大实例数，如默认 `10` 或 `20`），在 API 未显式传入时赋予安全的默认 `max_instance_count`，或在集群 `config-autoscaler` 配置 `max-scale` / `max-scale-limit` 护栏。
     2. **集群级 Knative `max-scale-limit`**：平台管理员限制租户可填写的 `max-scale` 绝对峰值。
     3. **租户项目 Namespace 的 K8s `ResourceQuota`**：限制整个项目所有服务合计可申请的 CPU / 内存总额。
     4. **K8s 集群所有 Node 的可用算力总和**（超出后新 Pod 停留在 `Pending`）。

### 7.5 未来如何调整扩缩容参数，甚至替换/自研扩缩容算法？
完全无需魔改 Knative 源码，Knative 原生提供三级扩展能力：
1. **全局级（运维改 `knative-serving/config-autoscaler` ConfigMap）**：调整全局默认并发目标、时间窗口、缩零延迟、`max-scale-limit`，控制器实时热更新。
2. **服务/版本级（`app/cloudrun` 写 Revision Annotations）**：在 `spec.template.metadata.annotations` 按服务设置 `min-scale`、`max-scale`、`metric`（`concurrency` 或 `rps`）、`target`、`scale-down-delay`、`scale-to-zero-pod-retention-period`。
3. **算法级（可插拔 `PodAutoscaler` Class）**：
   - Knative 内部将扩缩容解耦为 `PodAutoscaler` CRD，通过 `autoscaling.knative.dev/class` 路由给不同控制器：
   - 默认 `"kpa.autoscaling.knative.dev"`（请求并发/RPS 驱动，支持缩零）；
   - 官方内置备选 `"hpa.autoscaling.knative.dev"`（切换为 K8s 原生 HPA，支持按 **CPU / 内存利用率** 扩缩容，但不支持缩零）；
   - 若未来需要自研扩缩容算法（例如针对 AI 推理按队列深度或 GPU 显存预测扩缩），只需独立编写一个小型 Controller 监听自定义 class（如 `"gpu-scaler.plateau.dev"`）并回写 `PodAutoscaler` 状态与目标规模即可，与 Knative 主干完全解耦。

### 7.6 从原生 K8s 四件套到单一 Knative Service 的真实派生关系

对照官方文档 [`convert-deployment-to-knative-service`](https://knative.dev/docs/serving/convert-deployment-to-knative-service/#benefits)，Knative Serving 并没有发明新的底层容器运行机制，而是对 K8s 原生内建资源进行了**“按版本多实例编排 + HTTP 请求数据面增强”**的高层封装：

- **原生 K8s 暴露一个弹性 Web 服务需要手写并协同维护 4 类资源**：`Deployment`（管容器副本）+ `ClusterIP Service`（管内部负载均衡）+ `Ingress / HTTPRoute`（管外部域名与 TLS）+ `HPA`（按 CPU/内存扩缩，且无法缩至 0）。
- **Knative Service 的一句话本质**：
  1. **一对多版本化 `Deployment` 工厂**：你每提交一次模板变更产生一个 `Revision`（如 `app-00001`、`app-00002`），Knative 就在底层自动创建一个**独立的原生 K8s `Deployment`**（`app-00001-deployment`、`app-00002-deployment`）并自动注入 `Queue-Proxy` Sidecar。真正管镜像拉取、Pod 重启、节点调度的，100% 仍是 K8s 原生 `Deployment -> ReplicaSet -> Pod`。正因为不同版本对应不同 `Deployment`，两个版本才能同时存活（甚至一个缩到 0、一个跑 5 个副本），从而实现毫秒级百分比切流、Tag 预览 URL 与秒级流量回滚。
  2. **替代原生 HPA + 补齐缩零唤醒层**：用 `Activator`（0 副本请求暂存）+ `Queue-Proxy`（实时并发度量）+ `KPA`（毫秒级请求驱动算副本数并改写对应 `Deployment.spec.replicas`）替代了反应慢且不能缩零的原生 HPA。

---

## 8. Tag 预览网址、自动 GC、多租户套餐配额与 Serverless 容器计费模型

### 8.1 Tag 预览网址是什么？是不是每个 Revision 默认都有临时网址？
- **默认不是每个 Revision 都有独立网址**：为防止已淘汰或含历史漏洞的旧 Revision 仍能被公网直接扫描访问，Knative 默认只暴露主域名 `https://<service>-<namespace>.run.<domain>`（按 `spec.traffic` 权重分发）。
- **Tag 预览网址（对标 Vercel Preview URL）**：只有当用户在某条 `traffic` 规则上显式指定了 `tag`（如 `tag: "staging"` 或 `tag: "pr-42"`）时，Knative 才会按照 `tag-template`（本项目已配置为 `{{.Tag}}---{{.Name}}`）额外生成一条**直达该指定 Revision 的专属预览域名**：
  - 主域名：`https://my-app-pcp-xxxx.run.plateau.localhost`（可保持 `100%` 流量仍在稳定版 `v1`）
  - 预览域名：`https://staging---my-app-pcp-xxxx.run.plateau.localhost`（对应的 `v2` 条目可设 `percent: 0`，即主域名一丁点流量都不分给 `v2`，但研发/测试访问 `staging---` 网址时 100% 命中 `v2`）。
  - 验证通过后再把主域名权重切给 `v2`；删掉 `tag` 后该临时预览网址立即下线。

### 8.2 历史 Revision 自动垃圾回收（GC）需要手写代码吗？
- **完全不需要手写逻辑**。Knative 内置 `gc` 控制器（通过 `knative-serving/config-gc` 管理，`knative-v1.24.1` 默认规则：任何正在承载大于 0% 流量的、绑定了 `tag` 的、或是最新就绪的 Revision 均视为活跃态**永不回收**；已退出的历史非活跃 Revision 默认保留最近 20 个及 48 小时内创建的快照，超出后由 Knative 自动清理对应 Revision 与底层 K8s Deployment）。

### 8.3 组织/项目套餐配额（Quotas）行业惯例与用户体验裁剪
1. **云平台套餐通常限制什么？**
   - **Project 数量**：通常只设宽松的防刷软上限（空 Project 不占算力，不是核心成本项）。
   - **核心套餐差异化配额集中在“并发算力天花板”与“休眠策略”**：
     - **项目级并发总算力（vCPU / 内存总额）**：在 K8s 中天然对应给该项目的 `pcp-xxxx` Namespace 下发一张原生 **`ResourceQuota`**（如免费版项目总上限 `2 vCPU / 4 GiB`，Pro 版 `32 vCPU / 64 GiB`），由 K8s API Server 原生硬拦截。
     - **单服务实例上限与常驻权限**：如免费版单服务最多扩容 `3` 个实例且必须允许空闲休眠（`min = 0`）；付费版允许开启常驻免冷启动热实例（`min >= 1`）及更高扩容上限。
2. **如何避免把底层扩缩容技术细节暴露给用户？**
   - **彻底隐藏的底层机制**：`KPA`、`Activator`、`Queue-Proxy`、滑动窗口秒数、Panic 阈值、Pod/Deployment/Namespace 名称等 100% 对外屏蔽。
   - **转化为直观业务开关（默认折叠/给好默认值）**：用户默认一键部署时无需填写任何扩缩容参数（系统默认开启**“空闲自动休眠 `0` 实例 ~ 峰值封顶 `10` 实例”**）；仅在高级选项中以通俗语义提供“空闲时保持常驻实例数（避免冷启动）”与“最大实例上限（账单防刷保护阀）”，兼顾零门槛体验与成本可控性。

### 8.4 三类云托管形态与计费模型对比（Cloudflare Workers vs 雨云 RCA vs Cloud Run）

| 维度 | 边缘函数 Serverless<br/>（Cloudflare Workers） | 轻量容器 PaaS / 云应用<br/>（雨云 RCA / Sealos） | Serverless 容器托管<br/>（Google Cloud Run / **Plateau CloudRun**） |
| --- | --- | --- | --- |
| **底层运行时** | 自研 V8 Isolate（`workerd`），非完整 Linux 容器 | K8s 原生常驻 `Deployment` / `StatefulSet`（无缩零） | **K8s + Knative Serving**（标准 OCI 容器 + 自动缩零与请求弹性） |
| **可运行负载** | 受限 JS/Wasm/Python 子集，无任意二进制 | 任意常驻容器、面板、游戏服、带盘有状态应用 | **任意无状态 HTTP/gRPC Web 容器镜像**（监听 `PORT` 即可） |
| **空闲时资源占用** | 0（毫秒级唤醒） | **24 小时常驻占满所选 CPU/内存**（除非手动关机） | **无流量 60s 后自动缩至 0 实例，不占算力**（也可设常驻） |
| **主流计费公式** | 请求次数 + 实际执行 CPU 毫秒数 | **按小时扣费**：（选定 CPU 核数 + 内存 GB + 磁盘 + IP）× 小时 + 公网流量（雨云折算为虚拟货币“雨点”每小时结算，内网流量免费） | **按实例实际存活秒数 + 公网出流量计费**：$\sum(\text{Pod 存活秒数} \times \text{vCPU/内存单价}) + \text{公网流量 GB}$。**缩零期间存活秒数为 0，完全不扣算力费**；内网（`cluster-local`）调用免公网流量费 |

> **对 Plateau 未来计费模块（`app/billing`）的启示**：
> - GCP 全托管 Cloud Run 默认的“请求间隙冻结 CPU 按 100ms 计费”依赖 Google 自研 Borg + gVisor 内核调度；在标准 K8s + Knative 架构上，行业通用且最精确易落地的计量口径是 **“实例实际存活秒数（`vCPU·秒` + `GiB·秒`，缩零即 0 费用；若开启常驻则自动退化为类似雨云 RCA 的按时长计费）+ 公网出站流量 GB”**。至于商业结算层是用现金余额还是类似“雨点”的平台点数，仅是账单折算单位差异，不影响 `app/cloudrun` 底层的计量维度。

---

## 9. 对外参数业务语义 → Knative 字段逐项翻译表 & OpenFGA 建模颗粒度

### 9.1 借鉴 Sealos App Launchpad 与 Google Cloud Run v2 的参数翻译机制

在代码实现上，`app/cloudrun` 并不是把整份晦涩的 Kubernetes `PodSpec` 原样透传给用户，而是定义一组**业务语义清晰、带安全默认值与强校验**的 Protobuf 字段，由 `biz/data` 层确定性地一对一翻译为 `knative.dev/serving/pkg/apis/serving/v1.Service`（外加受管 K8s `Secret`）：

| 分类 | Proto 字段草案 | 面向租户的业务语义与默认值 | 代码层向 Knative / K8s 的精确翻译逻辑 |
| --- | --- | --- | --- |
| **标识与目录** | `name`、`display_name`、`description` | 资源名 `projects/{project}/locations/{location}/services/{service}`（`service` ID `<= 30` 字符 DNS label）；展示名与备注 | `service` ID 映射为 Knative `Service.ObjectMeta.Name`，`project` 映射为 20 字符 `pcp-xxxx` Namespace；目录信息持久化至 PG `cloudrun_services` 表 |
| **镜像与启动** | `image`、`command`、`args` | 必填容器镜像地址；可选覆盖镜像默认 `ENTRYPOINT` 与 `CMD` | 直接赋值 `Container.Image`、`Container.Command`、`Container.Args` |
| **私有仓库凭据** | `registry_auth`（`INPUT_ONLY`：`server`、`username`、`password`） | 拉取私有镜像仓库所需的账号密码/Token（查询绝不回显，支持更新覆盖或清除） | 在 `pcp-xxxx` Namespace 托管 `kubernetes.io/dockerconfigjson` 类型 K8s `Secret`，写入 `PodSpec.ImagePullSecrets` |
| **网络与协议** | `container_port`、`protocol`、`ingress` | 监听端口（默认 `8080`，自动注入 `PORT` 环境变量）；协议枚举（默认 `HTTP1`，可选 `H2C` 支持 gRPC/HTTP2）；可见性枚举（默认 `ALL` 公网 HTTPS，可选 `INTERNAL_ONLY` 仅集群内网） | `Container.Ports[0].ContainerPort`；协议枚举翻译为 Knative 约定的端口名 `""`/`"http1"` 或 `"h2c"`；可见性枚举为 `INTERNAL_ONLY` 时给 Knative `Service.Labels` 写入 `networking.knative.dev/visibility: "cluster-local"` |
| **计算规格** | `cpu`、`memory` | 单实例 CPU（默认 `"500m"`，校验如 `100m ~ 4` 核）与内存（默认 `"512Mi"`，校验如 `128Mi ~ 8Gi`）。采用标准定量字符串而非硬编码档位枚举，前端可自由渲染为滑块或档位卡片，后端增减档位免改 Proto | `resource.ParseQuantity` 校验上下限后，同步写入 `Container.Resources.Requests` 与 `Limits` |
| **弹性与超时** | `min_instance_count`、`max_instance_count`、`max_instance_request_concurrency`、`timeout_seconds` | 最小常驻实例（默认 `0` 自动休眠）；最大扩容实例上限（默认 `10`，硬顶 `100` 防刷）；单实例最大并发请求数（默认 `80`）；单次请求超时秒数（默认 `300s`，上限 `600s`） | `min/max` 格式化为字符串写入 `RevisionTemplate.Annotations` 的 `autoscaling.knative.dev/{min-scale,max-scale}`；并发与超时直赋 `RevisionSpec.ContainerConcurrency` 与 `TimeoutSeconds` |
| **环境变量** | `repeated EnvVar env`（`name` + 明文 `value` 或 `INPUT_ONLY` `secret_value`） | 业务容器运行环境变量（校验拦截 `PORT`、`K_SERVICE` 等系统保留键；敏感变量不回显明文） | 明文直赋 `corev1.EnvVar.Value`；敏感值汇总托管至同 Namespace 的 `Opaque` K8s `Secret`，翻译为 `ValueFrom.SecretKeyRef` |
| **健康探针（可选）** | `startup_probe`、`liveness_probe` | 默认免填（Knative `Queue-Proxy` 自带对业务端口的默认 TCP 就绪探测）；进阶用户可按需配 HTTP 路径（如 `/healthz`）或 TCP 探针 | 翻译为 `corev1.Probe`（`HTTPGet` 或 `TCPSocket` + 延迟/周期/阈值参数） |
| **流量与预览** | `repeated TrafficTarget traffic` | 默认免填（自动 `100%` 指向最新就绪版本）；传入时支持按版本分配百分比（总和 `100`）及附加 `tag`（`<= 15` 字符，生成 `https://<tag>---...` 专属预览网址，支持 `0%` 主流量验证） | 一对一映射为 `knativev1.TrafficTarget`（`LatestRevision`、`RevisionName`、`Percent`、`Tag`），零额外状态垫片逻辑 |

### 9.2 OpenFGA 官方最佳实践：如何选择授权模型颗粒度？

查阅 OpenFGA 官方文档（`/best-practices/modeling-design-principles` 与 `/modeling/modular-models`）：
1. **模块拆分原则**：按产品/微服务领域独立维护 `.fga` 模块文件并在 `fga.mod` 聚合（即应新建独立的 `manifests/openfga/cloudrun.fga`，声明 `module cloudrun`）。
2. **资源对象颗粒度的判定金标准**——取决于**“产品是否允许把某一个单独的 CloudRun 服务（而非整个 Project）拆出来独立授权给某个用户/机器账号”**：
   - **颗粒度 A：项目级容器扩展（`extend type project`，Vercel / Railway / Sealos 通用模式）**
     - 当权限跟随 `Project` 成员角色（项目 Viewer 可查看项目下全部服务、版本、事件与日志；项目 Editor/Admin 可部署和管理全部服务）时，官方推荐直接通过 `extend type project` 增加领域动作（如 `can_view_cloudrun: can_view`、`can_manage_cloudrun: can_edit`）。
     - **优势**：自动继承 `resourcemanager.fga` 中已有的 `organization#frozen` 与 `project#deleted` 状态排除保护；`app/cloudrun` **无需在创建/删除服务时向 OpenFGA 双写任何 Tuple**（避免 PG + K8s + OpenFGA 三写一致性问题）。
   - **颗粒度 B：单服务实例级资源（`type cloudrun_service`，GCP Resource-level IAM 模式）**
     - 仅当业务明确需要“张三不是 Project Editor，但单独授予他修改该项目下某一个 `payment-api` 服务的权限”时，才建模独立的 `type cloudrun_service`（通过 `define project: [project]` 向上继承项目角色，同时支持单实例级直接绑定 `editor`/`viewer`）。
     - **代价**：每次 `CreateService` / `DeleteService` 需同步向 OpenFGA 写入/清理 `(project:<pid>, project, cloudrun_service:<sid>)` 父子关系元组及失败补偿。
   - **演进性**：OpenFGA 官方建议 *"Start simple: Begin with relations as roles and evolve as needed"*——若首版无需单容器实例级独立分享授权，采用**颗粒度 A**最简洁可靠；未来若有单服务级 IAM 需求，再在 `cloudrun.fga` 新增 `type cloudrun_service` 并补一次目录表 Tuple 同步脚本即可平滑升级。
