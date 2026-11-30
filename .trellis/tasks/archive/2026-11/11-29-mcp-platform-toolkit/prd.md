# MCP 平台工具包

## Goal

构建 Plateau 平台级 MCP（Model Context Protocol）服务端工具包与 OAuth 2.1（含 CIMD）授权体系，使面向外部的 Plateau 服务能够通过 Proto 声明式投影与原生 Go 扩展双轨方式在 `/mcp` 暴露 Streamable HTTP 工具集，完整复用并验证平台既有的 AuthN、OpenFGA AuthZ、CloudEvents Audit 与敏感字段脱敏能力，并在 Admin 服务全模块读写接口上完成端到端落地。

## Confirmed Facts

- **身份与 JWT 认证现状**：
  - `security/actor.go:9-19` 定义 `ActorType` 为 `human` / `service` / `anonymous`；`security/authn/jwt/claims.go:14-87` 的 `AccessClaims` 已包含 `ClientID`，`HumanClaims` 验证后产出 `Actor{Type: "human", ID: sub}`，但 `Authenticate`（`security/authn/jwt/authn.go:104-146`）尚未将 `ClientID` 写入 `context.Context`。
  - `app/admin/service/internal/server/http.go:44-62` 仅挂载浏览器 SCS 会话过滤器与 `session.Server`；`app/admin/service/configs/local/bootstrap.yaml:59` 的 Traefik 路由标签仅转发 `/v1/` 与 `/docs`。
- **IAM OIDC / OAuth 2.1 现状与缺口**：
  - `go.mod:52` 使用 `github.com/zitadel/oidc/v3 v3.53.0`：已内置 `oidc.AuthorizationServerMetadataEndpoint`、`DiscoveryConfiguration.ClientIDMetadataDocumentSupported`（`pkg/oidc/discovery.go:13,52`）及 `ApplicationTypeNative` 回环动态端口校验（`pkg/op/auth_request.go`），但未内置 RFC 8707 `resource` 解析与服务端 CIMD URL 拉取实现。
  - `app/iam/service/internal/oidc/op_auth_request.go:27-29` 与 `op_refresh_token_request.go:20` 当前将人类 Access Token 的 `aud` 硬编码为 `[client_id]`；`provider.go:203-219` 强制所有 `/authorize` 携带 `nonce` 与 `openid` scope。
  - `app/iam/service/internal/biz/oauth_client.go:359` 限定本地 `oauthClients/{oauth_client}` 资源 ID 禁止含 `/`；`app/iam/service/internal/data/ent/migrate/schema.go:286-550` 中 `oauth_consents`、`oauth_token_sessions`、`oauth_access_tokens`、`oidc_authorization_requests` 的 `client_id` 列均为无外键约束的字符串列。
  - 仓库尚无防 SSRF 出站 HTTP 组件，但已具备 `infra/cache`（`MemoryStore` + `Singleflight`，`infra/cache/cache.go:47-130`）与 `security.IsLoopbackHost`（`security/loopback.go:10`）。
- **授权与审计现状**：
  - `manifests/openfga/admin.fga:1-11` 定义 `admin`、`access`、`manage_users`、`expunge_users`、`manage_clients`、`manage_idps`、`read_audit` 七种关系；`security/authz/openfga/authz.go:91-146` 已内置 `BatchCheck`。
  - `security/audit/event.go:40-55` 使用 CloudEvents v1.0 顶层小写扩展属性，目前不含 `clientid`；`api/protos/plateau/audit/event/v1/event.proto:53-111`、`app/audit/service/internal/biz/event.go:197-218`、`app/audit/service/internal/data/schema/event.go:28-100` 及 Admin 审计前端 `app/admin/web/apps/web-antd/src/views/audit/schemas.ts` 均尚未包含 `client_id` 字段与筛选条件。
  - Admin 各业务 proto 中，写 RPC 默认 `AUDIT_MODE_ENABLED`（配合 `servora.redact` 自动脱敏密码/密钥），只读 RPC 显式为 `AUDIT_MODE_DISABLED`；`security/audit/middleware.go:37-43` 对所有 `PERMISSION_DENIED` 无条件记录 403 审计。
- **代码生成与 MCP SDK 现状**：
  - `internal/codegen/ruleplan` 与 `internal/codegen/optionmerge` 提供全平台统一的 `service_default` + 方法 `rule` 整体替换/继承规划机制（安全扩展号段已用 `50100~50301`）。
  - 官方 `github.com/modelcontextprotocol/go-sdk` 原生提供 `StreamableHTTPHandler`、`auth.RequireBearerToken`、`auth.ProtectedResourceMetadataHandler`、`oauthex.ClientRegistrationMetadata` 与 `ToolAnnotations`（其 `DestructiveHint` 省略时协议默认为 `true`）。

