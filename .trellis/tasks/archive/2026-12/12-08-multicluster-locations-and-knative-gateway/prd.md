# 多集群连接池、Locations Mixin 与 Knative 数据面网关底座就绪

## Goal

对标 Google Cloud Platform 多地域架构、Argo CD / Cluster API 多集群凭据管理与 Kubernetes Gateway API 实践，完成 [PCP 业务演进与技术选型路线图](../12-04-cloud-platform-roadmap/prd.md) 阶段二「任务 2.4」的三项公共底座交付，为阶段三 `app/cloudrun` 及后续 `cloudsql`、`compute`、`pke` 提供开箱即用的多地域调度与容器数据面入口：

1. 交付基于 Labeled Cluster Secret 与 `k8s.io/client-go` `SharedInformer` 的 Kubernetes 基础客户端与公共多集群连接池（`infra/k8s`，单集群开发零配置回退 `rest.InClusterConfig()`）、全平台统一的租户项目工作负载 Namespace 按需幂等初始化器，以及后端中立、直接复用 `google.cloud.location` 标准消息的共享只读 `Locations` 处理器（`infra/location` 包）。
2. 在 `deploy/k8s/vendor/` 与 `just/k8s.just` 离线集成最新正式版 `Knative Serving knative-v1.24.1` 与 `net-gateway-api knative-v1.24.1`，直接复用现有 `Envoy Gateway v1.10.0`。
3. 在 `deploy/k8s/` 静态配置 `*.run.<domain>`（本地 `*.run.plateau.localhost`）泛域名证书、基于 Namespace Label Selector 跨命名空间放行的数据面网关入口、集群内 `cluster-local` 网关以及控制面/流式路由/数据面三层超时治理策略，并在本地 Kubernetes 集群完成全链路 E2E 冒烟验收。

## Confirmed Facts

- **路线图既定约束（[`design.md`](../12-04-cloud-platform-roadmap/design.md) §1、§2、§5）**：
  - 不设独立 Location 微服务、不引入 Rancher 等重型多集群管理平台；`Organization` 与 `Project` 为地理无关的全局多租户逻辑实体，`resourcemanager` 保持最小 K8s RBAC（仅同命名空间服务发现权限），不持有集群编排或读取集群凭据 Secret 的权限。
  - 开发环境经 `deploy/k8s/vendor/` 离线安装 `Knative Serving + net-gateway-api`，生产环境交由 `Knative Operator` 托管；`knative.dev/serving` 客户端后续封闭在 `app/cloudrun` 内部，不下沉至根 `infra/`。
  - 阶段五 `PCE (compute)` 虚拟化底座可能在 KubeVirt（K8s）与 Proxmox VE（非 K8s）之间选型，但对外同样需暴露统一的 `Locations` 接口；因此 `Locations` 协议层应保持后端中立，不与 `infra/k8s` 硬耦合。
  - 严禁控制面微服务在运行时动态改写集群 `Gateway` 或 TLS 证书资源。
- **仓库现状与协议硬约束**：
  - 根 `go.mod` 已包含 `k8s.io/api`、`k8s.io/apimachinery`、`k8s.io/client-go` `v0.37.3`；`buf.yaml` 已依赖 `buf.build/googleapis/googleapis`（`google/cloud/location/locations.proto` 对应 Go 包 `google.golang.org/genproto/googleapis/cloud/location`）；`Servora` `protoc-gen-typescript-http` 已原生支持 `google.protobuf.Any`（`wellKnownAny`）与跨模块引用消息生成。
  - 平台 `infra/*` 遵循统一的 `New`（必选）与 `NewOptional`（未配置时安全降级返回 `nil`）构造约定，且仅负责基础设施 SDK 客户端与底层资源操作，不混入上层 Kratos RPC/HTTP 协议处理器（对照 `crud/`、`security/authz/openfga`、`transport/server/kafka` 的分层方式）。
  - 任务 2.3 已在 `protoc-gen-plateau-authz`、`security/authz/openfga` 与 `manifests/openfga/resourcemanager.fga` 落地 `AuthzRule.resource_name` 多段路径裸 ID 提取及 `project#can_view` / `write_blocked` 状态排除。
  - `app/resourcemanager/service/internal/biz/identifier.go` 与 `service/errors.go` 中，`Project.project_id` 默认为 36 字符 UUIDv7，且支持调用方自定义 ID。受 DNS RFC 1123 约束，`.run.<domain>` 前的单层子域标签（`<tag>---<service>-<namespace>`）总长度不得超过 63 字符，且 K8s Namespace 名必须符合 RFC 1123 DNS Label 规范。
  - `just/k8s.just` 与 `deploy/k8s/vendor/` 已固化最新正式版 `cert-manager v1.21.3` 与 `Envoy Gateway v1.10.0`（内含 Gateway API CRD bundle `v1.6.1`，含 `ReferenceGrant v1beta1`）；上游匹配的 `Knative Serving` 与 `knative-extensions/net-gateway-api` 最新正式版均为 `knative-v1.24.1`（见 [`knative-cloudrun.md`](../12-04-cloud-platform-roadmap/research/knative-cloudrun.md)）。
  - Envoy Proxy / Envoy Gateway 未显式声明超时时的底层默认 HTTP 路由总超时为 `15s`；当前 `deploy/k8s/gateway/traffic-policy.yaml` 在 `plateau-gateway` `sectionName: https` 上设置控制面默认 `requestTimeout: 30s`，`deploy/k8s/gateway/httproutes.yaml` 中的现有流式路由 `admin-mcp-route`（`/mcp` Streamable HTTP SSE）及租户数据面路由均需显式将网关层请求总超时置为 `0s` 才能避免被 15s/30s 截断。

