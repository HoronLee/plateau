# MCP 平台工具包

Plateau MCP 是一套面向平台入口与 BFF 微服务的无状态 Streamable HTTP 工具包。它基于官方 `github.com/modelcontextprotocol/go-sdk`，通过 Proto 注解在编译期生成工具注册桩与 Draft 2020-12 输入 Schema，在运行期串联 OAuth 2.1 Bearer 鉴权、OpenFGA 工具可见性过滤与调用期鉴权、Kratos 参数校验及 CloudEvents `client_id` 审计。

模板只在 Admin 提供 MCP。开发入口是 `http://admin.framework.localhost/mcp`，资源发现地址为 `http://admin.framework.localhost/.well-known/oauth-protected-resource/mcp`。仅回环主机允许 HTTP，生产使用 HTTPS。Caddy 将两者转发到 Go Admin，不进入 Vben 登录页。内部 Audit 不直接暴露 MCP。

## 组件与职责

| 组件 | 路径 | 职责 |
| --- | --- | --- |
| Proto 注解 | `proto/plateau/security/mcp/v1` | 声明 `McpMode`、`ToolSafety` 与 `ToolRule`（`50400` 方法级 / `50401` 服务默认） |
| Go 生成器 | `cmd/protoc-gen-plateau-mcp` | 生成 `*_mcp.pb.go`（`<Service>MCPServer` 接口、`Register*MCPServer`、编译期 JSON Schema） |
| 传输适配层 | `transport/server/mcp` | 无状态 Streamable HTTP、RFC 9728 资源元数据、`RegisterHTTPServer`、内建 `whoami`、Kratos 中间件桥接 |
| OpenFGA 过滤 | `security/authz/openfga` | `NewOperationFilter` 在 `tools/list` 阶段对静态资源规则去重执行 `BatchCheck` |
| 安全出站 HTTP | `security/safehttp` | 封装 `doyensec/safeurl` 拦截私网/特殊网段 SSRF、限制跨源重定向与响应体积（`ReadBounded`） |
| Identity 协议能力 | `app/identity/service/internal/oidc`（含 `cimd/`） | 纯 OAuth 2.1、RFC 8707 `resource` 受众收窄、CIMD 客户端元数据解析与同意页/撤销兼容 |

## Proto 注解与生成规则

在服务或一元 RPC 上声明 `plateau.security.mcp.v1` 注解（遵循 `optionmerge` 整体替换规则：方法级覆写 `name`、`description` 或 `safety` 时须显式填写 `mode`）：

