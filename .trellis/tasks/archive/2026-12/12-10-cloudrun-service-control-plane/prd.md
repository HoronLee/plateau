# CloudRun 容器服务控制面与实时排障 v1（app/cloudrun）

## Goal

交付交互无关的 Serverless 容器托管产品后端微服务 `app/cloudrun`（阶段三任务 3.1）及其公开 Protobuf 契约 `plateau.cloudrun.v1`，使租户能够通过统一云控制面 API（`/v1/cloudrun`）与 gRPC 在多地域 Kubernetes + Knative Serving 集群中部署无状态容器镜像、托管敏感环境变量与私有镜像拉取凭据、管理百分比流量切分与 Tag 预览网址，并通过关联事件和实时容器日志流（SSE）排查线上故障。

## Background & Confirmed Facts

- **端口与网关拓扑**：
  - `app/cloudrun/service/` 占用本地端口段 `20050–20059`（`20050` HTTP、`20051` gRPC、`20052` 预留）。
  - 控制面 HTTP 入口挂载于 `deploy/k8s/gateway/httproutes.yaml` 的 `console-app-route`、`cloud-api-route`（前缀 `/v1/cloudrun`）及 `cloud-api-docs-route`（前缀 `/docs/cloudrun`），日志 SSE 流式路由复用 `deploy/k8s/gateway/traffic-policy.yaml` 的 `plateau-streaming-traffic-policy` 豁免全局 30s 请求超时。
  - 租户数据面默认域名由 Knative（`deploy/k8s/knative/configmaps.yaml`）与 Envoy Gateway（`deploy/k8s/gateway/gateway.yaml`）自动分配并终止 TLS：主入口为 `https://<service>-<namespace>.run.<domain>`（本地 `*.run.plateau.localhost`），流量预览入口为 `https://<tag>---<service>-<namespace>.run.<domain>`；集群内网可见服务（`cluster-local`）自动挂载至 `ClusterIP` 网关 `plateau-internal-gateway`。
  - `deploy/k8s/overlays/prod/kustomization.yaml` 目前尚未引入 `../../knative` 及生产 `config-domain` 替换 patch，需随 `app/cloudrun` 部署清单补齐。
- **已就绪基础设施组件**：
  - `infra/k8s`：基于 Labeled Cluster Secret（`plateau.dev/secret-type=cluster`、`capability.plateau.dev/cloudrun=true`，本地默认回退 `"local"`）的多集群热加载连接池 `*k8s.Pool`，以及按需幂等创建 20 字符定长受管工作负载 Namespace（`pcp-<16位base32>`，自动携带 `plateau.dev/workload-namespace: "true"` 标签）的 `EnsureWorkloadNamespace`。
  - `infra/location`：共享只读地域处理器 `location.NewHandler(pool, "cloudrun")`，遵循 `plateau.location.v1` 协议。
  - `protoc-gen-plateau-authz` 与 `security/authz/openfga`：已原生支持多段 AIP-122 资源路径变量提取（含 `projects/{project}/locations/-` 通配符场景下安全提取 `{project}`）。

## Requirements

