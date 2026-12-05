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

**Plateau** 是一套面向生产场景构建的 Kubernetes-Native Go 微服务平台底座与参考实现，开箱内置身份认证中心（Identity / **Plateau Account Center** / OIDC）、边缘安全网关（Envoy Gateway + Gateway API）、顶层多租户资源目录（ResourceManager）、细粒度关系授权（OpenFGA ReBAC）、全平台异步审计（Kafka + ClickHouse）、声明式 MCP 服务端工具包、纯无状态管理后台（Vue Vben Admin）、博客示例应用以及完整的可观测基础设施。

## 系统架构

```mermaid
flowchart TB
  subgraph Edge["边缘网关 (Gateway API)"]
    envoy["Envoy Gateway v1.10 (:443 HTTPS · OIDC & JWT SecurityPolicy)"]
  end

  subgraph Web["前端应用"]
    identityWeb["Identity Web (Next.js 16 · :20002)"]
    adminWeb["Admin Web (Vue Vben · :20022)"]
    blogWeb["Blog Web (Nuxt · :20992)"]
  end

  subgraph Services["核心微服务 (Servora K8s 服务发现)"]
    identity["identity.service (HTTP :20000 / gRPC :20001)"]
    audit["audit.service (Ops :20010 / gRPC :20011)"]
    admin["admin.service (HTTP :20020 · Stateless JWT)"]
    rm["resourcemanager.service (HTTP :20030 / gRPC :20031)"]
    blog["blog.service (HTTP :20990 / gRPC :20991)"]
  end

  subgraph Infra["数据与事件基础设施"]
    pg[("PostgreSQL 18")]
    redis[("Redis 8.12")]
    fga["OpenFGA (ReBAC)"]
    kafka["Kafka (CloudEvents)"]
    ch[("ClickHouse")]
  end

  envoy -->|"id.plateau.localhost API / OIDC"| identity
  envoy -->|"id.plateau.localhost 页面"| identityWeb
  envoy -->|"admin.plateau.localhost OIDC 卸载 + Bearer JWT"| admin
  envoy -->|"admin.plateau.localhost OIDC 卸载页面"| adminWeb
  envoy -->|"admin.plateau.localhost /mcp 独立直连"| admin
  envoy -->|"blog.plateau.localhost /v1"| blog
  envoy -->|"blog.plateau.localhost 页面"| blogWeb
  envoy -->|"api.plateau.localhost JWT 验签"| rm
  identityWeb -->|"HTTP / OIDC"| identity
  blogWeb -->|"HTTP"| blog
  admin -->|"gRPC · Service JWT"| identity
  admin -->|"gRPC · Service JWT"| audit
  admin -->|"gRPC · Service JWT"| rm
  rm -->|"gRPC · Service JWT"| identity

  identity --> pg
  identity --> redis
  identity --> fga
  identity -->|"审计事件"| kafka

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
| **Admin** | 纯无状态平台管理控制面（Envoy Gateway 托管 OIDC 登录卸载，编排用户/客户端/外部 IdP/租户管理、审计查询与 `/mcp` 端点） | `20020` | `20021`（预留） | `20022` | `docs/admin.md`（规划中） |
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

### 身份中心、Envoy Gateway 边缘卸载与 ReBAC 授权

- **多通道认证与网关卸载**：Account Center（Identity）基于 `SCS` Cookie 会话、Argon2id 密码哈希、CAP PoW 验证码、邮箱验证流与外部 IdP 联邦登录；`admin` 由 Envoy Gateway `SecurityPolicy.oidc` 托管浏览器登录、令牌自动续期与 `/oauth2/logout` 退出，后端零数据库运行并校验 `aud="admin"` Bearer JWT，同时将 `/mcp` 置于独立 `HTTPRoute` 校验 `aud=<origin>/mcp` 严格隔离；内部服务调用基于 OIDC `client_credentials` + JWKS（RS256）校验服务令牌。
- **统一授权模型**：全平台 OpenFGA 关系模型集中维护在 [`manifests/openfga/`](./manifests/openfga)（`platform.fga` + `blog.fga` + `resourcemanager.fga`），支持本地声明式单元测试（`just openfga-model-test`）。细节见 [`docs/identity.md`](./docs/identity.md)。

### 全平台异步审计（Kafka + ClickHouse）

- 各业务与平台服务通过共享 `security/audit` 运行时与 Kafka Producer 投递 CloudEvents 审计消息，`audit.service` 通过非泛型批消费传输层落盘 ClickHouse（默认留存 180 天）。
- 自动解析 W3C `traceparent`，支持在 Admin 控制台按来源服务、分类与 `trace_id` 查看同链路完整操作记录。

### 前后端契约一体化

- 通过 [`buf.go.gen.yaml`](./buf.go.gen.yaml) 与 [`buf.typescript.gen.yaml`](./buf.typescript.gen.yaml) 从公开 `proto/` 同步生成 Go 代码、TypeScript 客户端包（`@plateau/api`）及公共错误枚举，配合统一前端工具包 `@servora/plateau-utils`，同时驱动 Next.js 16（Identity Web）、Vue Vben Admin（Admin Web）与 Nuxt（Blog Web）。

### Kubernetes-Native 开发与可观测栈（Tilt + Kustomize + Envoy Gateway）

- [`deploy/k8s/`](./deploy/k8s) 维护标准 Kustomize 分层（`vendor/` 离线固化 `cert-manager v1.21.3` 与 `Envoy Gateway v1.10.0`，`infra/` 单节点中间件与 OpenTelemetry + OpenObserve，`apps/` 启用 Servora 内置 K8s 服务发现，`gateway/` 声明 Gateway API 与安全策略，`overlays/{local,prod}/` 区分本地与生产环境）。
- 根 [`Tiltfile`](./Tiltfile) 采用宿主机 `local_resource` 增量交叉编译 + `docker_build_with_restart` 容器内原地二进制同步与进程重启，改动 Go 代码约 1.5 秒生效，同时提供终端交互式 TUI 与本地 `:10350` Web 控制台。

## 快速开始

### 前置环境

- **Go 1.27.3+**（以 [`go.mod`](./go.mod) 为准）
- **Docker 与本地 Kubernetes 集群**（推荐 macOS **OrbStack** Kubernetes，或关闭内置 Traefik 的本地 **k3s** `--disable=traefik`）
- **[mise](https://mise.jdx.dev/)**（建议启用 [`mise activate`](https://mise.jdx.dev/getting-started.html#activate-mise)；自动安装 [`mise.toml`](./mise.toml) 锁定的 `just`、`kubectl`、`tilt`、`buf`、`fga`、`node`、`pnpm`、`golangci-lint`、`prek`）

### 1. 初始化工具链与依赖

```bash
git clone https://github.com/Servora-Kit/plateau.git
cd plateau

