# AGENTS.md - security/

<!-- Parent: ../AGENTS.md -->

## 目录定位

`security/` 承载项目 `Actor`（`human` / `service_account` / `service` / `anonymous`）与认证、授权、审计。浏览器使用各服务自管的 Session；Admin 的 `/mcp` 独立核验人类 Bearer JWT，Identity、Audit 内部 gRPC 核验服务 JWT。凭据不能混用，认证不替代 OpenFGA 检查。改动时读 [安全规范](../.trellis/spec/plateau/security/index.md) 与 [Admin 会话契约](../.trellis/spec/admin/backend.md)。

零 `Actor` 耦合的通用安全与传输工具已回沉至母框架 `github.com/Servora-Kit/servora`：
- 根模块子包：`servora/security/loopback`（回环和内部服务地址校验、直连 HTTP Client）、`servora/security/authz`（`AuthzRule` 目标裸 ID 解析与静态操作预分类）、`servora/transport/rules`（泛型 RPC 路由规则表合并）。
- 独立 `go.mod` 子模块：`servora/security/jwt`（RSA 签名与 JWKS 验签）、`servora/security/session`（SCS 会话管理与同源/JSON 过滤器）、`servora/security/session/postgres`（PostgreSQL SCS Store 绑定）。

## 目录结构

- `actor.go`：共享主体 `Actor{Type, ID}` 与认证 `client_id` 上下文传递（`WithActor` / `ActorFrom` / `WithClientID` / `ClientIDFrom`）
- `identity.go`：IAM 账号邮箱统一规范化（`NormalizeEmail`）
- `client_meta.go`：前置网关环境下的请求关联 ID、客户端 IP 与 User-Agent 提取（`ClientMetaFromHTTPRequest` / `ClientMetaFromContext`）
- `password/`：本地账号密码 Argon2id PHC 哈希与参数升级比对（`Hash` / `Compare`）
- `keyfile/`：RSA（>=2048 位）PKCS#8 PEM 密钥生成与原子落盘（`GenerateRSAPKCS8PEM` / `WriteAtomic`），供 Identity `cmd/keygen` 使用；已有有效密钥应复用
- `safehttp/`：面向 CIMD 等外部元数据拉取的 `doyensec/safeurl` 防 SSRF HTTP 客户端与有界响应读取（`NewClient` / `ReadBounded`）
- `authn/`：认证运行时实现族
  - `jwt/`：Bearer JWT 认证器、泛型指针约束 `ActorClaims[T]`（`AuthenticateFor` / `AuthenticateClaimsFor` / `ServerFor`）及共享 `AccessClaims` / `ServiceClaims` / `HumanClaims` / `TenantClaims`
  - `session/`：泛型 SCS 会话认证器（`New[T]` / `Server[T]`）以及标准 `*identityv1.User` 浏览器会话接入（`SaveUser` / `NewUserAuthenticator` / `UserFrom`）
- `authz/`：授权运行时实现族
  - `openfga/`：OpenFGA 授权器（`DefaultSubject` / `NewDefault`）、路由中间件 `Server` 与静态操作批量过滤器 `NewOperationFilter`（目标裸 ID 提取与静态预分类委托 `servora/security/authz`）
- `audit/`：审计运行时核心（`Auditor`、标准库内置 `Noop`/`NewStdout`/`NewLog`/`Multi`、`Server` 中间件、`HTTPHandler`、`NewEvent`、AIP 资源提取、`protoc-gen-redact` 递归脱敏克隆，零外部 Broker 驱动依赖）
  - `nats/`：NATS JetStream 审计后端（`New` / `NewDefault`）及生产消费共享的 CloudEvents v1.0 Binary/Structured JSON 协议编解码（`EncodeMsg` / `DecodeMsg`）
- `oidc/`：OIDC 客户端工具（`RelyingParty` 处理授权码登录，`NewServiceTokenMiddleware` 为内部调用换取服务令牌）；后端可直连 `IDENTITY_INTERNAL_ORIGIN`，跳转和验签保持公开 issuer，不反向依赖 `scs/v2` 或 `security/authn/*`
- `cap/`：PoW 挑战与 Redis 一次性校验，见 [CAP 规范](../.trellis/spec/plateau/security/capabilities.md)

## 约定

- `authn/` 与 `authz/` 下各实现以独立顶层 package 定义自己的 provider 合同（如 `session.Authenticator`、`openfga.Authorizer`），接入方按需选用实现。
- 通用安全注解、错误与底层 JWT/Session 配置来自 `buf.build/servora/servora`。项目运行时配置（`audit`、`authn/jwt`、`oidc`、`cap`）与 `mcp` 注解定义在 `proto/plateau/security/**`，生成代码位于 `api/gen/go/plateau/security/`。
- AuthN/AuthZ/Audit 代码生成插件由 `github.com/Servora-Kit/servora/cmd/protoc-gen-servora-{authn,authz,audit}` 提供，实验期 MCP 插件位于 `cmd/protoc-gen-plateau-mcp/`，统一在根 `go.mod` `tool` 声明后由 `just gen` 驱动生成规则代码。