### R1. 公开 API 契约（`proto/plateau/cloudrun/v1/`）与生成产物
- 遵循 AIP-191 单包多 service 规范，在 `proto/plateau/cloudrun/v1/` 定义三组服务接口并生成 Go、TypeScript（`@plateau/api`）、CRUD、AuthN、AuthZ、Audit 与 OpenAPI（`app/cloudrun/service/internal/assets/openapi.yaml`）产物：
  1. **`LocationService`**（`ListLocations`、`GetLocation`）：暴露项目维度下的可用 CloudRun 地域集群（`/v1/cloudrun/{parent=projects/*}/locations` 与 `/v1/cloudrun/{name=projects/*/locations/*}`）。
  2. **`ServiceService`**（`CreateService`、`GetService`、`ListServices`、`UpdateService`、`DeleteService`、`ListServiceEvents`）：管理资源 `projects/{project}/locations/{location}/services/{service}`（`ListServices` 支持具体地域及 `projects/{project}/locations/-` 跨地域汇总查询）；常规部署与切流直接返回带声明式调谐进度（`reconciling`、`generation`、`observed_generation`、`conditions`、`uri`、`latest_ready_revision`、`latest_created_revision`、`traffic_statuses`）的 `Service` 资源，不套叠 LRO 双状态机；`ListServiceEvents` 查询该服务及关联 Revision/Pod 的 K8s 排障事件。
  3. **`RevisionService`**（`ListRevisions`、`GetRevision`、`WatchRevisionLogs`）：对租户只读查询历史不可变版本快照（镜像摘要、实际/期望实例数、就绪条件），并通过服务端流 / HTTP SSE 实时推送容器日志。

### R2. 面向租户的容器配置参数语义与安全护栏
- 彻底屏蔽 KPA 滑动窗口、Panic 阈值、Activator、Queue-Proxy、Pod/Deployment/Namespace 等底层机制，仅暴露带开箱即用默认值与范围校验的业务配置（最小部署仅需传入 `image`）：
  - **命名与 DNS 长度约束**：`service_id` 为合法小写 DNS-1123 标签且长度 `<= 30` 字符，流量 `tag` 为合法小写 DNS-1123 标签且长度 `<= 15` 字符，确保 `<tag>---<service>-<20字符namespace>` 永不突破 RFC 1123 单段 63 字符上限。
  - **镜像与启动入口**：必填 `image`；可选 `command`、`args` 覆盖默认 `ENTRYPOINT` / `CMD`。
  - **网络协议与可见性**：`container_port`（默认 `8080`，范围 `1..65535`）、端口协议枚举（默认 `HTTP1`，可选 `H2C` 开启 gRPC / HTTP2 明文支持）、访问可见性枚举 `IngressTraffic`（默认 `INGRESS_TRAFFIC_ALL` 公网 HTTPS，可选 `INGRESS_TRAFFIC_INTERNAL_ONLY` 仅集群内网访问）。
  - **计算规格**：`cpu`（默认 `"0.5"` 核即 `500m`，兼容核数小数如 `"0.25"`/`"1"`/`"2"` 与毫核 `"500m"` 定量语法，校验范围 `0.1 ~ 4` 核）与 `memory`（默认 `"512Mi"`，校验范围 `128Mi ~ 8Gi`）。
  - **弹性实例与超时**：`min_instance_count`（默认 `0` 空闲自动休眠，范围 `0..20`）、`max_instance_count`（默认 `10`，范围 `1..100` 且必须 `>= min_instance_count`，禁止向底层传递无限扩容 `"0"`）、`max_instance_request_concurrency`（默认 `80`，范围 `1..1000`）、`timeout_seconds`（默认 `300` 秒，范围 `1..600` 秒）。
  - **自定义健康探针（可选）**：支持可选 `startup_probe` 与 `liveness_probe`（HTTP Get 路径或 TCP 探针及延迟/周期/阈值参数；未配置时沿用 Knative 默认端口就绪探测）。
  - **流量切分与预览网址（可选）**：支持可选 `traffic` 列表分配各版本权重（百分比总和严格等于 `100`）与 `tag` 专属预览子域名（支持 `percent: 0` 零主流量验证；未传时默认 `100%` 指向最新就绪版本）。