## Requirements

1. **R1（审计与安全上下文支持 `client_id` 一等公民追踪）**：
   - `security/actor.go` 扩展提供 `WithClientID` / `ClientIDFrom` 上下文辅助；`security/authn/jwt` 验签通过后自动将非空 `ClientID` 写入 `ctx`（浏览器 SCS 会话路径保持为空）。
   - `security/audit` 新增 CloudEvents v1.0 扩展属性 `ExtClientID = "clientid"`，`NewEvent` 自动从 `ctx` 提取写入。
   - `plateau.audit.event.v1.Event`、两处 `ListEventsRequest`、`app/audit` ClickHouse `events` 表（含存量表幂等 `ALTER TABLE ADD COLUMN IF NOT EXISTS` 与跳数索引）及 Admin Web 审计页筛选栏和详情抽屉同步支持 `client_id` 展示与精确筛选。
2. **R2（模块化防 SSRF HTTP 组件与 IAM CIMD 解析子包）**：
   - 新增独立共享包 `security/safehttp` 封装 `github.com/doyensec/safeurl` 与受限响应体读取，隔离第三方防 SSRF 依赖供全平台出站场景复用。
   - 新增 IAM 内部独立子包 `app/iam/service/internal/oidc/cimd` 组合 `security/safehttp`、`infra/cache`（内存 TTL + `Singleflight`）与 `go-sdk/oauthex` 客户端元数据定义，按 `draft-ietf-oauth-client-id-metadata-document` 完成 URL 校验、拉取、`client_id` 精确匹配、公开无密钥客户端约束与 HTTP 缓存解析，不污染本地 `oauth_clients` 资源表。
3. **R3（IAM OAuth 2.1 与 RFC 8707 资源指示器升级）**：
   - 放宽 `/authorize` 对非 OIDC 请求强制要求 `nonce` 与 `openid` scope 的限制（含 `openid` 走 OIDC，不含 `openid` 按标准 OAuth 2.1 强制 `state` + `PKCE S256` 放行）；复用 `zitadel/oidc` 的 `ApplicationTypeNative` 回环动态端口校验、发现文档 `client_id_metadata_document_supported: true` 与 `/.well-known/oauth-authorization-server` 路由。
   - `oidc.yaml` 新增受保护资源 URI 列表；`/authorize` 与 `/oauth/token`（含换码与刷新）支持 RFC 8707 `resource` 参数校验与持久传递（非法或不匹配返回 `invalid_target`），将人类 Access Token 的 `aud` 绑定为目标资源 URI；无 `resource` 请求保持原有行为。
   - IAM 接入 `app/iam/service/internal/oidc/cimd`，使 CIMD 客户端无缝支持登录、Consent 同意页展示（名称/Logo）及个人中心已授权应用查看与撤销，同时兼容后台已注册客户端。
4. **R4（`plateau.security.mcp.v1` 注解与 `protoc-gen-plateau-mcp` 插件）**：
   - 新增 `api/protos/plateau/security/mcp/v1/annotations.proto`（扩展号 `50400`/`50401`），定义 `McpMode`（`UNSPECIFIED` / `DISABLED` / `ENABLED`，严格遵循 `optionmerge` 继承/替换规则）与 `ToolSafety`（`UNSPECIFIED` / `READ_ONLY` / `NON_DESTRUCTIVE` / `IDEMPOTENT` / `DESTRUCTIVE`），可选覆写 `name` 与 `description`。
   - `safety` 为 `UNSPECIFIED` 时，HTTP `GET` 自动推导为 `READ_ONLY`（`readOnlyHint: true`），非 `GET` 默认推导为 `NON_DESTRUCTIVE`（显式向 SDK 输出 `destructiveHint: false`）。
   - 插件注册至 `buf.go.gen.yaml` 与根 `go.mod` `tool`，编译期生成 `<file>_mcp.pb.go`（含紧凑 Draft 2020-12 `InputSchema`、默认 `<app>_<method_snake>` 工具名、`protojson` 编解码与 Kratos 中间件链调用，不生成冗余 `OutputSchema`）。
