<p align="center">
  <img src="./docs/assets/logo.png" alt="Plateau" width="350" />
</p>

<h1 align="center">Plateau</h1>

<p align="center">
  基于 Servora 构建的云原生微服务参考脚手架与多租户云计算平台底座
</p>

<p align="center">
  <a href="https://github.com/HoronLee/plateau/actions/workflows/ci.yml"><img src="https://github.com/HoronLee/plateau/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.3%2B-00ADD8?logo=go&logoColor=white" alt="Go 1.27.3+" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/HoronLee/plateau" alt="License" /></a>
  <a href="https://github.com/Servora-Kit/servora"><img src="https://img.shields.io/badge/Built%20with-Servora-2F6FEB" alt="Built with Servora" /></a>
</p>

> 本项目是 [Servora](https://github.com/Servora-Kit/servora) 框架的生产级最佳实践与官方参考架构。

**Plateau** 同时承担两重角色：

1. **与具体业务解耦的企业级微服务开发脚手架**：沉淀了一整套基于 Servora 的通用全栈工程能力——契约优先代码生成（Buf v2 + Google AIP + 五款自研 `protoc` 插件）、网关边缘认证卸载、三主体正交 JWT 与 OpenFGA 细粒度关系授权、全链路异步问责审计、声明式 MCP 服务端工具包、前后端同构 SDK，以及从本地单机到生产环境一致的 Kubernetes-Native 开发与交付体系。任何团队均可直接复用其公共库与编排模板快速启动新业务系统。
2. **聚焦云计算领域的真实多租户平台（Plateau Cloud Platform，PCP）**：在上述通用底座之上构建对标现代公有云的控制面与产品体系——目前已落地统一身份通行证（**Plateau Account Center**）、平台无状态运维后台（**Admin**）、全平台合规审计（**Audit**）、多租户资源与机器身份管理（**ResourceManager**）、可插拔租户云工作台（**Plateau Cloud Console**）与单一公开云 API 网关（`api.<domain>`），并向无服务器容器、托管数据库、虚拟机与租户网络等核心云产品持续演进；同时保留独立博客应用（**Blog**）演示外围业务站点如何无侵入接入同一平台底座。

---

## 一、通用微服务开发脚手架（Servora 最佳实践）

以下能力完全独立于上层云计算业务，封装于根模块公共包（`cmd/`、`security/`、`crud/`、`infra/`、`transport/`、`web/packages/`）与工程编排目录（`deploy/`、`just/`、`Tiltfile`）中，可直接供任意微服务项目消费或裁剪复用：

### 1. 契约优先与五位一体代码生成

所有公开接口统一维护在单一具名 BSR 模块 [`proto/`](./proto)（`buf.build/plateau/plateau`，遵循 AIP-191 单包多服务规范），配合 [`cmd/`](./cmd) 下的五款自研 `protoc` 插件，在 `.proto` 中一次性声明接口级认证、OpenFGA 授权、异步审计、AIP 标准 CRUD 规则与 MCP 工具暴露：

```proto
service ProjectService {
  option (plateau.security.authn.v1.service_default) = {mode: AUTHN_MODE_REQUIRED};
  option (plateau.security.audit.v1.service_default) = {
    mode: AUDIT_MODE_ENABLED
    category: AUDIT_CATEGORY_RESOURCE
  };

  rpc UpdateProject(UpdateProjectRequest) returns (Project) {
    option (google.api.http) = {
      patch: "/v1/resourcemanager/{project.name=projects/*}"
      body: "project"
    };
    option (plateau.security.authz.v1.rule) = {
      mode: AUTHZ_MODE_REQUIRED
      action: "edit"
      resource_type: "project"
      resource_name_field: "project.name"
    };
    option (plateau.security.mcp.v1.rule) = {mode: MCP_MODE_ENABLED};
  }
}
```

- **前后端契约同构**：通过 [`buf.go.gen.yaml`](./buf.go.gen.yaml)、[`buf.typescript.gen.yaml`](./buf.typescript.gen.yaml) 与 [`buf.openapi.gen.yaml`](./buf.openapi.gen.yaml) 一键产出 Go 服务端桩、TypeScript 强类型客户端 `@plateau/api`、领域错误枚举及 Scalar OpenAPI 文档；配合 [`@horonlee/plateau-utils`](./web/packages/plateau-utils) 统一支撑 React、Vue 与 Next.js / Nuxt 等不同技术栈前端。
- **服务私有配置隔离**：各服务运行时配置独立定义于自身 `internal/conf/`，经 [`buf.conf.gen.yaml`](./buf.conf.gen.yaml) 生成强类型配置加载、校验与敏感字段脱敏代码，不污染公开 API 模块。

### 2. 边缘网关安全卸载与三主体正交授权

- **Envoy Gateway 边缘策略收敛**：北向流量统一经 CNCF Envoy Gateway（Kubernetes Gateway API）接入——管理台与云工作台通过 `SecurityPolicy.oidc` 在网关层完成浏览器登录跳转、Cookie 加密托管、RFC 8707 `resources` 受众申领与 `/oauth2/logout` 销毁，使后端与纯前端壳层免于维护本地会话表；全局挂载 `BackendTrafficPolicy` 统一管理连接与请求超时、局部限流，并将网关本地生成的 `401` / `429` 覆写为平台标准 JSON 错误体。
- **三主体正交身份模型**：[`security/`](./security) 在协议与运行时层严格区分自然人用户（`human`）、租户项目级服务账号（`service_account`）与平台内部微服务身份（`service`），杜绝人机凭据混用或内部微服务越权冒充租户。
- **可测试的 ReBAC 授权模型**：授权策略集中维护于 [`manifests/openfga/`](./manifests/openfga)，支持跨模块组合与离线声明式模型单测（`just openfga-model-test`）。

### 3. AIP 标准 CRUD、服务间通信与全链路审计

- **ORM 无关的 AIP CRUD 运行时**：[`crud/`](./crud) 提供资源名编解码、AST 过滤表达式转译、多字段排序、加密游标分页、`FieldMask` 局部更新与 `ETag` 乐观锁能力，并在 [`infra/entgo/`](./infra/entgo) 与 [`infra/gorm/`](./infra/gorm) 提供开箱即用的数据层适配器（详见 [`docs/crud.md`](./docs/crud.md)）。
- **零样板服务间调用与故障隔离**：[`transport/client/grpc/`](./transport/client/grpc) 封装基于 Servora 内置 Kubernetes 服务发现与 OIDC `client_credentials` 自动续期的 gRPC 客户端构造器；[`transport/errors/`](./transport/errors) 统一处理跨服务错误透传与下游故障 `503` 隔离。
- **W3C Trace 串联的异步问责审计**：各服务经 `security/audit` 将脱敏后的变更与认证事件封装为 CloudEvents 异步投递至 Kafka，由 `audit.service` 经 [`transport/server/kafka/`](./transport/server/kafka) 批消费写入 ClickHouse，支持按 `trace_id` 还原跨服务完整调用链。

### 4. 声明式 MCP 服务端工具包

- `protoc-gen-plateau-mcp` 编译期自动剔除 `OUTPUT_ONLY` 字段、推导创建与 `FieldMask` 更新必填规则，生成符合 Draft 2020-12 的工具输入 JSON Schema。
- [`transport/server/mcp/`](./transport/server/mcp) 基于官方 `modelcontextprotocol/go-sdk` 暴露无状态 Streamable HTTP `/mcp` 与 RFC 9728 受保护资源元数据，联动 OAuth 2.1、CIMD 元数据文档拉取（经 [`security/safehttp/`](./security/safehttp) 防护 SSRF）、`tools/list` 按 OpenFGA 权限动态裁剪及 `tools/call` 独立审计（详见 [`docs/mcp.md`](./docs/mcp.md)）。

### 5. Kubernetes-Native 全栈开发与交付体系

- **本地与生产同构的 Kustomize 分层**：[`deploy/k8s/`](./deploy/k8s) 离线纳管 `cert-manager` 与 `Envoy Gateway` 控制器清单（`vendor/`），分层组织中间件（`infra/`）、微服务与前端（`apps/`）、网关路由与安全策略（`gateway/`）及 `local` / `prod` 差异化配置（`overlays/`）。
- **秒级增量热更新与严苛门禁**：[`Tiltfile`](./Tiltfile) 通过宿主机增量交叉编译加容器内二进制原地同步，使 Go 代码修改在约 1.5 秒内于集群生效；通过 `prek` Git 钩子与 CI 全链路强制执行 `CGO_ENABLED=0` 静态构建、生成产物零漂移校验（`just gen-check`）与前后端类型检查。

---

## 二、Plateau Cloud Platform 云平台架构与产品矩阵

在通用脚手架之上，**Plateau Cloud Platform（PCP）** 按照公有云控制面标准构建多租户资源层级、身份治理与基础设施云服务。

### 系统拓扑

```mermaid
flowchart TB
  subgraph Edge["边缘网关层 (Envoy Gateway · Gateway API)"]
    envoy["Envoy Gateway (:443 HTTPS · OIDC / JWT SecurityPolicy · BackendTrafficPolicy)"]
  end

  subgraph Web["交互前端层"]
    identityWeb["Plateau Account Center (Next.js 16 · :20002)"]
    consoleWeb["Plateau Cloud Console (React 19 + TanStack · :20042)"]
    adminWeb["Platform Admin Web (Vue Vben · :20022)"]
    blogWeb["Plateau Blog Web (Nuxt · :20992)"]
  end

  subgraph Services["控制面与业务微服务 (Servora K8s Discovery)"]
    identity["identity.service (:20000 / :20001)"]
    rm["resourcemanager.service (:20030 / :20031)"]
    admin["admin.service (:20020 · Stateless)"]
    audit["audit.service (:20010 / :20011)"]
    blog["blog.service (:20990 / :20991)"]
  end

  subgraph Infra["共享数据与事件底座"]
    pg[("PostgreSQL 18")]
    redis[("Redis 8.12")]
    fga["OpenFGA (ReBAC)"]
    kafka["Kafka (CloudEvents)"]
    ch[("ClickHouse")]
  end

  envoy -->|"id.plateau.localhost"| identity
  envoy -->|"id.plateau.localhost 页面"| identityWeb
  envoy -->|"console.plateau.localhost OIDC 卸载 + 同源 API"| rm
  envoy -->|"console.plateau.localhost OIDC 卸载页面"| consoleWeb
  envoy -->|"api.plateau.localhost 统一云控制面 JWT"| rm
  envoy -->|"admin.plateau.localhost OIDC 卸载 / 独立 /mcp"| admin
  envoy -->|"admin.plateau.localhost OIDC 卸载页面"| adminWeb
  envoy -->|"blog.plateau.localhost"| blog
  envoy -->|"blog.plateau.localhost 页面"| blogWeb

  identityWeb -->|"HTTP / OIDC"| identity
  blogWeb -->|"HTTP"| blog
  admin -->|"gRPC · Service JWT"| identity
  admin -->|"gRPC · Service JWT"| audit
  admin -->|"gRPC · Service JWT"| rm
  rm -->|"gRPC · Service JWT"| identity

  identity --> pg
  identity --> redis
  identity --> fga
  identity --> kafka
  rm --> pg
  rm --> fga
  rm --> kafka
  admin --> fga
  admin --> kafka
  blog --> pg
  blog --> redis
  blog --> fga
  blog --> kafka
  kafka -->|"批消费"| audit
  audit --> ch
  audit --> fga
```

### 已交付服务与端口规划

本地监听端口统一规划在 `20000–20999` 区间，每个应用固定分配 10 个端口（`+0` HTTP、`+1` gRPC、`+2` Web，`+3～+9` 预留）：平台核心服务从 `20000` 起由低到高顺排，外围示范站点应用从 `20990` 起由高到低倒排，互不挤占顺延空间。

| 分层 | 应用 | 核心职责 | HTTP | gRPC | Web | 专题文档 |
| --- | --- | --- | --- | --- | --- | --- |
| **公共治理底座** | **Identity（Plateau Account Center）** | 统一自然人注册登录、外部 IdP 联邦、SCS 会话、CAP 防护、OIDC / OAuth 2.1 Provider、服务与租户机器身份令牌签发 | `20000` | `20001` | `20002` | [`docs/identity.md`](./docs/identity.md) · [`app/identity/web/README.md`](./app/identity/web/README.md) |
| **公共治理底座** | **Audit** | 全平台 CloudEvents 审计事件批消费入库（ClickHouse）与调用链关联检索服务 | `20010`（运维） | `20011` | `20012`（预留） | 规划中 |
| **公共治理底座** | **Admin** | 纯无状态平台运营管理面（全局用户、OAuth 客户端、外部身份源、租户巡检与冻结治理、审计查询与 `/mcp` 工具端点） | `20020` | `20021`（预留） | `20022` | 规划中 |
| **云平台控制面** | **ResourceManager** | 多租户顶层资源目录（个人空间与团队 `Organization`、`Project` 生命周期、组织与项目 IAM 授权、项目级 `ServiceAccount` 与多密钥零停机轮换） | `20030` | `20031` | `20032`（预留） | 规划中 |
| **云平台控制面** | **Console（Plateau Cloud Console）** | 面向租户的统一云工作台（声明式可插拔云产品宿主壳、`Geist Precision` 设计系统、网关同源 OIDC 卸载、组织/项目切换与凭据管理） | `20040`（预留） | `20041`（预留） | `20042` | [`app/console/web/DESIGN.md`](./app/console/web/DESIGN.md) |
| **外围接入示范** | **Blog** | 独立业务站点示范应用（暂停功能维护，Kustomize 部署保留用于展示，`just dev` 默认跳过） | `20990` | `20991` | `20992` | 暂停维护 |

### PCP 核心云产品演进矩阵

在统一账号体系、组织/项目权限底座与 `Plateau Cloud Console` 可插拔宿主壳之上，各核心云产品统一挂载于 `projects/{project}/locations/{location}/...` 资源层级下，共享 `api.<domain>` 单一网关 JWT 验签策略（同时支持自然人会话与项目级服务账号自动化调用）及 AIP-151 异步长任务（LRO）机制：

| 产品代号 | 云产品名称 | 领域包名 | 核心定位与底层技术方向 | 当前阶段 |
| --- | --- | --- | --- | --- |
| **PCR** | Plateau Cloud Run | `cloudrun` | 无服务器容器 `Service`（Knative Serving + Envoy Gateway 权重灰度 + 缩容至 0）与批处理 `Job`（K8s `batch/v1`） | 规划中 |
| **PCS** | Plateau Cloud SQL | `cloudsql` | 托管高可用 PostgreSQL 实例、自动故障切换、物理备份与时间点恢复 PITR（CloudNativePG） | 规划中 |
| **PCE** | Plateau Compute Engine | `compute` | 租户虚拟私有网络 VPC / 安全组、持久化云盘快照、虚拟机生命周期与 Web 终端 | 规划中 |
| **PCN** | Plateau Cloud Network | `edge` | 北向公网边缘负载均衡、自定义域名接入、ACME 自动证书签发与边缘缓存加速 | 规划中 |
| **PKE** | Plateau Kubernetes Engine | `pke` | 托管控制面与租户独占工作节点池的隔离 Kubernetes 集群服务（Cluster API） | 规划中 |

---

## 三、快速开始

### 前置环境

- **Go 1.27.3+**（以 [`go.mod`](./go.mod) 为准）
- **Docker 与本地 Kubernetes 集群**（推荐 macOS **OrbStack** Kubernetes，或关闭内置 Traefik 的本地 **k3s** `--disable=traefik`）
- **[mise](https://mise.jdx.dev/)**（建议启用 [`mise activate`](https://mise.jdx.dev/getting-started.html#activate-mise)；自动安装 [`mise.toml`](./mise.toml) 锁定的 `just`、`kubectl`、`tilt`、`buf`、`fga`、`node`、`pnpm`、`golangci-lint`、`prek` 等工具）

### 1. 初始化工具链与依赖

```bash
git clone https://github.com/HoronLee/plateau.git
cd plateau

mise install
just init
```

### 2. 安装集群控制器并启动全栈开发环境

```bash
# 1. 新集群首次执行：从本地 deploy/k8s/vendor/ 离线幂等安装 cert-manager 与 Envoy Gateway
just k8s::bootstrap

# 2. 启动 Tilt 全栈开发环境（默认跳过暂停维护的 blog 与 meilisearch，传 -- --blog 可按需开启）
just dev
```

首次启动待集群内 `cert-manager` 签发完本地开发根 CA 后，在另一终端执行以下命令将其导入系统信任库，消除浏览器 HTTPS 证书提示：

```bash
just k8s::trust-ca
```

> 本地默认初始管理员由 `deploy/k8s/overlays/local/secrets.yaml` 声明式注入（账号 `admin@plateau.local`，初始密码 `Plateau@2026`，首次登录须按提示修改密码，不在日志输出明文密码）。停止开发负载（保留持久化数据与本地根 CA）可执行 `just dev-down`；停止并清空持久化数据（保留本地根 CA）可执行 `just dev-reset`；彻底卸载整个 `plateau` Namespace 可执行 `just k8s::delete`。若需连接远端开发集群，可在仓库根目录创建未跟踪的 `tilt_config.json`（如 `{"allowed_context": "my-dev-cluster"}`），`Tiltfile` 会自动识别节点架构完成交叉编译。

### 本地访问入口

本地全栈默认经 Envoy Gateway（`:443` HTTPS，`:80` 自动 301 跳转）暴露 RFC 6761 `*.plateau.localhost` 回环域名（主流系统与浏览器原生解析至本地回环地址，无需修改 `/etc/hosts`；若开启系统代理，请将 `*.localhost` 加入 `NO_PROXY`）：

| 入口 | 默认地址 | 说明 |
| --- | --- | --- |
| **Plateau Account Center** | `https://id.plateau.localhost` | 统一登录、个人账号安全设置与 OIDC Provider 入口 |
| **Plateau Cloud Console** | `https://console.plateau.localhost` | 租户云平台工作台（网关托管 OIDC 登录卸载，同源转发 `/v1/resourcemanager` 与 `/userinfo`） |
| **PCP Cloud API** | `https://api.plateau.localhost` | 统一公开云控制面 API（网关边缘 JWT 验签，支持人类令牌与 `ServiceAccount` 凭据调用） |
| **Platform Admin** | `https://admin.plateau.localhost` | 平台运维管理后台（网关托管 OIDC 登录卸载，`/mcp` 独立路由） |
| **Plateau Blog** | `https://blog.plateau.localhost` | 外围示范站点博客前台与创作工作台（Kustomize 部署默认包含；`just dev` 需传 `-- --blog` 开启） |
| **OpenAPI 文档** | `https://id.plateau.localhost/docs/` · `https://admin.plateau.localhost/docs/` · `https://blog.plateau.localhost/docs/` · `https://api.plateau.localhost/docs/resourcemanager/` | 各服务在线 Scalar 接口文档 |
| **Tilt Web UI** | `http://localhost:10350` | 全栈构建进度、服务拓扑与实时日志面板 |
| **Mailpit** | `http://localhost:8025` | 本地开发邮件捕获箱（查收注册验证与找回密码邮件） |
| **OpenObserve** | `http://localhost:5080` | Traces / Logs / Metrics 可观测面板（默认 `root@plateau.local` / `Plateau@2026`） |
| **RustFS Console** | `http://localhost:9001` | 内部共享 S3 兼容对象存储管理台（公开网关域名 `https://s3.plateau.localhost`） |
| **OpenFGA Playground** | `https://play.fga.dev/sandbox/?fga_api_host=127.0.0.1:18080&fga_api_scheme=http` | 关系授权模型可视化调试（Tilt 自动转发 `:18080`） |

---

## 四、对外发布产物与仓库结构

外部或独立仓库的微服务可直接按版本引用以下官方发布产物接入同一套脚手架规范：

| 产物 | 坐标 | 发布触发 | 核心内容 |
| --- | --- | --- | --- |
| **Go 平台公共模块** | `github.com/HoronLee/plateau` | Git tag `v*`（`release.yml`） | `cmd/protoc-gen-plateau-*`、`security`、`crud`、`infra`、`transport` 与 `api/gen/go/**`（支持 `CGO_ENABLED=0`） |
| **BSR Proto 模块** | `buf.build/plateau/plateau` | `main` 推送与 `v*` tag | `proto/plateau/{security,crud,infra,identity,admin,audit,blog,resourcemanager}/**` 公开契约 |
| **前端统一工具包** | `@horonlee/plateau-utils` | Git tag `plateau-utils/v*` | 同源/跨域传输客户端、AIP 过滤与分页构造器、跨端错误分类与原因枚举 |

### 目录结构

```text
plateau/
├── proto/                      # 单一具名 BSR 公开源 Proto（buf.build/plateau/plateau）
├── api/                        # 公开契约生成产物（api/gen/{go,ts}，前端包 @plateau/api）
├── cmd/                        # 自研 protoc 代码生成插件（authn / authz / audit / crud / mcp）
├── internal/codegen/           # 插件共享选项合并、规则规划与测试辅助
├── security/                   # 共享安全生态（actor、authn、authz、audit、oidc、session、cap、jwt、password、safehttp）
├── crud/                       # 后端中立的 AIP CRUD 生命周期、FieldMask、游标分页与读投影
├── infra/                      # 共享基础设施适配（openfga、clickhouse、kafka、redis、meilisearch、cache、entgo、gorm）
├── transport/                  # 传输层扩展（服务间 OIDC gRPC 拨号器、Kafka 批消费 Server、Streamable HTTP MCP、跨服务错误映射）
├── web/packages/plateau-utils/ # 平台统一前端工具包（@horonlee/plateau-utils）
├── app/                        # 平台核心微服务、云控制台与示范业务应用
│   ├── identity/               # 统一身份与账号中心（Go service + Next.js web）
│   ├── audit/                  # 全平台问责审计服务（Go service）
│   ├── admin/                  # 纯无状态平台运维控制面（Go service + Vue Vben web）
│   ├── resourcemanager/        # 多租户组织、项目、IAM 与服务账号控制面（Go service）
│   ├── console/                # 租户统一云工作台（React 19 + TanStack Router/Query + shadcn/ui web）
│   └── blog/                   # 外围示范博客应用（Go service + Nuxt web）
├── manifests/                  # OpenFGA 授权模型、元组与通用校验脚本
├── deploy/                     # 框架级多阶段 Dockerfile（docker/）与 Kustomize 清单（k8s/）
├── just/                       # 共享 Just 构建、K8s 与服务/前端任务编排
├── Tiltfile                    # Kubernetes 全栈开发编排与 Go 秒级热更新入口
└── docs/                       # 平台专项架构与开发文档
```

---

## 五、常用命令与文档导航

### 常用命令

| 命令 | 说明 |
| --- | --- |
| `just init` | 安装 mise 工具链、Git 钩子与全部工作区前后端依赖 |
| `just k8s::bootstrap` / `just k8s::vendor` | 离线安装 `cert-manager` 与 `Envoy Gateway` / 拉取更新上游控制器清单 |
| `just k8s::trust-ca` / `just k8s::validate` | 导入本地集群开发根 CA / 渲染校验 `local` 与 `prod` Kustomize 清单 |
| `just dev` / `just dev-down` / `just dev-reset` | 启动交互式 Tilt 全栈开发环境（默认跳过 `blog` 与 `meilisearch`，支持 `just dev -- --blog`）/ 停止负载并保留持久化数据与根 CA / 停止负载并清空持久化 PVC 数据（保留根 CA） |
| `just web::<name>::dev` | 单独启动指定前端本地热重载（`identity` / `admin` / `console` / `blog`） |
| `just gen` / `just conf` / `just gen-check` | 生成公开 Proto / 服务私有配置 / Ent / Wire / OpenAPI 产物并校验零漂移 |
| `just test` / `just lint` | 运行全仓 Go 竞态测试（`-race -count=1`）/ 执行 TS、Proto 与 Go 静态检查 |
| `just openfga-model-test` / `just openfga-model-apply` | 运行 OpenFGA 授权模型单元测试 / 推送模型至运行实例 |
| `just web::lint` / `just web::test` / `just web::build` | 统一执行全部前端静态检查、单元测试与生产构建 |

### 文档导航

- Kubernetes 与 Envoy Gateway 部署编排说明：[`deploy/k8s/README.md`](./deploy/k8s/README.md)
- 云控制台视觉与组件设计系统（Geist Precision）：[`app/console/web/DESIGN.md`](./app/console/web/DESIGN.md)
- 声明式 MCP 平台工具包与 `protoc-gen-plateau-mcp`：[`docs/mcp.md`](./docs/mcp.md)
- AIP 标准 CRUD 生态与 `protoc-gen-plateau-crud`：[`docs/crud.md`](./docs/crud.md)
- Identity（Plateau Account Center）认证、授权、外部 IdP 与服务调用：[`docs/identity.md`](./docs/identity.md)
- Identity Web 本地开发与同源转发说明：[`app/identity/web/README.md`](./app/identity/web/README.md)

## 鸣谢

- 感谢 [Servora](https://github.com/Servora-Kit/servora) 与 [go-kratos](https://github.com/go-kratos/kratos) 提供核心微服务框架与传输能力支撑。
- 感谢 [Envoy Gateway](https://gateway.envoyproxy.io/)、[cert-manager](https://cert-manager.io/)、[OpenFGA](https://openfga.dev/)、[Model Context Protocol Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[TanStack](https://tanstack.com/)、[shadcn/ui](https://ui.shadcn.com/)、[Vue Vben Admin](https://github.com/vbenjs/vue-vben-admin)、[Next.js](https://nextjs.org/)、[ClickHouse](https://clickhouse.com/) 与开源社区的支持。

## 许可证

Apache License 2.0，详见 [`LICENSE`](./LICENSE)。