## Requirements

### R1 — 极简 `Cluster` 配置、基础客户端与公共多集群连接池（`infra/k8s`）

- **R1.1 极简配置契约与 `New` / `NewOptional` 构造**：
  - 在 `proto/plateau/infra/k8s/v1/config.proto` 定义 `message Cluster`，仅保留真正有运维语义的最小字段集合（宿主机调试用可选 `kubeconfig` 路径、管理集群 Secret 所在 `namespace`、是否在无同名 Secret 时将当前管理集群暴露为默认 `"local"` 工作负载地域的 `local_fallback` 布尔开关），不放置 `qps`、`burst`、全局请求 `timeout` 等无意义或有副作用的配置项。
  - `infra/k8s/client.go` 提供遵循平台惯例的 `New(cfg *k8spb.Cluster, opts ...Option)`（必选）与 `NewOptional(cfg *k8spb.Cluster, opts ...Option)`（`cfg == nil` 时返回 `(nil, nil)` 可选降级），以及基于 `Option` 函数式选项的代码级定制能力。
  - 本地 `local_fallback` 默认开启（固定地域 ID `local`、显示名 `"Local"`，默认对全部云产品开放）；当管理 Namespace 中存在 `location == "local"` 的显式 Cluster Secret 时，以显式 Secret 覆盖回退配置；独立控制面生产集群可通过 `local_fallback: false` 关闭在管理集群上承载租户工作负载。
- **R1.2 Labeled Cluster Secret 平台规范**：连接池（`NewPool` / `NewPoolOptional`）仅按服务端标签选择器 `plateau.dev/secret-type=cluster` Watch 指定管理 Namespace 内的 `Secret`，遵循以下标准契约：
  - `metadata.labels["plateau.dev/location"]`：必填地域标识（合法小写 DNS 风格 ID `[a-z0-9]([-a-z0-9]*[a-z0-9])?`）；
  - `metadata.labels["capability.plateau.dev/<product>"] = "true"`：显式云产品准入白名单（如 `cloudrun`、`cloudsql`），未声明支持某产品的远端集群不得对该产品暴露或调度；
  - `metadata.annotations["plateau.dev/display-name"]`：人类可读地域名称（缺省回退为 `location_id`），可选 `metadata.annotations["plateau.dev/location-labels"]`（JSON 字符串键值映射，透出至 `Location.labels`）；
  - 凭据解析：优先读取 `data.kubeconfig`，回退兼容 Cluster API 默认键 `data.value`（标准 `kubeconfig` YAML，经 `clientcmd.RESTConfigFromKubeConfig` 解析），或当 `metadata.labels["plateau.dev/in-cluster"] == "true"` 时使用当前集群配置。
- **R1.3 故障隔离与热更新**：基于 `client-go` `SharedInformer` 动态感知 Cluster Secret 的增删改并原子更新内存快照；单个 Secret 字段缺失、凭据解析失败或对应地域集群不可达时，仅记录结构化错误日志并跳过/摘除该坏地域，不得阻塞控制面主程序启动或其他健康地域访问；同一 `location_id` 出现多个 Secret 时按名称字典序确定性择优并告警，防止路由随机漂移。

### R2 — 租户项目工作负载 Namespace 平台规范与按需幂等初始化（`infra/k8s`）