### R3. 内联敏感环境变量与私有镜像凭据托管
- 支持自定义环境变量列表 `env`（校验拒绝覆盖 `PORT`、`K_SERVICE`、`K_REVISION`、`K_CONFIGURATION` 等 Knative 保留键），每项支持普通明文 `value`、`INPUT_ONLY` 敏感 `secret_value` 或更新时保留既有密钥（`retain_secret`），并在出站响应仅通过 `has_secret` 布尔字段标识。
- 支持可选 `INPUT_ONLY` 私有镜像仓库凭据 `registry_auth`（仓库地址、用户名、密码/Token），出站响应仅暴露 `has_registry_auth` 布尔标识，支持通过 `update_mask` 显式清除已绑定的拉取凭据。
- 后端自动在目标地域集群的租户受管 Namespace（`pcp-xxxx`）中创建、更新并在服务删除时级联清理对应的 K8s `Secret`（`Opaque` 与 `kubernetes.io/dockerconfigjson`），所有读接口与访问日志均绝不泄露敏感明文。

### R4. 存储分工、一致性语义、局部故障降级与日志流聚合
- **PostgreSQL 薄目录索引表**：在 `deploy/k8s/infra/configs/create-databases.sh` 新增独立 `cloudrun` 数据库，通过 Ent 建立 `services` 表（无冗余前缀），仅持久化目录标识与检索字段（`id`、`project_id`、`location_id`、`service_id`、`display_name`、`description`、`etag`、`create_time`、`update_time`），接入平台 `entcrud.List` 提供标准游标分页、过滤与排序。
- **Knative / K8s 实时运行态直读与最新依赖约束**：引入上游官方 `knative.dev/serving` Go 模块（实施时新增引入的所有第三方依赖库必须使用 `@latest` 最新稳定版本，不使用旧版固定号，也不手写或 vendor 简化结构体），基于 `*k8s.Pool` 按需直连目标地域集群读写 `serving.knative.dev/v1` `Service`、只读查询 `Revision` / K8s `Event` 与 `Pods().GetLogs` 流（不维护跨集群 Knative Informer 缓存，不在 PostgreSQL 双写运行态字段）。
- **跨存储一致性与硬删除语义**：`CreateService` 先插入 PG `services` 目录记录再提交远端 K8s 资源，若远端提交失败则立即同步删除刚插入的 PG 目录行防孤儿记录；`DeleteService` 采用**硬删除**——先幂等清理远端集群 Knative `Service` 与关联受管 K8s `Secret`（`NotFound` 视为已清理成功），再删除 PG `services` 行，立即释放同名 `service_id` 供重建。
- **多地域局部故障降级**：`ListServices`（含 `locations/-` 跨地域列表）在某个地域集群临时失联/超时时不整体报错 `503`，照常返回 PG 目录中的服务条目并在 `conditions` 标注集群暂不可达；针对故障地域的单资源读写操作（`Get` / `Create` / `Update` / `Delete`）明确返回 `503 CLUSTER_UNAVAILABLE`。
- **容器实时日志流过滤与扇入保护**：`WatchRevisionLogs` 固定仅采集租户业务容器 `user-container` 的 `stdout/stderr`（屏蔽 `queue-proxy` 日志噪音），支持 `tail_lines`、`since_seconds`、`follow`、`previous` 崩溃前日志及可选 `pod_name` 单实例过滤；未指定 `pod_name` 时自动并发合流最多 **5 个活跃 Pod** 并标注 `pod_name` 与时间戳，缩零态（0 个活跃 Pod）正常闭合空流，客户端断连时通过 `ctx` 级联关闭全部上游流。

### R5. OpenFGA 项目级模块化授权与审计
- 新增 `manifests/openfga/cloudrun.fga`（`module cloudrun`）并注册至 `manifests/openfga/fga.mod`：采用以 `Project` 为最小授权单位的 `extend type project` 模式，定义 `can_view_cloudrun: can_view`（保护地域、服务、版本、事件及实时日志读取，自动排除已软删项目）与 `can_manage_cloudrun: can_edit`（保护服务创建、更新、切流与删除，自动排除已软删项目与已冻结组织），零额外 OpenFGA Tuple 双写；补齐 `manifests/openfga/` 模型测试用例。
- HTTP 端强制校验 `TenantClaims`（`human` + `service_account`），gRPC 端强制校验 `ServiceClaims`（含流式 RPC `WatchRevisionLogs` 的双端鉴权覆盖），所有写操作开启 Kafka 审计事件上报。

