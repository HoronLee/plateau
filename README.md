<p align="center">
  <img src="./docs/assets/logo.png" alt="Plateau" width="350" />
</p>

<h1 align="center">Plateau</h1>

<p align="center">
  构造像高原一样稳固强大的微服务
</p>

<p align="center">
  <a href="https://github.com/Servora-Kit/plateau/actions/workflows/ci.yml"><img src="https://github.com/Servora-Kit/plateau/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI" /></a>
  <a href="./go.mod"><img src="https://img.shields.io/badge/Go-1.27.3%2B-00ADD8?logo=go&logoColor=white" alt="Go 1.27.3+" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/Servora-Kit/plateau" alt="License" /></a>
  <a href="https://github.com/Servora-Kit/servora"><img src="https://img.shields.io/badge/Built%20with-Servora-2F6FEB" alt="Built with Servora" /></a>
</p>

> 本项目是 [Servora](https://github.com/Servora-Kit/servora) 框架的最佳实践。

**Plateau** 是一套面向生产场景构建的 Go 微服务平台底座与参考实现，开箱内置身份认证中心（Identity / **Plateau Account Center** / OIDC）、顶层多租户资源目录（ResourceManager）、细粒度关系授权（OpenFGA ReBAC）、全平台异步审计（Kafka + ClickHouse）、声明式 MCP 服务端工具包、管理后台（Vue Vben Admin）、博客示例应用以及完整的可观测基础设施。

## 系统架构

```mermaid
flowchart TB
  subgraph Edge["边缘网关"]
    traefik["Traefik v3.8 (:8443 HTTPS · *.localhost)"]
  end

  subgraph Web["前端应用"]
    identityWeb["Identity Web (Next.js 16 · :20002)"]
    adminWeb["Admin Web (Vue Vben · :20022)"]
    blogWeb["Blog Web (Nuxt · :20992)"]
  end

  subgraph Services["核心微服务"]
    identity["identity.service (HTTP :20000 / gRPC :20001)"]
    audit["audit.service (Ops :20010 / gRPC :20011)"]
    admin["admin.service (HTTP :20020)"]
    rm["resourcemanager.service (HTTP :20030 / gRPC :20031)"]
    blog["blog.service (HTTP :20990 / gRPC :20991)"]
  end

  subgraph Infra["数据与事件基础设施"]
    pg[("PostgreSQL 18")]
    redis[("Redis 8.6")]
    fga["OpenFGA (ReBAC)"]
    kafka["Kafka (CloudEvents)"]
    ch[("ClickHouse")]
  end

  traefik -->|"id.plateau.localhost API / OIDC"| identity
  traefik -->|"id.plateau.localhost 页面"| identityWeb
  traefik -->|"admin.plateau.localhost /v1 · /mcp"| admin
  traefik -->|"admin.plateau.localhost 页面"| adminWeb
  traefik -->|"blog.plateau.localhost /v1"| blog
  traefik -->|"blog.plateau.localhost 页面"| blogWeb
  traefik -->|"rm.plateau.localhost /v1 · /docs"| rm
  identityWeb -->|"HTTP / OIDC"| identity
  adminWeb -->|"HTTP"| admin
  blogWeb -->|"HTTP"| blog
  admin -->|"gRPC · Service JWT"| identity
  admin -->|"gRPC · Service JWT"| audit

  identity --> pg
  identity --> redis
  identity --> fga
  identity -->|"审计事件"| kafka

  admin --> pg
  admin --> fga
  admin -->|"审计事件"| kafka

  blog --> pg
  blog --> redis
  blog --> fga
  blog -->|"审计事件"| kafka

  rm --> pg
  rm --> fga
  rm -->|"审计事件"| kafka

  kafka -->|"批消费"| audit
  audit --> ch
  audit --> fga
```

### 服务与端口规划

本地端口统一落在 `20000–20999` 区间，按每个应用固定 10 端口段分配（`+0` HTTP、`+1` gRPC、`+2` Web，`+3～+9` 预留）；核心服务自 `20000` 起正排，外围/站点业务自 `20990` 起倒排：

| 应用 | 核心职责 | HTTP | gRPC | Web | 文档 |
| --- | --- | --- | --- | --- | --- |
| **Identity（Plateau Account Center）** | 邮箱登录、外部 IdP 联邦、SCS 会话、邮件验证、CAP PoW、OIDC / OAuth 2.1 Provider、全局用户主数据 | `20000` | `20001` | `20002` | [`docs/identity.md`](./docs/identity.md) · [`app/identity/web/README.md`](./app/identity/web/README.md) |
| **Audit** | 全平台问责审计消费入库（ClickHouse）与只读查询服务 | `20010`（内部运维） | `20011` | `20012`（预留） | `docs/audit.md`（规划中） |
| **Admin** | 平台管理控制面与 BFF，编排用户/客户端/外部 IdP 管理、只读审计查询与 `/mcp` 端点 | `20020` | `20021`（预留） | `20022` | `docs/admin.md`（规划中） |
| **ResourceManager** | 顶层多租户资源目录（`Organization -> Project` 层级、成员与生命周期管理，无状态 JWT Resource Server） | `20030` | `20031` | `20032`（预留） | `docs/resourcemanager.md`（规划中） |
| **Blog** | 平台站点博客服务与 Nuxt 前台/后台（倒排段） | `20990` | `20991` | `20992` | `docs/blog.md`（规划中） |

## 核心特性

### 声明式安全、CRUD 与 MCP 契约

Plateau 在 [`cmd/`](./cmd) 下内置五款 `protoc` 插件（`protoc-gen-plateau-authn`、`protoc-gen-plateau-authz`、`protoc-gen-plateau-audit`、`protoc-gen-plateau-crud`、`protoc-gen-plateau-mcp`），配合 [`security/`](./security) 共享中间件、[`crud/`](./crud) 运行时与 [`transport/server/mcp/`](./transport/server/mcp) 适配层，直接通过 `.proto` 注解声明接口级认证、OpenFGA 授权、异步审计策略、AIP 资源契约与 MCP 工具暴露：

```proto
service UserService {
  option (plateau.security.authn.v1.service_default) = {mode: AUTHN_MODE_REQUIRED};
  option (plateau.security.authz.v1.service_default) = {
    mode: AUTHZ_MODE_REQUIRED
    action: "manage_users"
    resource_type: "platform"
    resource_id: "default"
  };
  option (plateau.security.audit.v1.service_default) = {
    mode: AUDIT_MODE_ENABLED
    category: AUDIT_CATEGORY_RESOURCE
  };
  option (plateau.security.mcp.v1.service_default) = {mode: MCP_MODE_ENABLED};

  rpc ListUsers(ListUsersRequest) returns (ListUsersResponse) {
    option (google.api.http) = {get: "/v1/admin/users"};
    option (plateau.security.audit.v1.rule) = {mode: AUDIT_MODE_DISABLED};
  }

  rpc DeleteUser(DeleteUserRequest) returns (plateau.identity.v1.User) {
    option (google.api.http) = {delete: "/v1/admin/{name=users/*}"};
    option (plateau.security.mcp.v1.rule) = {
      mode: MCP_MODE_ENABLED
      safety: TOOL_SAFETY_DESTRUCTIVE
    };
  }
}
```

### 声明式 MCP 平台工具包（`protoc-gen-plateau-mcp`）

- **编译期工具桩与 Schema 生成**：`protoc-gen-plateau-mcp` 解析 `plateau.security.mcp.v1` 注解，生成 `*_mcp.pb.go`（`<Service>MCPServer` 接口、`Register*MCPServer` 注册桩）与符合 Draft 2020-12 的输入 JSON Schema——按 `protojson` `lowerCamelCase` 映射属性，自动剔除 `OUTPUT_ONLY` 字段，按创建与局部更新（`FieldMask`）语义处理 `name` / `etag` / `REQUIRED` 约束，并提取 `google.api.resource_reference` 与 `buf.validate` 校验规则。
- **无状态 Streamable HTTP 与凭据隔离**：[`transport/server/mcp/`](./transport/server/mcp) 基于官方 `github.com/modelcontextprotocol/go-sdk` 暴露 `/mcp` 与 RFC 9728 受保护资源元数据（`/.well-known/oauth-protected-resource`），联动 Identity（Plateau Account Center）的 OAuth 2.1、RFC 8707 `resource` 受众限定与 CIMD（Client ID Metadata Documents，经 [`security/safehttp/`](./security/safehttp) 防护 SSRF）。
- **双阶段 OpenFGA 鉴权与全链路审计**：`tools/list` 通过 `openfga.NewOperationFilter` 批量按权限裁剪工具列表；`tools/call` 穿过独立 Kratos 中间件链完成参数校验、OpenFGA 鉴权、敏感字段脱敏与携带 `clientid` 扩展属性的 CloudEvents 审计。详见 [`docs/mcp.md`](./docs/mcp.md)。

### 身份中心与 ReBAC 授权（Identity + OpenFGA）

- **多通道认证与联邦登录**：浏览器侧基于 `SCS` Cookie 会话、Argon2id 密码哈希、CAP PoW 验证码、邮箱验证流与外部 IdP 联邦登录（Generic OIDC / Google / GitHub）；内部服务调用基于 OIDC `client_credentials` + JWKS（RS256）校验服务令牌；外部智能体可通过 OAuth 2.1 + RFC 8707 + CIMD 获取受众受限的委托人类访问令牌。
- **统一授权模型**：全平台 OpenFGA 关系模型集中维护在 [`manifests/openfga/`](./manifests/openfga)（`platform.fga` + `blog.fga` + `resourcemanager.fga`），支持本地声明式单元测试（`just openfga-model-test`）。细节见 [`docs/identity.md`](./docs/identity.md)。

### 全平台异步审计（Kafka + ClickHouse）

- 各业务与平台服务通过共享 `security/audit` 运行时与 Kafka Producer 投递 CloudEvents 审计消息，`audit.service` 通过非泛型批消费传输层落盘 ClickHouse（默认留存 180 天）。
- 自动解析 W3C `traceparent`，支持在 Admin 控制台按来源服务、分类与 `trace_id` 查看同链路完整操作记录。

### 前后端契约一体化

- 通过 [`buf.go.gen.yaml`](./buf.go.gen.yaml) 与 [`buf.typescript.gen.yaml`](./buf.typescript.gen.yaml) 从公开 `proto/` 同步生成 Go 代码、TypeScript 客户端包（`@plateau/api`）及公共错误枚举，配合统一前端工具包 `@servora/plateau-utils`，同时驱动 Next.js 16（Identity Web）、Vue Vben Admin（Admin Web）与 Nuxt（Blog Web）。

### 开箱即用的本地基础设施与可观测栈

- [`docker-compose.yaml`](./docker-compose.yaml) 一键编排 PostgreSQL 18、Redis 8.6、OpenFGA、Kafka（KRaft）、ClickHouse、Mailpit、Consul、Traefik v3.7 以及 OpenTelemetry（OTel Collector + OpenObserve）；[`process-compose.yaml`](./process-compose.yaml) 按依赖拓扑与健康探针统一编排全栈进程，并暴露内置 SSE MCP Server（`127.0.0.1:18091/sse`）供终端与 AI Agent 协同控制。

## 快速开始

### 前置环境

- **Go 1.27.3+**（以 [`go.mod`](./go.mod) 为准）
- **Docker**（含 Compose 插件）
- **[mise](https://mise.jdx.dev/)**（建议启用 [`mise activate`](https://mise.jdx.dev/getting-started.html#activate-mise)；自动安装 [`mise.toml`](./mise.toml) 锁定的 `just`、`process-compose`、`buf`、`fga`、`step`、`node`、`pnpm`、`air`、`golangci-lint`、`prek`）

### 1. 初始化工具链与依赖

```bash
git clone https://github.com/Servora-Kit/plateau.git
cd plateau
cp .env.example .env

# 首次克隆先由 mise 拉取 just 等锁定版本工具链（未启用 mise activate 时后续改用 mise x -- just init）
mise install
just init
```

### 2. 一键启动全栈开发环境

```bash
# 打开交互式 TUI：自动拉起 Docker 中间件、生成本地 OIDC 密钥、同步 OpenFGA 模型与服务元组，并按探针顺序启动全部后端（直接构建运行，单服务热重载用 just service::<name>::dev）与前端
just dev
```

> 无 TUI 终端或 AI Agent 协同场景可使用后台守护模式：`just dev-up` 启动、`just dev-down` 停止本地应用进程（保留 Docker 中间件容器运行）。首次启动可在 `identity-service` 日志中查看初始管理员 `admin@plateau.local` 的随机密码。

<details>
<summary>分步手动执行（独立调试单个组件时使用）</summary>

```bash
# 1. 启动基础设施容器
just compose-up

# 2. 幂等生成/校验本地 OIDC RSA 签名私钥与 32B 加密密钥（0600 权限，无需宿主机安装 openssl）
just service::identity::keygen

# 3. 初始化 OpenFGA Store / Model 并将 manifests/openfga/tuples/platform-services.yaml 写入 Store
just openfga-setup

# 4. 按需单独运行各服务与前端
just service::identity::run
just service::audit::run
just service::admin::run
just service::blog::run
just service::resourcemanager::run
just web::identity::dev
just web::admin::dev
just web::blog::dev
```
</details>

### 本地访问入口

默认通过本地 Traefik 网关（`:8443` HTTPS，`:8080` 自动跳转，由 `just init` 调用 `smallstep/cli` 生成并安装本地根证书）使用 RFC 6761 `*.plateau.localhost` 回环域名（主流操作系统与浏览器原生解析至 `127.0.0.1`/`::1`，免改 `/etc/hosts`；若开启系统全局代理，请将 `*.localhost` 加入 `NO_PROXY`）：

| 服务 / 工具 | 默认地址 | 说明 |
| --- | --- | --- |
| **Plateau Account Center（Identity）** | `https://id.plateau.localhost:8443` | 登录、账户管理与 OIDC Provider 统一同源入口（前端直连端口 `:20002`） |
| **Admin 管理后台** | `https://admin.plateau.localhost:8443` | 平台管理后台（含 `/mcp` 端点，前端直连端口 `:20022`） |
| **Blog 博客** | `https://blog.plateau.localhost:8443` | 平台博客应用（前端直连端口 `:20992`） |
| **ResourceManager API** | `https://rm.plateau.localhost:8443` | 顶层多租户资源目录 API（HTTP 校验 Human Bearer JWT，直连端口 `:20030`） |
| **OpenAPI 文档** | `https://id.plateau.localhost:8443/docs/` · `https://admin.plateau.localhost:8443/docs/` · `https://blog.plateau.localhost:8443/docs/` · `https://rm.plateau.localhost:8443/docs/` | Identity / Admin / Blog / ResourceManager Scalar 接口文档（直连 `:20000/docs/` · `:20020/docs/` · `:20990/docs/` · `:20030/docs/`） |
| **process-compose** | `http://127.0.0.1:18090` · `http://127.0.0.1:18091/sse` | 本地进程编排 REST API 与内置 SSE MCP Server |
| **Mailpit** | `http://localhost:8025` | 查收本地用户验证邮件 |
| **OpenFGA Playground** | `https://play.fga.dev/sandbox/?fga_api_host=127.0.0.1:18080&fga_api_scheme=http` | 授权模型与关系元组调试（直连本地 OpenFGA HTTP 端口 `18080`） |
| **OpenObserve** | `http://localhost:5080` | Traces / Logs / Metrics 统一查询与内置看板（默认 `root@plateau.local` / `Plateau@2026`） |
| **Consul / Traefik** | `http://localhost:8500` · `http://localhost:8081` | 服务发现与 Traefik 路由调试面板 |

## 对外发布与下游接入

外部业务微服务无需复制平台基础设施，直接按版本引用以下三项官方产物：

| 产物 | 坐标 | 发布触发 | 核心内容 |
| --- | --- | --- | --- |
| **Go 平台模块** | `github.com/Servora-Kit/plateau` | Git tag `v*`（`release.yml`，`ci-ok` 通过后串行推送 BSR 标签并创建 GitHub Release） | `cmd/protoc-gen-plateau-*`、`security`、`crud`、`infra`、`transport`（`server/kafka`、`server/mcp`、`errors`）与 `api/gen/go/**`（生产构建默认 `CGO_ENABLED=0`） |
| **BSR Proto 模块** | `buf.build/servora/plateau` | `main` 推送（`buf-ci.yml`）与 `v*` tag（`release.yml` 于 `ci-ok` 后推送） | `proto/plateau/**` 统一命名空间（五个对外业务域统一 AIP-191 单包 `plateau.<domain>.v1` 与平台共享配置 `plateau.{security,crud,infra}.*.v1`），涵盖 `identity`、`admin`、`audit`、`blog`、`resourcemanager` 契约 |
| **前端工具包** | `@servora/plateau-utils` | Git tag `plateau-utils/v*`（OIDC Provenance） | HTTP/SSE/WebSocket 传输客户端、AIP CRUD 查询构建与平台错误码枚举 |

## 仓库结构

```text
plateau/
├── proto/                   # 单一具名 BSR 公开源 Proto（proto/plateau/**，buf.build/servora/plateau）
├── api/                     # 共享 Go / TS 生成产物（api/gen/{go,ts}）
├── app/
│   ├── identity/            # 身份与账号中心（Plateau Account Center：Go service + Next.js web）
│   ├── admin/               # 平台管理控制面（Go service + Vue Vben web）
│   ├── audit/               # 平台问责审计服务（Go service）
│   ├── blog/                # 平台博客应用（Go service + Nuxt web）
│   └── resourcemanager/     # 顶层多租户资源目录服务（Go service）
├── cmd/                     # 自研 protoc 插件（authn / authz / audit / crud / mcp）
├── crud/                    # AIP 标准 CRUD 运行时、ResourceMapper 读投影与跨语言测试向量
├── internal/codegen/        # 代码生成共享实现
├── security/                # 共享安全能力（actor、authn、authz、audit、oidc、session、cap、jwt、password、safehttp）
├── infra/                   # 共享基础设施封装（openfga、clickhouse、kafka、redis、cache、entgo、gorm）
├── transport/               # 平台传输扩展（Kafka 批消费 Server、Streamable HTTP MCP Server、跨服务错误映射）
├── web/packages/plateau-utils/ # 统一前端工具包（@servora/plateau-utils：client / crud / error-reasons）
├── manifests/               # OpenFGA 模型、初始化脚本与本地网关/可观测配置
├── deploy/                  # 框架级 Dockerfile、自托管生产 Compose 与 k3s Kustomize 基础骨架
├── just/                    # 共享 Just 任务与服务注册表
├── docker-compose.yaml      # 共享基础设施与可观测编排（开发端口与 Mailpit 位于 docker-compose.override.yaml）
├── process-compose.yaml     # 本地全栈进程编排与内置 SSE MCP Server 配置
└── docs/                    # 平台能力与服务专题文档
```

## 常用命令

| 命令 | 说明 |
| --- | --- |
| `just init` | 安装 mise 工具、Git hooks、前端依赖并生成安装本地开发根证书 |
| `just tls-gen` / `just tls-install` / `just tls-remove` | 生成本地开发证书、安装或卸载系统根证书信任 |
| `just dev` / `just dev-up` / `just dev-down` | 启动交互式全栈开发 TUI / 后台守护启动 / 停止本地应用进程 |
| `just service::identity::keygen` | 幂等校验或生成 Identity OIDC 签名私钥与加密密钥（`-force` 强制轮换） |
| `just --list --list-submodules` | 查看根级及各服务/前端子模块全部任务 |
| `just gen` / `just conf` / `just gen-check` | 生成公开 Proto / 服务私有配置 / Ent / Wire / OpenAPI 产物并校验无漂移 |
| `just test` | 运行全仓 Go 测试（`-race -count=1`） |
| `just lint` | 执行 TS 类型检查、Proto lint 与 Go lint |
| `just fmt-proto-check` / `just breaking` | 校验 Proto 格式与手动检查向后兼容性（`0.x` 阶段关闭自动 breaking 拦截，`v1.0.0` 恢复） |
| `just openfga-setup` / `just openfga-tuple-sync` | 初始化 OpenFGA Store+Model 并幂等同步平台静态服务元组 |
| `just openfga-model-test` / `just openfga-model-apply` | 测试并推送 OpenFGA 授权模型（不自动写元组，保持测试隔离） |
| `just web::build` / `just web::lint` / `just web::test` | 构建、检查与测试 Identity / Admin / Blog 前端应用 |
| `just compose-down` / `just compose-reset` | 停止基础设施 / 停止并清理持久化卷 |

## 文档导航

- MCP 平台工具包与 `protoc-gen-plateau-mcp`：[`docs/mcp.md`](./docs/mcp.md)
- AIP CRUD 生态与 `protoc-gen-plateau-crud`：[`docs/crud.md`](./docs/crud.md)
- Identity（Plateau Account Center）认证、授权、外部 IdP 与服务调用：[`docs/identity.md`](./docs/identity.md)
- Identity Web 本地开发与同源代理：[`app/identity/web/README.md`](./app/identity/web/README.md)
- Admin / Audit 服务文档将按“一服务一文档”规范补充至 `docs/admin.md`、`docs/audit.md`

## 鸣谢

- 感谢 [Servora](https://github.com/Servora-Kit/servora) 与 [go-kratos](https://github.com/go-kratos/kratos) 提供核心框架与传输能力支撑。
- 感谢 [OpenFGA](https://openfga.dev/)、[Model Context Protocol Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[Vue Vben Admin](https://github.com/vbenjs/vue-vben-admin)、[Next.js](https://nextjs.org/)、[ClickHouse](https://clickhouse.com/) 与开源社区的支持。

## 许可证

Apache License 2.0，详见 [`LICENSE`](./LICENSE)。