- **R2.1 粒度与按需同步调用（非后台 Controller）**：确立 `1 (Project, 地域集群) = 1 K8s Namespace` 的跨云产品共享项目沙箱模型（同项目下的 Cloud Run、Cloud SQL 等工作负载共用同一地域 Namespace），不编写后台 Namespace Controller，而是由各地域化云产品在首次向目标 `(project, location)` 写入资源时同步调用 `EnsureWorkloadNamespace` 完成幂等初始化。
- **R2.2 定长 RFC 1123 命名**：统一采用确定性定长命名 `pcp-<16位无填充小写base32(sha256(project_id)[:10])>`（固定 20 字符），兼容 36 位 UUIDv7 与任意合法 `project_id`，确保单层子域 `<tag>---<service>-<namespace>` 留有 42 字符余量满足 63 字符 DNS 标签上限。
- **R2.3 受控归属元数据与防劫持校验**：幂等创建或补齐目标 Namespace 元数据时强制确保：
  - Labels：`plateau.dev/workload-namespace: "true"`（数据面网关跨 Namespace 放行凭证）、`plateau.dev/managed-by: "plateau"`，以及当 `project_id` 符合 K8s Label 值语法时同步写入 `plateau.dev/project-id: "<project_id>"`；
  - Annotations：`plateau.dev/project-id: "<project_id>"`（权威精确归属记录）。
  - 若集群中已存在同名 Namespace，但缺少 `plateau.dev/project-id` Annotation 或其值与请求 `project_id` 不一致，必须立即返回冲突错误拒绝劫持复用。

### R3 — 后端中立、对齐 `google.cloud.location` 的共享只读 `Locations` 处理器（`infra/location`）

- **R3.1 独立子包与数据源解耦**：为保持仓库根目录精简并与 `infra/k8s` 解耦，在 `infra/location/` 新增后端中立的共享只读处理器包，定义极简只读地域数据源接口 `Provider`（由 `*k8s.Pool` 实现，未来非 K8s 底座亦可实现），保持 `infra/k8s` 零 Kratos / `google.cloud.location` 协议依赖。
- **R3.2 标准消息与项目级路径契约**：`location.Handler` 直接采用 `google.golang.org/genproto/googleapis/cloud/location` 的 `ListLocationsRequest`、`ListLocationsResponse`、`GetLocationRequest` 与 `Location` 签名，强制校验项目级路径：
  - `ListLocations`：`name` 必须匹配 `projects/{project}`，返回该产品白名单准入的全部可用地域（每项 `Location.name` 格式为 `projects/{project}/locations/{location}`，可直接作为下游创建资源的 `parent`），支持按 `location_id` 稳定字典序分页（`page_size` / `page_token`）及基础确定性过滤；
  - `GetLocation`：`name` 必须匹配 `projects/{project}/locations/{location}`，目标地域不存在或未对该产品开放时返回标准 `404 NOT_FOUND`。
- **R3.3 产品专属 `metadata` 扩展点**：支持消费方在构造处理器时注册可选的按地域 `*anypb.Any` 元数据构造函数，供后续 `app/cloudrun`、`app/cloudsql` 等服务通过各自 `proto/plateau/<product>/v1/` 的 `LocationService`（结合 `project#can_view` `AuthzRule.resource_name`）零样板挂载。

### R4 — Knative 离线集成、`*.run.<domain>` 数据面网关与三层超时治理

- **R4.1 控制器离线固化与安装**：在 `just/k8s.just` 与 `deploy/k8s/vendor/` 新增固化 `Knative Serving knative-v1.24.1`（`serving-crds.yaml`、`serving-core.yaml`）与 `net-gateway-api knative-v1.24.1`（`net-gateway-api.yaml`），不覆盖仓库现有 Envoy Gateway 的 Gateway API `v1.6.1` CRD；`just k8s::vendor` 与 `just k8s::bootstrap` 默认包含上述清单安装与就绪等待。
- **R4.2 数据面泛域名证书与常数级「1 外 + 1 内」网关隔离**：
  - 在 `overlays/local`（由本地开发根 CA 签发 `*.run.plateau.localhost`）与 `overlays/prod`（ACME DNS-01 模板 `*.run.example.com`）静态声明数据面泛域名证书 `Secret/plateau-run-wildcard-tls`（并纳入 `Tiltfile` 本地 TLS 保留列表）。
  - 全集群对外仅单 `Gateway/plateau-gateway` 对接唯一上游 LB，新增 `run-https` Listener 仅允许携带 `plateau.dev/workload-namespace: "true"` 标签的工作负载 Namespace 跨命名空间挂载 `HTTPRoute`；外部 `http://*.run.<domain>`（`:80`）统一执行 `301` 跳转至 `https://`，Knative `default-external-scheme` 设为 `https`，默认域名模板采用 `{{.Name}}-{{.Namespace}}.{{.Domain}}` 与 `{{.Tag}}---{{.Name}}`（`run.<domain>`），关闭动态 `external-domain-tls`。
  - 部署集群内 `ClusterIP` `Gateway/plateau-internal-gateway` 对接 Knative `config-gateway.local-gateways`，确保 `networking.knative.dev/visibility: cluster-local` 服务仅在集群内可达且不暴露至公网入口。