```proto
import "plateau/security/mcp/v1/annotations.proto";

service UserService {
  option (plateau.security.mcp.v1.service_default) = {mode: MCP_MODE_ENABLED};

  rpc ListUsers(ListUsersRequest) returns (ListUsersResponse) {
    option (google.api.http) = {get: "/v1/admin/users"};
  }

  rpc UpdateUser(UpdateUserRequest) returns (plateau.identity.v1.User) {
    option (google.api.http) = {patch: "/v1/admin/{user.name=users/*}" body: "user"};
    option (plateau.security.mcp.v1.rule) = {
      mode: MCP_MODE_ENABLED
      safety: TOOL_SAFETY_IDEMPOTENT
    };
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

- **默认工具名**：从 `plateau.<app>.*` 提取 `<app>_<method_snake_case>`（如 `admin_delete_user`、`admin_create_oauth_client`），校验满足 `^[a-zA-Z0-9_-]{1,64}$` 且不可重复。
- **默认安全提示（`ToolSafety`）**：未显式指定时，`google.api.http` 为 `get` 自动推导 `TOOL_SAFETY_READ_ONLY`（`readOnlyHint: true`），其余方法推导 `TOOL_SAFETY_NON_DESTRUCTIVE`（`readOnlyHint: false, destructiveHint: false`）。
- **输入 Schema 生成**：仅生成 `InputSchema`（不生成 `OutputSchema`），按 `protojson` `lowerCamelCase` 输出属性名，自动剔除 `(google.api.field_behavior) = OUTPUT_ONLY` 字段；在创建请求中自动隐藏资源 `IDENTIFIER`（`name`）并保留创建态 `REQUIRED` 约束，在携带 `FieldMask` 的局部更新请求中为资源对象保留乐观并发令牌 `etag`、将 `IDENTIFIER`（`name`）设为必填并放开创建态 `REQUIRED` 强制要求；自动从 `(google.api.resource_reference)` / `(google.api.resource)` 推导资源名格式提示、从 `(buf.validate.field)` 提取长度与正则约束，并为循环引用消息生成 `$defs`/`$ref`。流式 RPC 禁止标记 `MCP_MODE_ENABLED`。

执行 `GOWORK=off just api` 生成公开 Go/TypeScript 契约与 `*_mcp.pb.go`；需要同步服务配置、OpenAPI、Wire 与 Ent 时执行 `GOWORK=off just gen`。

## 身份授权与凭据隔离

1. **受保护资源发现（RFC 9728）**：未携带有效令牌请求 `/mcp` 返回 `401 Unauthorized` 与 `WWW-Authenticate: Bearer resource_metadata="<origin>/.well-known/oauth-protected-resource"`。`platmcp.RegisterHTTPServer` 同时挂载 `/.well-known/oauth-protected-resource` 与路径插入式 `/.well-known/oauth-protected-resource/mcp`。
2. **CIMD 与预注册客户端并存**：
   - 外部桌面/CLI 智能体（如 Claude Code、Cursor）可直接使用 HTTPS URL 作为 `client_id`（Client ID Metadata Documents，Identity 通过 `security/safehttp` + `infra/cache` 解析并强制 `token_endpoint_auth_method = "none"` 与用户同意页确认，不写入 `oauth_clients` 表）；
   - 不支持 CIMD 的客户端可由管理员在管理后台预注册 OAuth 客户端。
3. **目标资源受众绑定（RFC 8707）**：客户端在 `/authorize` 与 `/oauth/token` 携带 `resource=<public_origin>/mcp`（须命中 Identity `oidc.allowed_resources`），签发的委托人类访问令牌固定 `actor_type = "human"`、`sub = <user_id>`、`client_id = <oauth_client_id>`、`aud = ["<public_origin>/mcp"]`。
4. **严格通道隔离**：受保护的 `/v1/admin/*` 管理接口使用后台会话。`/mcp` 不读取 Cookie，只接受受众为 `ADMIN_MCP_RESOURCE_URI` 的人类 Bearer JWT，拒绝服务令牌与其他受众令牌。Admin 调用 Identity 和 Audit 使用独立服务凭据，不转发用户令牌。`GetAccess` 和登录、退出不注册工具。
5. **双阶段 OpenFGA 鉴权与全链路审计**：
   - `tools/list`：通过 `openfga.NewOperationFilter` 对静态 `resource_id` 规则去重调用 `BatchCheck`，按操作者角色裁剪工具列表（`AUTHZ_MODE_NONE` 与动态 `resource_id_field` 工具保留至调用期校验）；
   - `tools/call`：穿过独立的 Kratos 中间件链（`Recovery -> Tracing -> Logging -> RateLimit -> Validate -> Metrics -> Audit -> OpenFGA`），业务与 403 拒绝错误统一包装为 `CallToolResult{IsError: true}`，CloudEvents 审计事件自动记录 `clientid` 扩展属性并对 `servora.redact.v3` 敏感字段脱敏。

## 新服务接入步骤

1. 在目标公开 `.proto` 为 Service 或 RPC 添加 `plateau.security.mcp.v1` 注解，执行 `GOWORK=off just gen`。
2. 在 Identity `oidc.yaml` 的 `allowed_resources` 登记 `<service_public_origin>/mcp`，并在该服务配置 `jwt_authn.yaml`（`audience: "${<APP>_MCP_RESOURCE_URI:https://.../mcp}"`）。
3. 在服务 `internal/server/server.go` 的 `ProviderSet` 注入 `jwt.NewDefault`，并在 `internal/server/mcp.go` 通过声明式 `ServerOption` 构造 `*platmcp.Server`（`platmcp.WithApp(app)`、`platmcp.WithObservability(obs, m, log)`、`platmcp.WithJWTAuthn(jwtCfg, jwtAuthn)`、`platmcp.WithInstructions(...)`、`platmcp.WithMiddleware(...)`、`platmcp.WithOperationFilter(openfga.NewOperationFilter(...))`、`platmcp.WithServices(func(s *platmcp.Server) { ... })`）。
4. 在 Kratos HTTP 服务注册回调中调用 `platmcp.RegisterHTTPServer(s, mcpSrv)`；在 [Caddy 路由](../deploy/compose/caddy/routes.caddy) 中先于页面回退匹配 `/mcp` 与上述两条 RFC 9728 路径。验证发现返回元数据，单独携带浏览器 Cookie 时 MCP 返回 `401` 而不跳转。