### R6. Kubernetes 部署、最小权限 RBAC 与本地开发编排
- 新增 `app/cloudrun/service/` 标准工程结构、服务级 `justfile`、`deploy/k8s/apps/cloudrun-service.yaml`、独立 K8s `ServiceAccount` 与最小权限 RBAC（仅授予 Knative `services` 读写、`revisions`/`routes` 只读、受管 `namespaces`/`secrets` 读写、`pods`/`pods/log`/`events` 只读及管理命名空间 Cluster Secret 只读，严禁授予 `pods/exec`、Gateway 或 TLS 证书修改权限）。
- 更新 `deploy/k8s/gateway/{httproutes,traffic-policy}.yaml`、`deploy/k8s/overlays/{local,prod}/kustomization.yaml`（含补齐 `prod` 的 `../../knative` 与生产域名 patch）、`deploy/k8s/overlays/local/secrets.yaml`、`just/services.just` 与 `Tiltfile`。

## Out of Scope

- Plateau Cloud Console（`app/console/web`）的 CloudRun 图形界面交互（归属阶段三 3.2）。
- 一次性批处理容器任务（`batch/v1 Job`）与自定义域名绑定（`DomainMapping`，归属阶段三 3.2）。
- 独立的平台级 Secret Manager 微服务、数据面租户容器 IAM 调用鉴权（`run.routes.invoke`）以及商业计费结算模块。
- Admin 后台（`app/admin`）图形化集群/可用区管理面板。

## Acceptance Criteria

- [x] `just gen`、`just gen-check`、`just lint-proto`、`just fmt-proto-check`、`just api-ts-check` 全部零漂移通过，`app/cloudrun/service/internal/assets/openapi.yaml` 正常生成。
- [x] `just openfga-model-validate` 与 `just openfga-model-test` 通过，验证项目 `viewer`/`editor`/`admin` 权限映射以及项目软删、组织冻结对 `can_view_cloudrun` / `can_manage_cloudrun` 的自动拦截。
- [x] 仅传入 `image` 即可完成 `CreateService`，默认参数（端口 `8080`、`"0.5"` CPU、`"512Mi"` 内存、`0..10` 实例弹性、公网可见、100% 最新版本流量）自动补齐并准确翻译为目标地域 `pcp-xxxx` Namespace 下的 Knative `Service`；远端 K8s 创建失败时 PG `services` 目录行自动回滚清理；非法保留环境变量（如 `PORT`）、超限规格、百分比和不为 100 或超长 `service_id`/`tag` 均返回明确 `400` 校验错误。
- [x] `secret_value` 敏感环境变量与 `registry_auth` 私有仓库凭据自动写入同 Namespace 受管 K8s `Secret` 并在 Knative 模板中引用；任何读响应与访问日志均不泄露敏感明文；`DeleteService` 硬删除幂等清理 Knative `Service`、受管 K8s `Secret` 及 PostgreSQL `services` 记录，支持立即以相同 `service_id` 重建。
- [x] `ListServices` 支持单地域与 `locations/-` 跨地域游标分页、过滤与排序，且在单地域集群失联时优雅降级返回目录项与不可达 `Condition`（单资源读写返回 `503 CLUSTER_UNAVAILABLE`）；`GetService`、`ListRevisions`、`GetRevision`、`ListServiceEvents` 与 `WatchRevisionLogs`（仅 `user-container`、最多 5 个活跃 Pod 合流、客户端断连即刻释放上游流，HTTP SSE 与 gRPC 流均受鉴权保护）行为符合预期。
- [x] `just k8s::validate`（`local` 与 `prod` overlays）、`CGO_ENABLED=0` 构建、`just test` 与 `just lint` 全量通过。