- **R4.3 三层网关超时治理**：
  - 控制面常规 API 维持 `plateau-gateway` `https` Listener 的全局 `30s` 默认总超时；
  - 控制面流式子路由为现有 `admin-mcp-route`（`/mcp` SSE）新增路由级 `BackendTrafficPolicy`（`requestTimeout: 0s`、`maxStreamDuration: 0s`、`streamIdleTimeout: 300s`），确立后续容器日志流复用的标准流式豁免范式；
  - 数据面 `*.run.<domain>` 不受控制面 `30s` 策略约束，并在 Knative `config-gateway` 启用 `HTTPRouteRequestTimeout` 将生成的租户 `HTTPRoute` 网关层超时置为 `0s`，交由 Knative Revision `timeoutSeconds` 管控业务请求与流式时长。
- **R4.4 平台规范与目录文档同步**：将多集群 Cluster Secret 契约、租户工作负载 Namespace 规范、`infra/{k8s,location}` 目录归属及网关拓扑约定同步更新至 `AGENTS.md`、`.trellis/spec/`、`deploy/k8s/README.md` 与路线图 `design.md`。

## Acceptance Criteria

- [x] `GOWORK=off go test -race -count=1 ./infra/k8s/... ./infra/location/...` 通过，覆盖：`client.New` / `NewOptional` 与 `NewPool` / `NewPoolOptional` 构造语义、本地 `InClusterConfig` 回退与同名 Secret 覆盖、Labeled Cluster Secret（`kubeconfig` / `value` / `in-cluster`）动态增删改热更新、产品白名单过滤、坏 Secret 故障隔离与同 `location_id` 冲突择优告警、`pcp-<16位base32>` 定长 Namespace 幂等初始化/缺失标签补齐/异主防劫持拒绝，以及 `location.Handler` 的项目级路径校验、产品过滤、`metadata` 注入、分页与 `404` 语义。
- [x] `just gen-check`、`just fmt-proto-check`、`just lint`、`just api-ts-check` 与 `just k8s::validate`（`overlays/local` 与 `overlays/prod` Kustomize 渲染）全部通过且零生成漂移。
- [x] 在本地 Kubernetes 集群完整执行 `just k8s::bootstrap` 与本地清单部署，控制器（`cert-manager`、`envoy-gateway`、`knative-serving`、`net-gateway-api`）及内外网关、泛域名证书全部 `Ready` / `Programmed`。
- [x] 在本地 Kubernetes 集群部署临时冒烟测试完成全链路正反例实测并留存记录（验收后清理全部临时测试 Namespace 与工作负载）：
  1. 带 `plateau.dev/workload-namespace: "true"` 标签的租户 Namespace 内 Knative Service 正常 `Ready`（`HTTPRoute` `Accepted=True`、`ResolvedRefs=True`），主域名与 `0%` 流量 Tag 预览域名均可通过真实 `https://*.run.plateau.localhost` 可信证书访问命中对应 Revision；
  2. 未带 `plateau.dev/workload-namespace: "true"` 标签的普通 Namespace 内 `HTTPRoute` 无法挂载至数据面 `run-https` Listener（反例验证）；
  3. 请求 `http://*.run.plateau.localhost`（`:80`）返回 `301` 跳转至 `https://`；
  4. 标注 `networking.knative.dev/visibility: cluster-local` 的服务可从集群内经内部网关访问，且从外部公网网关访问被拒绝；
  5. 数据面超过 `30s` 的流式/长耗时响应不被网关截断，控制面 `admin-mcp-route` 的流式超时豁免策略已生效（`Accepted=True`）。

## Out of Scope

- 不在本次任务创建 `app/cloudrun` 微服务、不定义业务 `plateau.cloudrun.v1` Proto、不在根 `go.mod` 引入 `knative.dev/serving` Go 依赖（归属阶段三任务 3.1）。
- 不在 `app/resourcemanager` 暴露 `Locations` 接口或为其增加 K8s 集群写权限。
- 不编写任何后台常驻 Namespace Controller，也不在共享 Namespace 初始化器中预置产品特定的 `ResourceQuota`、`LimitRange`、镜像拉取 `Secret` 或运行时 K8s `ServiceAccount`（归属下游各云产品服务）。
- 不在本次任务编写生产多租户 Cilium `NetworkPolicy` 私网 Egress 封禁规则（归属阶段六任务 6.2）。