# 首次克隆先由 mise 拉取 just、kubectl、tilt 等锁定版本工具链
mise install
just init
```

### 2. 安装集群控制器并一键启动全栈开发环境

```bash
# 1. 新集群首次执行：直接读取本地 deploy/k8s/vendor/ 离线幂等安装 cert-manager 与 Envoy Gateway
just k8s::bootstrap

# 2. 启动 Tilt 全栈开发环境（同时提供终端交互式 TUI 与 http://localhost:10350 Web 面板）
just dev
```

首次启动待集群内 `cert-manager` 签发完本地开发根 CA 后，在另一终端执行以下命令将其导入系统信任库以消除浏览器 HTTPS 证书警告：

```bash
just k8s::trust-ca
```

> 本地默认初始管理员由 `deploy/k8s/overlays/local/secrets.yaml` 声明式注入（账号 `admin@plateau.local`，初始密码 `Plateau@2026`，首次登录须按提示修改密码，不在日志输出明文密码）。停止并清理集群内开发环境可执行 `just dev-down`。若需连接自定义远端集群，可在仓库根目录创建未跟踪的 `tilt_config.json`（如 `{"allowed_context": "my-dev-cluster"}`），`Tiltfile` 会自动检测目标节点架构完成交叉编译。

### 本地访问入口

默认通过集群内 Envoy Gateway（`:443` HTTPS，`:80` 自动 301 跳转）暴露 RFC 6761 `*.plateau.localhost` 回环域名（主流操作系统与浏览器原生解析至 `127.0.0.1`/`::1`，免改 `/etc/hosts`；若开启系统全局代理，请将 `*.localhost` 加入 `NO_PROXY`）：

| 服务 / 工具 | 默认地址 | 说明 |
| --- | --- | --- |
| **Plateau Account Center（Identity）** | `https://id.plateau.localhost` | 登录、账户管理与 OIDC Provider 统一同源入口 |
| **Admin 管理后台** | `https://admin.plateau.localhost` | 平台管理后台（Envoy Gateway 托管 OIDC 登录卸载，`/mcp` 独立路由） |
| **Blog 博客** | `https://blog.plateau.localhost` | 平台博客应用 |
| **PCP Cloud API（ResourceManager）** | `https://api.plateau.localhost` | 统一公开云控制面 API（Envoy Gateway `cloud-api-jwt-policy` 边缘验签，支持 `human` 与 `service_account`） |
| **OpenAPI 文档** | `https://id.plateau.localhost/docs/` · `https://admin.plateau.localhost/docs/` · `https://blog.plateau.localhost/docs/` · `https://api.plateau.localhost/docs/resourcemanager/` | Identity / Admin / Blog / ResourceManager Scalar 接口文档 |
| **Tilt Web UI** | `http://localhost:10350` | 全栈资源拓扑、实时构建耗时与容器日志面板 |
| **Mailpit** | `http://localhost:8025` | 查收本地用户验证邮件（Tilt 自动端口转发） |
| **OpenObserve** | `http://localhost:5080` | Traces / Logs / Metrics 统一查询与看板（默认 `root@plateau.local` / `Plateau@2026`） |
| **RustFS Console** | `http://localhost:9001` | S3 兼容对象存储管理台（公开访问域名 `https://s3.plateau.localhost`） |
| **OpenFGA Playground** | `https://play.fga.dev/sandbox/?fga_api_host=127.0.0.1:18080&fga_api_scheme=http` | 授权模型与关系元组调试（Tilt 转发集群 OpenFGA 至 `127.0.0.1:18080`） |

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
│   ├── admin/               # 纯无状态平台管理控制面（Go service + Vue Vben web）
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
├── manifests/               # OpenFGA 模型、初始化脚本与 OTel Collector 配置
├── deploy/                  # 多阶段生产 Dockerfile（docker/）与 Kustomize + Envoy Gateway 清单（k8s/）
├── just/                    # 共享 Just 任务（含 k8s.just）与服务注册表
├── Tiltfile                 # Kubernetes 全栈开发编排与 Go 秒级热更新配置
└── docs/                    # 平台能力与服务专题文档
```

## 常用命令

| 命令 | 说明 |
| --- | --- |
| `just init` | 安装 mise 工具、Git hooks 与全部前端依赖 |
| `just k8s::bootstrap` / `just k8s::vendor` | 离线安装 `cert-manager` 与 `Envoy Gateway` 控制器 / 更新上游清单 |
| `just k8s::trust-ca` / `just k8s::validate` | 导入本地集群开发根 CA 至系统信任库 / 渲染校验 `local` 与 `prod` Kustomize 清单 |
| `just dev` / `just dev-down` | 启动交互式 Tilt 全栈开发环境（TUI + `:10350` Web UI）/ 停止并清理集群开发资源 |
| `just web::<name>::dev` | 单独热重载开发某个前端页面（`identity` / `admin` / `blog`） |
| `just service::identity::keygen` | 幂等校验或生成 Identity OIDC 签名私钥与加密密钥（`-force` 强制轮换） |
| `just --list --list-submodules` | 查看根级及 `k8s` / `service` / `web` 子模块全部任务 |
| `just gen` / `just conf` / `just gen-check` | 生成公开 Proto / 服务私有配置 / Ent / Wire / OpenAPI 产物并校验无漂移 |
| `just test` | 运行全仓 Go 测试（`-race -count=1`） |
| `just lint` | 执行 TS 类型检查、Proto lint 与 Go lint |
| `just fmt-proto-check` / `just breaking` | 校验 Proto 格式与手动检查向后兼容性（`0.x` 阶段关闭自动 breaking 拦截，`v1.0.0` 恢复） |
| `just openfga-model-test` / `just openfga-model-apply` | 测试并推送 OpenFGA 授权模型（不自动写元组，保持测试隔离） |
| `just web::build` / `just web::lint` / `just web::test` | 构建、检查与测试 Identity / Admin / Blog 前端应用 |

## 文档导航

- Kubernetes 与 Envoy Gateway 部署指南：[`deploy/k8s/README.md`](./deploy/k8s/README.md)
- MCP 平台工具包与 `protoc-gen-plateau-mcp`：[`docs/mcp.md`](./docs/mcp.md)
- AIP CRUD 生态与 `protoc-gen-plateau-crud`：[`docs/crud.md`](./docs/crud.md)
- Identity（Plateau Account Center）认证、授权、外部 IdP 与服务调用：[`docs/identity.md`](./docs/identity.md)
- Identity Web 本地开发与同源代理：[`app/identity/web/README.md`](./app/identity/web/README.md)
- Admin / Audit 服务文档将按“一服务一文档”规范补充至 `docs/admin.md`、`docs/audit.md`

## 鸣谢

- 感谢 [Servora](https://github.com/Servora-Kit/servora) 与 [go-kratos](https://github.com/go-kratos/kratos) 提供核心框架与传输能力支撑。
- 感谢 [Envoy Gateway](https://gateway.envoyproxy.io/)、[cert-manager](https://cert-manager.io/)、[OpenFGA](https://openfga.dev/)、[Model Context Protocol Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[Vue Vben Admin](https://github.com/vbenjs/vue-vben-admin)、[Next.js](https://nextjs.org/)、[ClickHouse](https://clickhouse.com/) 与开源社区的支持。

## 许可证

Apache License 2.0，详见 [`LICENSE`](./LICENSE)。