5. **R5（解耦的 `transport/server/mcp` 共享传输包与 `openfga` 列表过滤）**：
   - `transport/server/mcp` 基于官方 `go-sdk` 构建纯传输与工具注册层（不直接耦合 `openfga` 或 `zitadel/oidc`，保持生成产物依赖轻量），支持无状态 Streamable HTTP、RFC 9728 元数据与 `401 WWW-Authenticate` 响应、Proto 工具与原生泛型 `AddTool` 双轨注册、内建只读 `whoami` 工具、以及业务/鉴权错误转 `CallToolResult{IsError: true}`。
   - `security/authz/openfga` 提供通用的静态目标去重 `BatchCheck` 操作过滤器，注入 `transport/server/mcp` 实现 `tools/list` 按权限动态裁剪（动态 `resource_id_field` 与 `AUTHZ_MODE_NONE` 保留展示并在调用期鉴权）。
6. **R6（Admin 全模块读写试点与接入文档）**：
   - Admin 的 `UserService`、`OAuthClientService`、`IdentityProviderService`、`AuditService` 全面启用 `MCP_MODE_ENABLED`（包含密钥创建方法，不特殊排除；高危删除/禁用/重置密码/吊销会话/永久清除标注 `TOOL_SAFETY_DESTRUCTIVE`；`AuthService` 本地会话接口不启用）。
   - Admin HTTP 服务挂载 `/mcp` 与 `/.well-known/oauth-protected-resource`，凭据与 `/v1/admin/*` 浏览器会话严格隔离；更新 `bootstrap.yaml` Traefik 标签放行 `/mcp` 与 `/.well-known/`；补齐 `docs/mcp.md` 与相关 `.trellis/spec/` 文档。

## Out of Scope

- 个人访问令牌（PAT）及各类静态 AK/SK 凭证体系（后续独立任务建设）。
- RFC 7591 动态客户端注册 `/register` 端点。
- 新增 `ActorTypeAgent` 或在 OpenFGA 中引入独立 `agent` / `tool` 类型。
- MCP `stdio` 传输、Resources、Prompts 与 Sampling 能力。
- 内部纯 gRPC 服务（如 `audit.service`）直接对外暴露 `/mcp`。

## Acceptance Criteria

- [ ] **AC-1（审计 `client_id` 全链路）**：JWT 认证请求产生的审计事件在 ClickHouse、`Event` RPC 响应及 Admin 审计页面中准确展示 `client_id` 并支持精确筛选；浏览器会话请求 `client_id` 为空；存量 ClickHouse 表启动自动平滑补齐 `client_id` 列。
- [ ] **AC-2（模块化防 SSRF 与 CIMD 闭环）**：`security/safehttp` 拦截私网/回环/超限响应并通过单测；`app/iam/service/internal/oidc/cimd` 准确校验 `client_id` 精确相等与公开客户端约束并走内存缓存；CIMD URL 客户端可完成 IAM 登录、Consent 同意、Token 换取与刷新、个人中心查看及撤销授权。
- [ ] **AC-3（OAuth 2.1 + RFC 8707 + 凭据隔离）**：无 `nonce` / `openid` 的标准 OAuth 2.1 + PKCE 请求正常换码与刷新；合法 `resource` 签出精确匹配的 `aud`，非法或不匹配返回 `invalid_target`；`/.well-known/oauth-protected-resource` 与 `/.well-known/oauth-authorization-server` 返回合规文档；未认证或错误 `aud` 访问 `/mcp` 返回带 `resource_metadata` 的 `401`；MCP Bearer Token 无法调用 `/v1/admin/*`。
- [ ] **AC-4（双轨工具、风险注解与细粒度权限联动）**：Admin 4 个业务服务全部读写 RPC 自动生成 MCP 工具（GET 只读、普通写 `destructiveHint=false`、高危写 `destructiveHint=true`）；不同 OpenFGA 权限用户 `tools/list` 仅见获准工具与 `whoami`，越权直调 `tools/call` 返回 `IsError: true` 权限拒绝并落盘带 `client_id` 的 403 审计；写工具正常落盘资源审计且敏感字段自动脱敏。
- [ ] **AC-5（端到端接入验证）**：`go-sdk` 客户端通过 CIMD + OAuth 2.1 + PKCE + `resource` 完整走通 Admin `/mcp` 的列表过滤与读写调用集成测试。
- [ ] **AC-6（工程质量门禁）**：`just gen-check`、`just lint`、`just test`、`just api-ts-check`、`just web::lint`、`just web::test` 与 `CGO_ENABLED=0 go build ./...` 全部通过，生成产物零漂移。
