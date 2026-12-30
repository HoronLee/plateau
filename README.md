<p align="center">
  <img src="./docs/assets/logo.png" alt="Plateau" width="350" />
</p>

<h1 align="center">Plateau</h1>

<p align="center">
  企业级 DevOps 平台
</p>

<p align="center">
  <a href="https://github.com/HoronLee/plateau/actions/workflows/ci.yml"><img src="https://github.com/HoronLee/plateau/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.3%2B-00ADD8?logo=go&logoColor=white" alt="Go 1.27.3+" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/HoronLee/plateau" alt="License" /></a>
  <a href="https://github.com/Servora-Kit/servora"><img src="https://img.shields.io/badge/Built%20with-Servora-2F6FEB" alt="Built with Servora" /></a>
</p>

Plateau 正在开发中，大部分功能尚未实现。现有底层架构展示了 [Servora](https://github.com/Servora-Kit/servora) 框架的生产级最佳实践。

---

<details>
<summary>Servora 工程实践、系统架构与服务端口</summary>

## Servora 工程实践

### 1. 契约优先与全链路代码生成

所有公开接口统一维护在单一具名 BSR 模块 [`proto/`](./proto)（`buf.build/plateau/plateau`，遵循 AIP-191 单包多服务规范），结合 `go.mod` `tool` 统一纳管的 Servora 代码生成插件（`authn`、`authz`、`audit`、`crud`、`conf`、`errors`、`redact`），在 `.proto` 中一次性声明接口认证、多段资源路径授权、异步审计与 AIP CRUD：

```proto
service ServiceService {
  option (servora.security.authn.v1.service_default) = {mode: AUTHN_MODE_REQUIRED};
  option (servora.security.audit.v1.service_default) = {
    mode: AUDIT_MODE_ENABLED
    category: AUDIT_CATEGORY_RESOURCE
  };

  rpc UpdateService(UpdateServiceRequest) returns (Service) {
    option (google.api.http) = {
      patch: "/v1/cloudrun/{service.name=projects/*/locations/*/services/*}"
      body: "service"
    };
    option (servora.security.authz.v1.rule) = {
      mode: AUTHZ_MODE_REQUIRED
      action: "can_manage_cloudrun"
      resource_type: "project"
      resource_name: {
        field: "service.name"
        pattern: "projects/{project}/locations/{location}/services/{service}"
        variable: "project"
      }
    };
  }
}
```

- **前后端契约同构**：通过 [`buf.go.gen.yaml`](./buf.go.gen.yaml)、[`buf.typescript.gen.yaml`](./buf.typescript.gen.yaml) 与 [`buf.openapi.gen.yaml`](./buf.openapi.gen.yaml) 一键产出 Go 服务端桩、TypeScript 客户端 `@plateau/api`、资源名解析器与更新掩码字典、领域错误枚举及 Scalar OpenAPI 文档；配合 `@servora/proto-utils`（HTTP / SSE / WebSocket 与 `buildUpdatePatch` 差量更新）及 [`@horonlee/plateau-utils`](./web/packages/plateau-utils) 统一支撑 React、Vue、Next.js 与 Nuxt 前端。
- **服务私有配置隔离**：各服务运行时配置独立定义于自身 `internal/conf/`，经 [`buf.conf.gen.yaml`](./buf.conf.gen.yaml) 生成配置加载、默认值填充、参数校验与敏感字段脱敏代码，不污染公开契约。

### 2. 网关统一认证、三类主体身份隔离与状态排除授权

- **Envoy Gateway 常数级安全策略与流式豁免**：北向流量统一经 CNCF Envoy Gateway（Kubernetes Gateway API）接入——管理台与云工作台通过 `SecurityPolicy.oidc` 在网关层托管登录跳转、Cookie 加密、RFC 8707 `resources` 受众令牌自动注入与 `/oauth2/logout` 登出；全平台公开云 API 共享单条 `cloud-api-jwt-policy`；全局 `BackendTrafficPolicy` 统一管理超时、限流与本地 `401` / `429` 标准 JSON 错误覆写，并通过具名路由规则对实时日志流（SSE）精确豁免请求总超时。
- **三类主体身份隔离**：[`security/`](./security) 严格隔离自然人（`human`）、租户项目级服务账号（`service_account`）与平台内部微服务身份（`service`），防止人机凭据混用或内部服务越权访问租户公开接口。
- **零跨服务查询的 OpenFGA 状态排除**：[`manifests/openfga/`](./manifests/openfga) 通过 `but not` 差集关系在授权模型层直接编码组织冻结（`frozen`）与项目删除（`deleted`）状态，云产品通过 `extend type project` 模块化派生权限，一次鉴权即可阻断冻结组织或已删项目的非法变更（支持 `just openfga-model-test` 离线模型单测）。

### 3. 多集群连接池、应用日志查询、异步任务与审计

- **多集群与租户空间**：[`infra/k8s/`](./infra/k8s) 通过带标签的 Cluster Secret 热加载多地域连接，提供 `ClusterUID`、`ClientCache[T]` 和按需创建的受管命名空间。[`internal/ns/`](./internal/ns) 将 DevOps 的项目管理（`pdo-*`）、构建（`pdoi-*`）、部署环境（`pdod-*-<环境ID>`）与 CloudRun（`pcr-*`）分开。创建项目、只读查询或仅配置部署仓库不会初始化 CI。[`infra/location/`](./infra/location) 提供 `plateau.location.v1` 共享只读地域处理器。
- **节点 OTel 日志采集与进程内只读查询**：工作负载集群经 [`deploy/k8s/otel/`](./deploy/k8s/otel) 部署单管道 OTel Collector DaemonSet，采集 `pcr-*` 用户容器标准输出并由 `k8sattributes` 注入不可变工作负载 UID 写入 ClickHouse `otel_logs`（按表 TTL 自然过期）；[`infra/logging/`](./infra/logging) 提供与具体云产品解耦的进程内只读历史分页与实时追踪查询器。
- **两层异步队列与长耗时操作（LRO）**：第一层 [`infra/asynq/`](./infra/asynq) 与 [`transport/server/asynq/`](./transport/server/asynq) 复用现有 Redis 构建通用分布式任务与 Cron 调度；第二层 [`infra/lro/`](./infra/lro) 基于业务 PostgreSQL `OperationMixin` 台账、15 秒兜底自愈补投与 Redis Pub/Sub 提供 `Get / List / Cancel / Watch`（SSE 实时流）长任务状态管理。
- **AIP 标准 CRUD 与异步问责审计**：统一消费 `servora/crud` 实现资源名解析、过滤排序、加密游标分页、`FieldMask` 局部更新与 `ETag` 乐观锁（详见 [`docs/crud.md`](./docs/crud.md)）；变更与认证事件封装为带 W3C Trace 的 CloudEvents 经 NATS JetStream 异步投递至 `audit.service` 批写入 ClickHouse。

### 4. 实验期 MCP 服务端支持

- [`cmd/protoc-gen-plateau-mcp/`](./cmd/protoc-gen-plateau-mcp) 编译期剔除 `OUTPUT_ONLY` 字段、推导创建与局部更新必填规则，生成 Draft 2020-12 工具输入 JSON Schema。
- [`transport/server/mcp/`](./transport/server/mcp) 基于官方 `modelcontextprotocol/go-sdk` 暴露无状态 Streamable HTTP `/mcp` 与 RFC 9728 受保护资源元数据，联动 OAuth 2.1、`tools/list` 权限过滤及 `tools/call` 审计（详见 [`docs/mcp.md`](./docs/mcp.md)）。

### 5. Kubernetes-Native 全栈开发与交付体系

- **本地与生产同构的 Kustomize 分层**：[`deploy/k8s/`](./deploy/k8s) 离线固化 `cert-manager`、`Envoy Gateway`、Knative / Tekton（含 Pipelines-as-Code）/ Argo CD 三套 Operator 以及 Forgejo、Zot 官方 Chart 清单（`vendor/`），分层组织持久控制面（`operators/`）、本地开发中间件（`infra/`）、工作负载节点 OTel 采集（`otel/`）、微服务与前端（`apps/`）、自研控制器（`controller/`）、DevOps 基础组件（`devops/`）、网关与通配证书策略（`gateway/`）及 `local` / `prod` 环境覆盖（`overlays/`）。
- **以 `Application` 为中心的 DevOps 交付底座**：[`controller/`](./controller) 在单一根 `go.mod` 下通过 Kubebuilder 维护 `devops.plateau.dev/v1alpha1` `Application` CRD，串联 Forgejo 代码托管、Tekton Pipelines-as-Code + Rootless Daemonless BuildKit 构建、Zot OCI 镜像与构建缓存仓库、Tekton Results（PostgreSQL + RustFS S3）历史日志归档与 `TektonPruner` 清理，以及 Argo CD → Knative Serving / Deployment 的 GitOps 持续交付；Forgejo、Zot 与 Argo CD 均通过声明式配置统一接入 Plateau Identity OIDC（PKCE S256）单点登录。
- **秒级增量热更新与静态门禁**：[`Tiltfile`](./Tiltfile) 通过宿主机增量交叉编译加容器内二进制同步，使 Go 微服务与控制器修改在约 1.5 秒内于集群生效；通过 `prek` Git 钩子与 CI 强制执行 `CGO_ENABLED=0` 静态构建、生成产物零漂移（`just gen-check`）与前后端静态检查。

## 系统架构与服务端口

### 系统拓扑

```mermaid
flowchart TB
  subgraph Edge["边缘与数据面网关层 (Envoy Gateway · Gateway API)"]
    envoy["Envoy Gateway (:443 HTTPS · 控制面 OIDC / JWT · 租户数据面 *.run)"]
  end

  subgraph Web["交互前端层"]
    identityWeb["Plateau Account Center (Next.js 16 · :20002)"]
    consoleWeb["Plateau Cloud Console (React 19 + TanStack · :20042)"]
    adminWeb["Platform Admin Web (Vue Vben · :20022)"]
  end

  subgraph Services["控制面微服务与自研控制器 (Servora K8s Discovery · 单根 go.mod)"]
    identity["identity.service (:20000 / :20001)"]
    rm["resourcemanager.service (:20030 / :20031)"]
    cloudrun["cloudrun.service (:20050 / :20051)"]
    admin["admin.service (:20020 · Stateless)"]
    audit["audit.service (:20010 / :20011)"]
    ctrl["plateau-controller-manager (Application CRD)"]
  end

  subgraph DevOps["DevOps 研发与持续交付平面 (Identity OIDC SSO)"]
    forgejo["Forgejo 代码托管 (git.plateau.localhost)"]
    pac["Tekton PaC + Pipelines + Pruner"]
    buildkit["Rootless BuildKit (内置 buildkit-oci Task)"]
    results["Tekton Results (构建历史与日志 API)"]
    zot["Zot OCI 制品与构建缓存仓 (registry.plateau.localhost)"]
    argocd["Argo CD GitOps (argocd.plateau.localhost)"]
  end

  subgraph Workloads["CloudRun 工作负载平面 (多地域 K8s · pcr-* Namespace)"]
    knative["Knative Serving / Deployment 实例 (自动扩缩容 / 缩容至 0)"]
    otel["OTel Collector DaemonSet (deploy/k8s/otel · k8sattributes)"]
  end

  subgraph Infra["共享数据与事件底座"]
    pg[("PostgreSQL 18")]
    redis[("Redis 8.12 · Cache / Asynq")]
    fga["OpenFGA (ReBAC)"]
    nats["NATS JetStream (CloudEvents)"]
    ch[("ClickHouse")]
    s3[("RustFS S3 (对象存储 / CI 日志归档)")]
  end

  envoy -->|"id.plateau.localhost"| identity
  envoy -->|"id.plateau.localhost 页面"| identityWeb
  envoy -->|"console.plateau.localhost 页面"| consoleWeb
  envoy -->|"console.plateau.localhost 同源 /v1/* + SSE"| rm
  envoy -->|"console.plateau.localhost 同源 /v1/cloudrun + SSE"| cloudrun
  envoy -->|"api.plateau.localhost 统一云控制面 JWT"| rm
  envoy -->|"api.plateau.localhost 统一云控制面 JWT"| cloudrun
  envoy -->|"git.plateau.localhost"| forgejo
  envoy -->|"registry.plateau.localhost"| zot
  envoy -->|"argocd.plateau.localhost"| argocd
  envoy -->|"*.run.plateau.localhost 租户容器流量"| knative
  envoy -->|"admin.plateau.localhost OIDC / 独立 /mcp"| admin
  envoy -->|"admin.plateau.localhost 页面"| adminWeb

  forgejo -->|"OIDC"| identity
  zot -->|"OIDC PKCE"| identity
  argocd -->|"OIDC PKCE"| identity
  forgejo -->|"Webhook · .tekton/"| pac
  pac --> buildkit
  buildkit -->|"OCI Digest + buildcache"| zot
  pac -.->|"Run 记录与 Step 日志"| results
  results --> pg
  results --> s3
  argocd -->|"AppProject 同步不可变 Digest"| knative
  knative -->|"拉取业务镜像"| zot

  admin -->|"gRPC · Service JWT"| identity
  admin -->|"gRPC · Service JWT"| audit
  admin -->|"gRPC · Service JWT"| rm
  rm -->|"gRPC · Service JWT"| identity
  cloudrun -->|"client-go + Knative Typed Client"| knative
  knative -.->|"stdout / stderr"| otel

  identity --> pg
  identity --> redis
  identity --> fga
  identity --> nats
  rm --> pg
  rm --> fga
  rm --> nats
  cloudrun --> pg
  cloudrun --> fga
  cloudrun --> nats
  cloudrun -->|"infra/logging 只读查询"| ch
  otel -->|"otel_logs"| ch
  admin --> fga
  admin --> nats
  nats -->|"批消费"| audit
  audit --> ch
  audit --> fga
```

### 已交付服务与端口规划

本地监听端口统一落在 `20000–20999` 区间，每个应用固定分配 10 个端口（`+0` HTTP、`+1` gRPC、`+2` Web，`+3～+9` 预留）：平台核心服务从 `20000` 起由低到高顺排，外围示范应用从 `20990` 起由高到低倒排。

| 分层 | 应用 | 核心职责 | HTTP | gRPC | Web | 专题文档 |
| --- | --- | --- | --- | --- | --- | --- |
| **公共治理底座** | **Identity（Plateau Account Center）** | 统一自然人注册登录、外部 IdP 联邦、会话管理、CAP 防护、OIDC / OAuth 2.1 Provider、服务与租户机器身份令牌签发 | `20000` | `20001` | `20002` | [`docs/identity.md`](./docs/identity.md) · [`app/identity/web/README.md`](./app/identity/web/README.md) |
| **公共治理底座** | **Audit** | 全平台 CloudEvents 审计事件批消费入库（ClickHouse）与调用链关联检索服务 | `20010`（运维） | `20011` | `20012`（预留） | — |
| **公共治理底座** | **Admin** | 纯无状态平台运营管理面（全局用户、OAuth 客户端、外部身份源、租户巡检与冻结治理、审计查询与 `/mcp` 工具端点） | `20020` | `20021`（预留） | `20022` | — |
| **云平台控制面** | **ResourceManager** | 多租户顶层资源目录（个人空间与团队 `Organization`、`Project` 生命周期、组织与项目 IAM 授权、项目级 `ServiceAccount` 与多密钥轮换） | `20030` | `20031` | `20032`（预留） | — |
| **云平台控制面** | **Console（Plateau Cloud Console）** | 面向租户的统一云工作台（声明式可插拔模块宿主、Catppuccin Latte/Mocha 双主题设计系统、网关同源 OIDC 登录、组织/项目切换、IAM 与各云产品控制台） | `20040`（预留） | `20041`（预留） | `20042` | [`app/console/web/DESIGN.md`](./app/console/web/DESIGN.md) |
| **云基础设施底座** | **CloudRun（PCR）** | 多地域无服务器容器控制面（Knative Serving 实时投影、受管 K8s `Secret` 敏感变量与私有仓凭据托管、不可变 `Revision` 百分比切流与 Tag 预览、无状态部署故障诊断、中文事件摘要与 OTel/ClickHouse 应用日志双视图终端） | `20050` | `20051` | `20052`（预留） | — |
| **外围接入示范** | **Blog** | 独立业务站点示范应用（暂停功能维护，Kustomize 部署保留用于展示，`just dev` 默认跳过） | `20990` | `20991` | `20992` | 暂停维护 |

</details>

---

## 快速开始

### 前置环境

- **Go 1.27.3+**（以 [`go.mod`](./go.mod) 为准）
- **Docker 与本地 Kubernetes 集群**（推荐 macOS **OrbStack** Kubernetes，或关闭内置 Traefik 的本地 **k3s** `--disable=traefik`）
- **[mise](https://mise.jdx.dev/)**（建议启用 [`mise activate`](https://mise.jdx.dev/getting-started.html#activate-mise)；自动安装 [`mise.toml`](./mise.toml) 锁定的 `just`、`kubectl`、`helm`、`kubebuilder`、`controller-gen`、`setup-envtest`、`tilt`、`buf`、`fga`、`node`、`pnpm`、`golangci-lint`、`prek` 等工具）

### 1. 初始化工具链与依赖

```bash
git clone https://github.com/HoronLee/plateau.git
cd plateau

mise install
just init
```

### 2. 安装集群控制器并启动全栈开发环境

```bash
# 1. 新集群首次执行：从本地 deploy/k8s/vendor/ 与 operators/ 离线幂等安装 cert-manager、Envoy Gateway 及 Knative / Tekton / Argo CD 持久控制面
just k8s::bootstrap

# 2. 启动 Tilt 全栈开发环境（默认跳过暂停维护的 blog 与 meilisearch，传 -- --blog 可按需开启）
just dev
```

首次启动待集群内 `cert-manager` 签发完本地开发根 CA 后，在另一终端执行以下命令将其导入系统信任库，消除浏览器 HTTPS 证书提示：

```bash
just k8s::trust-ca
```

> 本地默认初始管理员由 `deploy/k8s/overlays/local/secrets.yaml` 声明式注入（账号 `admin@plateau.local`，初始密码 `Plateau@2026`，首次登录须按提示修改密码，不在日志输出明文密码）。停止开发负载（保留持久化数据与本地根 CA）可执行 `just dev-down`；停止并清空持久化数据（保留本地根 CA）可执行 `just dev-reset`；彻底删除整个 `plateau` Namespace 可执行 `just k8s::delete`。若需连接远端开发集群，可在仓库根目录创建未跟踪的 `tilt_config.json`（如 `{"allowed_context": "my-dev-cluster"}`），`Tiltfile` 会自动识别节点架构完成交叉编译。

### 本地访问入口

本地全栈默认经 Envoy Gateway（`:443` HTTPS，`:80` 自动 301 跳转）暴露 RFC 6761 `*.plateau.localhost` 回环域名（主流系统与浏览器原生解析至本地回环地址，无需修改 `/etc/hosts`；若开启系统代理，请将 `*.localhost` 加入 `NO_PROXY`）：

| 入口 | 默认地址 | 说明 |
| --- | --- | --- |
| **Plateau Account Center** | `https://id.plateau.localhost` | 统一登录、个人账号安全设置与 OIDC Provider 入口 |
| **Plateau Cloud Console** | `https://console.plateau.localhost` | 租户云平台工作台（网关托管 OIDC 登录，同源转发 `/v1/resourcemanager`、`/v1/cloudrun` 与 `/userinfo`） |
| **PCP Cloud API** | `https://api.plateau.localhost` | 统一公开云控制面 API（网关边缘 JWT 验签，支持自然人令牌与项目 `ServiceAccount` 凭据调用） |
| **CloudRun 数据面** | `https://*.run.plateau.localhost` | `<服务ID>-<10位短码>` 为主入口，`<标签>--<服务ID>-<10位短码>` 为预览入口；短码按项目和地域生成，服务 ID 和标签不能包含 `--` |
| **Forgejo 代码托管** | `https://git.plateau.localhost` | 默认内建 Git 仓库（接入 Plateau Identity OIDC 自动建号与登录，CI 状态点直跳本地 Tekton Dashboard） |
| **Zot OCI 镜像仓库** | `https://registry.plateau.localhost` | 业务 OCI 制品与 BuildKit 构建缓存仓库（接入 Plateau Identity OIDC PKCE 登录与登出） |
| **Argo CD** | `https://argocd.plateau.localhost` | Kubernetes GitOps 持续交付控制台（接入 Plateau Identity OIDC PKCE 登录） |
| **Platform Admin** | `https://admin.plateau.localhost` | 平台运维管理后台（网关托管 OIDC 登录，`/mcp` 独立路由） |
| **Plateau Blog** | `https://blog.plateau.localhost` | 外围示范站点博客前台与创作工作台（Kustomize 部署默认包含；`just dev` 需传 `-- --blog` 开启） |
| **OpenAPI 文档** | `https://id.plateau.localhost/docs/` · `https://admin.plateau.localhost/docs/` · `https://api.plateau.localhost/docs/resourcemanager/` · `https://api.plateau.localhost/docs/cloudrun/` | 各服务在线 Scalar 接口文档 |
| **Tilt Web UI** | `http://localhost:10350` | 全栈构建进度、服务拓扑与实时日志面板 |
| **Tekton Dashboard** | `http://localhost:19097` | 本地开发排障专用只读 CI 流水线面板（仅 Tilt 本地端口转发，不暴露公开网关路由） |
| **Mailpit** | `http://localhost:8025` | 本地开发邮件捕获箱（查收注册验证与找回密码邮件） |
| **OpenObserve** | `http://localhost:5080` | 本地平台内部运维 Traces / Logs / Metrics 面板（默认 `root@plateau.local` / `Plateau@2026`） |
| **RustFS Console** | `http://localhost:9001` | 内部共享 S3 兼容对象存储与 Tekton Results 构建日志归档管理台（网关域名 `https://s3.plateau.localhost`） |
| **OpenFGA Playground** | `https://play.fga.dev/sandbox/?fga_api_host=127.0.0.1:18080&fga_api_scheme=http` | 关系授权模型可视化调试（Tilt 自动转发 `:18080`） |

---

## 对外发布产物与仓库结构

外部或独立仓库的微服务可按版本引用以下官方发布产物接入同一工程规范：

| 产物 | 坐标 | 发布触发 | 核心内容 |
| --- | --- | --- | --- |
| **Go 平台公共模块** | `github.com/HoronLee/plateau` | Git tag `v*`（`release.yml`） | `cmd/protoc-gen-plateau-mcp`、`security`（云平台 `Actor` 安全运行时）、`infra/{asynq,k8s,location,logging,lro}`、`transport/{client/grpc,server/asynq,server/mcp}` 与 `api/gen/go/**`（支持 `CGO_ENABLED=0`） |
| **BSR Proto 模块** | `buf.build/plateau/plateau` | `main` 推送与 `v*` tag | `proto/plateau/{security,infra,location,lro,identity,admin,audit,blog,resourcemanager,cloudrun,devops}/**` 公开契约 |
| **前端平台工具包** | `@horonlee/plateau-utils` | Git tag `plateau-utils/v*` | 长耗时操作（`./lro`）SSE 进度监听与 LRO 错误原因守卫（通用 HTTP/SSE/WebSocket 客户端与 AIP CRUD 由 `@servora/proto-utils` 提供） |

### 目录结构

```text
plateau/
├── proto/                      # 单一具名 BSR 公开源 Proto（buf.build/plateau/plateau）
├── api/                        # 公开契约生成产物（api/gen/{go,ts}，前端包 @plateau/api）
├── cmd/                        # 实验期 MCP 代码生成插件（protoc-gen-plateau-mcp，复用 servora/codegen）
├── security/                   # 云平台 Actor 安全运行时（actor、identity、authn、authz/openfga、audit、oidc、cap）
├── internal/                   # 平台内部共享包（internal/ns/ 租户命名空间规则声明）
├── infra/                      # 云平台与孵化期基础设施（多集群 k8s、location 地域处理器、logging 只读日志查询、asynq 队列、lro 长耗时操作）
├── transport/                  # 传输层扩展（服务间 OIDC gRPC 拨号器、Asynq 消费/Cron 服务端、Streamable HTTP MCP）
├── web/packages/plateau-utils/ # 平台前端工具包（@horonlee/plateau-utils：./lro 与 LRO 错误原因）
├── controller/                 # 平台自研 Kubernetes 控制器（devops.plateau.dev/v1alpha1 RepoConn / Env / Application CRD 与 Manager，共用根 go.mod）
├── app/                        # 平台核心微服务、云控制台与示范业务应用
│   ├── identity/               # 统一身份与账号中心（Go service + Next.js web）
│   ├── audit/                  # 全平台问责审计服务（Go service）
│   ├── admin/                  # 纯无状态平台运维控制面（Go service + Vue Vben web）
│   ├── resourcemanager/        # 多租户组织、项目、IAM 与服务账号控制面（Go service）
│   ├── console/                # 租户统一云工作台（React 19 + TanStack Router/Query + shadcn/ui + wterm web）
│   ├── cloudrun/               # 无服务器容器云产品控制面（Go service · Knative Serving 多集群编排）
│   ├── devops/                 # 云原生 CI/CD 与制品控制面（Go service · Tekton + Argo CD + Zot）
│   └── blog/                   # 外围示范博客应用（Go service + Nuxt web，暂停维护）
├── manifests/                  # OpenFGA 授权模型、元组与通用校验脚本
├── deploy/                     # 框架级多阶段 Dockerfile（docker/）与 Kustomize 清单（k8s/{vendor,operators,infra,otel,apps,controller,devops,gateway,overlays}）
├── just/                       # 共享 Just 构建、K8s、控制器与服务/前端任务编排
├── Tiltfile                    # Kubernetes 全栈开发编排与 Go 秒级热更新入口
└── docs/                       # 平台专项架构与开发文档
```

---

## 常用命令与文档导航

### 常用命令

| 命令 | 说明 |
| --- | --- |
| `just init` | 安装 mise 工具链、Git 钩子与全部工作区前后端依赖 |
| `just controller::version` / `just controller::create-api` | 查看控制器工具版本 / 在 `controller/` 原地通过 Kubebuilder 新增 API 类型与 `envtest` 测试并同步外部清单 |
| `just controller::generate` / `just controller::manifests` / `just controller::test` | 根据 `controller/` 中的 Go 类型生成 DeepCopy / 生成 `deploy/k8s/controller/` CRD 与 RBAC / 通过 `setup-envtest` 运行控制器测试 |
| `just k8s::bootstrap` / `just k8s::vendor` | 离线幂等安装 `cert-manager`、`Envoy Gateway` 及 Knative / Tekton / Argo CD 三套持久控制面 / 拉取更新上游控制器与官方 Chart 清单 |
| `just k8s::trust-ca` / `just k8s::validate` | 导入本地集群开发根 CA / 渲染校验 `operators/overlays/{local,prod}` 与 `overlays/{local,prod}` Kustomize 清单 |
| `just dev` / `just dev-down` / `just dev-reset` | 启动交互式 Tilt 全栈开发环境（默认跳过 `blog` 与 `meilisearch`，支持 `just dev -- --blog`）/ 停止负载并保留持久化数据与根 CA / 停止负载并清空持久化 PVC 数据（保留根 CA） |
| `just web::<name>::dev` | 单独启动指定前端本地热重载（`identity` / `admin` / `console` / `blog`） |
| `just gen` / `just conf` / `just gen-check` | 生成公开 Proto / 服务私有配置 / Ent / Wire / OpenAPI 产物并校验零漂移 |
| `just test` / `just lint` | 运行全仓 Go 竞态测试（`-race -count=1`）/ 执行 TS、Proto 与 Go 静态检查 |
| `just openfga-model-test` / `just openfga-model-apply` | 运行 OpenFGA 授权模型单元测试 / 推送模型至运行实例 |
| `just web::lint` / `just web::test` / `just web::build` | 统一执行全部前端静态检查、单元测试与生产构建 |

### 文档导航

- Kubernetes 与 Envoy Gateway 部署编排说明：[`deploy/k8s/README.md`](./deploy/k8s/README.md)
- 云控制台视觉与组件设计系统（Catppuccin Cloud Console）：[`app/console/web/DESIGN.md`](./app/console/web/DESIGN.md)
- 声明式 MCP 平台工具包与 `protoc-gen-plateau-mcp`：[`docs/mcp.md`](./docs/mcp.md)
- AIP 标准 CRUD 生态与 `protoc-gen-servora-crud`：[`docs/crud.md`](./docs/crud.md)
- Identity（Plateau Account Center）认证、授权、外部 IdP 与服务调用：[`docs/identity.md`](./docs/identity.md)
- Identity Web 本地开发与同源转发说明：[`app/identity/web/README.md`](./app/identity/web/README.md)

## 鸣谢

- 感谢 [Servora](https://github.com/Servora-Kit/servora) 与 [go-kratos](https://github.com/go-kratos/kratos) 提供核心微服务框架与传输能力支撑。
- 感谢 [Envoy Gateway](https://gateway.envoyproxy.io/)、[Knative](https://knative.dev/)、[Tekton](https://tekton.dev/)、[BuildKit](https://github.com/moby/buildkit)、[Argo CD](https://argo-cd.readthedocs.io/)、[Forgejo](https://forgejo.org/)、[Zot](https://zotregistry.dev/)、[Kubebuilder](https://book.kubebuilder.io/)、[cert-manager](https://cert-manager.io/)、[OpenFGA](https://openfga.dev/)、[Asynq](https://github.com/hibiken/asynq)、[Model Context Protocol Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[TanStack](https://tanstack.com/)、[shadcn/ui](https://ui.shadcn.com/)、[wterm](https://wterm.dev/)、[Vue Vben Admin](https://github.com/vbenjs/vue-vben-admin)、[Next.js](https://nextjs.org/)、[ClickHouse](https://clickhouse.com/) 与开源社区的支持。

## 许可证

Apache License 2.0，详见 [`LICENSE`](./LICENSE)。
