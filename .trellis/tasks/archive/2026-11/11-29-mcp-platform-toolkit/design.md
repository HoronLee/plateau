# 技术设计：MCP 平台工具包

## 1. 拆包与模块化架构（单向无环依赖）

围绕「每个新增依赖只被单一职责包封装、生成代码不传染重型安全 SDK、协议组件与业务存储解耦」三项原则，模块划分如下：

```mermaid
flowchart TD
    subgraph API["1. 契约与生成层 (api/)"]
        McpProto["api/protos/plateau/security/mcp/v1/annotations.proto"]
        AuditProto["api/protos/plateau/audit/event/v1/event.proto (+client_id)"]
        GenMcp["api/gen/go/.../*_mcp.pb.go"]
    end

    subgraph Codegen["2. 编译期生成器 (cmd/)"]
        Plugin["cmd/protoc-gen-plateau-mcp/\nmain.go | validate.go | schema.go | generate.go"]
    end

    subgraph Transport["3. 轻量传输适配层 (transport/)"]
        SrvMcp["transport/server/mcp/\nserver.go | options.go | tool.go"]
    end

    subgraph Security["4. 共享安全层 (security/)"]
        SecBase["security/\nactor.go (+WithClientID/ClientIDFrom) | loopback.go"]
        SafeHTTP["security/safehttp/\n封装 doyensec/safeurl + 响应体限流"]
        SecJWT["security/authn/jwt/\n注入 ClientID + Bearer 校验器"]
        SecFGA["security/authz/openfga/\nNewOperationFilter (静态目标 BatchCheck)"]
        SecAudit["security/audit/\nExtClientID = 'clientid'"]
    end

    subgraph Apps["5. 应用装配层 (app/)"]
        IAM["app/iam/service\n(含 internal/oidc/cimd 子包)"]
        Audit["app/audit/service"]
        Admin["app/admin/{service,web}"]
    end

    Plugin -. "buf generate" .-> GenMcp
    GenMcp --> SrvMcp
    SrvMcp --> SecBase
    IAM --> SafeHTTP
    IAM --> Cache["infra/cache (既有)"]
    Admin --> SrvMcp
    Admin --> SecJWT
    Admin --> SecFGA
    Admin --> GenMcp
    Audit --> SecAudit
```

### 新增外部依赖的封装隔离

| 外部依赖 | 唯一直接引用方 | 隔离价值 |
| --- | --- | --- |
| `github.com/doyensec/safeurl` | `security/safehttp` | 对外仅返回标准库 `*http.Client`，IAM CIMD 及后续动态 IdP / Webhook 共用同一出口，业务层零感知 |
| `github.com/modelcontextprotocol/go-sdk` | `transport/server/mcp`、`app/iam/service/internal/oidc/cimd`（仅 `oauthex` 元数据 DTO） | `api/gen/go/.../*_mcp.pb.go` 仅依赖极轻量的 `transport/server/mcp`，绝不把 OpenFGA、JWKS 或 OIDC 库传染给普通 API 调用方 |

---

## 2. 分模块接口与契约设计

### 2.1 `security` 基础扩展与 `app/audit` `client_id` 贯通

1. **`security/actor.go`**：在既有 `WithActor` / `ActorFrom` 旁新增 `WithClientID(ctx context.Context, clientID string) context.Context` 与 `ClientIDFrom(ctx context.Context) (string, bool)`（自动 `TrimSpace`，空串不存，不额外创建零碎文件）。
2. **`security/authn/jwt`**：
   - 新增 `NewDefault(cfg *jwtconfpb.JwtAuthnConfig) (*Authenticator, func(), error)` 供各微服务 Wire 直接装配并保持启动期快速失败；
   - `AccessClaims` 新增 `GetClientID() string`；`jwt.Server` 中间件及新增的 `AuthenticateClaims` / `AuthenticateClaimsFor` 辅助函数在验签成功后提取 `ClientID` 供调用方注入 `ctx`。
3. **`security/audit`**：
   - `event.go` 新增 `ExtClientID = "clientid"`；`NewEvent` 若检测到 `security.ClientIDFrom(ctx)` 非空则自动 `e.SetExtension(ExtClientID, clientID)`。
4. **`app/audit` & Admin Web**：
   - `plateau.audit.event.v1.Event`（字段 20）与 `audit/event/v1`、`admin/audit/v1` 两处 `ListEventsRequest` 新增 `string client_id`（同步纳入 `queryFingerprint` 保证游标翻页防篡改一致性）。
   - `app/audit/service/internal/data/schema/event.go`：`EventRow` 增加 `ClientID string`；`EnsureEventsTable` 在 `CREATE TABLE IF NOT EXISTS` 中声明 `client_id String` 与 `INDEX idx_client_id client_id TYPE bloom_filter(0.01) GRANULARITY 1`，并追加幂等 `ALTER TABLE events ADD COLUMN IF NOT EXISTS client_id String DEFAULT '' AFTER actor_id` 与 `ADD INDEX IF NOT EXISTS idx_client_id ...` 兼容存量本地数据卷。
   - `app/admin/web`：`schemas.ts` 搜索表单增加 `clientId` 筛选项，`audit-detail-drawer.vue` 在「操作主体」区域展示非空 `clientId` 及复制按钮。

### 2.2 `security/safehttp` 与 `app/iam/service/internal/oidc/cimd`

1. **`security/safehttp`**：
   - `NewClient(opts ...Option) (*http.Client, error)`：封装 `safeurl.GetConfigBuilder()`，默认超时 `5s`、仅允许 `https`（`WithAllowLoopbackHTTP(true)` 时允许 `security.IsLoopbackHost` 的 `http` 目标用于本地联调测试；`WithAllowFakeIP(true)` / `WithAllowedCIDRs(...)` 时在本地开发模式下对 HTTPS `:443` 额外放行 `198.18.0.0/15`、`fc00::/18`、`2001:2::/48` 等 TUN Fake-IP 网段，同时继续严格拦截 `127.0.0.0/8`、RFC 1918 私网与 `169.254.169.254` 云元数据地址）、禁止跨源重定向。
   - `ReadBounded(r io.Reader, maxBytes int64) ([]byte, error)`：使用 `io.LimitReader(r, maxBytes+1)` 精确识别超限并报错（CIMD 默认上限 `5 << 10` = 5KB）。
2. **`app/iam/service/internal/oidc/cimd`**（全平台仅 IAM 担任授权服务器，作为 IAM 内部独立子包不污染公共命名空间）：
   - `IsMetadataURL(raw string, allowLoopbackHTTP bool) bool`：判断 `client_id` 是否为带非根路径（`path != ""` 且 `path != "/"`）、无 query/fragment/userinfo 的 `https`（或本地允许的回环 `http`）URL。
   - `Metadata`：嵌入/组合 `oauthex.ClientRegistrationMetadata` 并补充 `ClientID`、`LogoURI`、`ClientURI`、`TokenEndpointAuthMethod`、`Scope` JSON 标签。
   - `Resolver`：构造注入 `*http.Client`（默认由 `safehttp.NewClient` 创建）与 `*cache.Support`（默认 `cache.NewSupport(cache.NewMemoryStore(), cache.Options{Singleflight: true, TTL: 10 * time.Minute})`）：
     - 校验响应状态码 `200` 及 JSON 内容；
     - 强制校验 `doc.ClientID == requestedClientID`（字节级精确匹配，不做 URL 归一化）；
     - 强制公共客户端约束：`TokenEndpointAuthMethod` 仅允许 `""` 或 `"none"`，`RedirectURIs` 非空且全部符合回环或 HTTPS URI 规则；
     - 解析响应 `Cache-Control` `max-age`（夹逼在 `[1m, 24h]`，含 `no-store` 时按最小短窗口或跳过缓存，任何 4xx/5xx/解析失败绝不写缓存）。

### 2.3 `app/iam`：OAuth 2.1 + RFC 8707 + CIMD 接入

1. **配置与数据库 Schema**：
   - `api/protos/plateau/iam/oidc/conf/v1/config.proto`：`OIDC` 新增 `repeated string allowed_resources = 7` 与 `bool cimd_enabled = 8 [(servora.conf.v1.field) = {default: "true"}]`；`app/iam/service/configs/local/oidc.yaml` 配置 `allowed_resources: ["${ADMIN_PUBLIC_ORIGIN:http://admin.plateau.localhost:8080}/mcp"]`。
   - Ent schema：`OIDCAuthorizationRequest` 与 `OAuthTokenSession` 各自新增可选 JSON 字符串切片字段 `resources`（`[]string`），存放已通过 RFC 8707 校验的目标资源 URI 列表。
2. **RFC 8707 捕获、校验与 `aud` 签发**：
   - 规范化规则（RFC 8707 §2）：要求合法绝对 `http(s)` URI、无 fragment、小写 scheme 与 host；必须命中 `config.allowed_resources`，否则返回 OAuth 错误 `invalid_target`（HTTP 400 / 授权重定向错误）。
   - `/authorize`：在 `IAMProvider.ServeHTTP` 中提取 `r.URL.Query()["resource"]` 校验规范化后存入请求 `ctx`，`CreateAuthRequest` 写入 `oidc_authorization_requests.resources`；`authorizationRequest.GetAudience()` 在 `len(resources) > 0` 时返回 `resources`，否则保持 `[client_id]`。
   - `/oauth/token`：在 `prepareClientAuthEndpointRequest` 中提取 `r.PostForm["resource"]` 校验后存入 `ctx`：
     - `authorization_code` 换码：若请求带 `resource`，必须为原授权记录 `resources` 的非空子集（否则返回 `invalid_target`），未带则继承原授权记录的 `resources`，并同步持久化到新建的 `oauth_token_sessions.resources`；
     - `refresh_token` 刷新：若请求带 `resource`，必须为 `session.resources` 的非空子集（实现缩窄），未带则继承 `session.resources`；`refreshTokenRequest.GetAudience()` 有生效 `resources` 时返回之，否则保持 `[client_id]`。
3. **纯 OAuth 2.1 放宽与发现端点**：
   - `validateAuthorizationRequest`：保留 `response_type == code`、`state != ""`、`PKCE S256` 强制要求；仅当 `scopes` 含 `openid` 时校验 `nonce != ""`；允许客户端请求 `openid`、`profile`、`email`、`offline_access` 子集或空 scope（纯 OAuth 2.1 资源访问无需强制 `openid`）。
   - `oidcRoutePaths` 与 `IAMProvider.ServeHTTP` 新增 `oidc.AuthorizationServerMetadataEndpoint`（`/.well-known/oauth-authorization-server`）指向 `serveDiscovery`，并在 `DiscoveryConfiguration` 输出 `ClientIDMetadataDocumentSupported: provider.cimd != nil`。
4. **CIMD 适配**：
   - `OIDCStorage.GetClientByClientID`：若 `cimd.IsMetadataURL(clientID, provider.Insecure())` 为真，调用 `cimd.Resolver.Resolve` 并包装为实现 `op.Client` 的只读 `cimdClient`（`ApplicationType() = op.ApplicationTypeNative` 以复用 `zitadel/oidc` 内置回环动态端口校验，`AuthMethod() = oidc.AuthMethodNone`，`Trusted() = false` 强制经过用户 Consent 同意页）。
   - `oauth_consent.go`（`GetConsentView`、`ApproveConsent`、`DenyConsent`、`ListAuthorizedApps`）：提取统一的客户端展示元数据读取辅助——本地 ID 查 `oauth_clients` 表，CIMD URL 走 `cimd.Resolver`（若 `ListAuthorizedApps` 时远程文档暂时不可达，优雅降级用 URL 本身作为 `client_name` 展示，确保用户永远能看到并一键撤销授权！）。

### 2.4 `plateau.security.mcp.v1` 与 `protoc-gen-plateau-mcp`

1. **Proto 注解契约**（`api/protos/plateau/security/mcp/v1/annotations.proto`）：
   ```proto
   syntax = "proto3";
   package plateau.security.mcp.v1;
   import "google/protobuf/descriptor.proto";
   option go_package = "github.com/Servora-Kit/plateau/api/gen/go/plateau/security/mcp/v1;mcppb";

   enum McpMode {
     MCP_MODE_UNSPECIFIED = 0;
     MCP_MODE_DISABLED = 1;
     MCP_MODE_ENABLED = 2;
   }

   enum ToolSafety {
     TOOL_SAFETY_UNSPECIFIED = 0;
     TOOL_SAFETY_READ_ONLY = 1;
     TOOL_SAFETY_NON_DESTRUCTIVE = 2;
     TOOL_SAFETY_IDEMPOTENT = 3;
     TOOL_SAFETY_DESTRUCTIVE = 4;
   }

   message ToolRule {
     McpMode mode = 1;
     string name = 2;
     string description = 3;
     ToolSafety safety = 4;
   }

   extend google.protobuf.MethodOptions { ToolRule rule = 50400; }
   extend google.protobuf.ServiceOptions { ToolRule service_default = 50401; }
   ```
   严格复用 `internal/codegen/ruleplan` 与 `optionmerge`（方法级覆写须显式填 `mode: MCP_MODE_ENABLED` 或 `MCP_MODE_DISABLED`）。
2. **生成代码契约**（`cmd/protoc-gen-plateau-mcp` -> `<prefix>_mcp.pb.go`）：
   - 仅当文件内 Service 存在至少一个合并后 `MCP_MODE_ENABLED` 的一元（非流式）RPC 时生成 `<prefix>_mcp.pb.go`（流式 RPC 若标 `ENABLED` 编译期直接报错拒绝）。
   - 默认工具名：提取 `plateau.<app>.*` 的 `<app>` 段 + 方法名 `snake_case`（如 `admin_create_user`），校验符合 `^[a-zA-Z0-9_-]{1,64}$` 且同包内无冲突。
   - 默认安全提示：若 `safety == UNSPECIFIED`，检查 `google.api.http` 是否为 `get`——是则 `ReadOnlyHint: true`，否则 `ReadOnlyHint: false, DestructiveHint: false`。
   - 编译期 `InputSchema` 生成：递归遍历输入 `protogen.Message`（检测循环引用改用 `$defs`/`$ref`），以 `field.Desc.JSONName()`（`protojson` 标准 lowerCamelCase）为属性名，自动跳过 `(google.api.field_behavior) = OUTPUT_ONLY` 字段，将 `REQUIRED` 字段加入 `required` 数组，将字段前导注释写入属性 `description`，并对 `Timestamp`（RFC 3339 字符串）、`Duration`（如 `"30s"`）、`FieldMask`（逗号分隔路径字符串）、`int64`/`uint64`（十进制字符串或数值兼容）生成准确的 JSON Schema 类型描述。

### 2.5 `transport/server/mcp` 与 `security/authz/openfga` 协同

1. **`security/authz/openfga` 新增 `NewOperationFilter`**：
   - 签名：`func NewOperationFilter(authorizer *Authorizer, opts ...security.RulesOption[*authzpb.AuthzRule]) func(ctx context.Context, actor security.Actor, operations []string) (map[string]bool, error)`
   - 逻辑：遍历 `operations`，未配置规则者默认拒绝（false）；`AUTHZ_MODE_NONE` 或配置了动态 `resource_id_field` 者返回 `true`（交由调用期 `openfga.Server` 鉴权）；配置了静态 `resource_id` 者按 `(action, resource_type, resource_id)` 去重组装 `[]Request` 调用一次 `authorizer.BatchCheck`，映射回 `map[string]bool`。
2. **`transport/server/mcp`**（对齐 `servora/transport/server/{http,grpc}` 的 `NewServer(opts ...ServerOption)` + `Registrar` 声明式风格）：
   - 提供开箱即用选项 `WithApp(*corepb.App)`（自动推导实现名称/版本与默认 `<app.external_url>/mcp` 资源 URI）、`WithJWTAuthn(*jwtconfpb.JwtAuthnConfig, *jwt.Authenticator)`（校验 `jwt_authn.audience` 与资源 URI 一致、推导 `AuthorizationServers` 并内置 `jwt.HumanClaims` Bearer 校验器）、`WithMiddleware`、`WithOperationFilter`、`WithServices(...Registrar)`，同时保留底层 `WithImplementation`、`WithResourceMetadata`、`WithBearerVerifier` 供自定义覆盖；
   - 内部持有 `*mcp.Server`：
     - 默认注册 `whoami` 只读工具（不经过下游业务中间件，直接读取 `ctx` 中的 `security.Actor` 与 `security.ClientID` 返回）；
     - `RegisterProtoMethod(s *Server, spec ProtoToolSpec, invoke func(context.Context, *Req) (*Resp, error))`：由 `<prefix>_mcp.pb.go` 调用，保存 `spec.Operation <-> spec.Name` 映射并调用 `mcp.AddTool`；
     - `AddTool[In, Out](s *Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out])`：透传给官方 `mcp.AddTool` 供自定义工具扩展。
   - 接收中间件（`AddReceivingMiddleware`）：当 `method == "tools/list"` 且注入了 `OperationFilter` 时，先执行下游拿到 `*mcp.ListToolsResult`，再按当前请求 `Actor` 过滤掉未获准的 Proto 工具（自定义无 Operation 工具如 `whoami` 默认保留）。
   - `tools/call` 执行链：从 `req.Extra.TokenInfo` 提取认证阶段验证好的 `Actor` 与 `ClientID` 注入 `ctx`，挂载 `mcpTransporter`（`Operation() = spec.Operation`，`RequestHeader()` 包装原始 HTTP Header 以透传 `X-Request-Id` / `User-Agent` / `X-Forwarded-For` 供 `audit.NewEvent` 提取客户端元信息），穿过注入的 Kratos 中间件链（`trace -> metrics -> validate -> audit -> openfga`）执行业务方法；成功返回值用 `protojson.MarshalOptions{UseProtoNames: false}` 编码为 `TextContent`，任何业务或 `PERMISSION_DENIED` 错误转为可读消息填入 `CallToolResult{IsError: true}`（403 审计已在中间件链内由 `audit.Server` 完成发射）。
   - HTTP 入口：
     - `RegisterHTTPServer(r HTTPRouter, srv *Server)`：一次性挂载 `/mcp`、`/.well-known/oauth-protected-resource` 与路径插入式 `/.well-known/oauth-protected-resource/mcp`；
     - `Handler() http.Handler` 与 `ProtectedResourceMetadataHandler() http.Handler` 分别暴露底层 HTTP 处理器。

### 2.6 `app/admin` 试点装配与启动期快速失败治理

1. **Proto 标注**：
   - `user.proto`、`client.proto`、`idp.proto`、`audit.proto` 四个 Service 均添加 `option (plateau.security.mcp.v1.service_default) = {mode: MCP_MODE_ENABLED};`；
   - 高危方法显式标注 `{mode: MCP_MODE_ENABLED, safety: TOOL_SAFETY_DESTRUCTIVE}`：
     - `UserService`：`SetUserPassword`、`RevokeUserSessions`、`DisableUser`、`DeleteUser`、`ExpungeUser`
     - `OAuthClientService`：`DisableOAuthClient`、`DeleteOAuthClient`、`DeleteOAuthClientSecret`
     - `IdentityProviderService`：`DisableIdentityProvider`、`DeleteIdentityProvider`
   - 幂等更新方法标注 `TOOL_SAFETY_IDEMPOTENT`：`UpdateUser`、`EnableUser`、`UndeleteUser`、`UpdateOAuthClient`、`EnableOAuthClient`、`UpdateIdentityProvider`、`EnableIdentityProvider`。
2. **HTTP、配置装配与快速失败**：
   - `app/admin/service/configs/{local,docker}/` 新增 `jwt_authn.yaml`（`issuer: ${IAM_PUBLIC_ORIGIN}`，`audience: ${ADMIN_MCP_RESOURCE_URI:...}`）；`bootstrap.yaml` 的 Traefik `admin-api` 路由规则补充 `Path(\`/mcp\`) || PathPrefix(\`/.well-known/\`)`。
   - `app/admin/service/internal/server/{server.go,mcp.go,http.go}`：`ProviderSet` 直接使用 `jwt.NewDefault`（启动期快速失败拉取 JWKS），`mcp.go` 通过 `platmcp.NewServer(platmcp.WithApp(app), platmcp.WithJWTAuthn(jwtCfg, jwtAuthn), ...)` 声明式注册 4 个 `Register*MCPServer`，`http.go` 调用 `platmcp.RegisterHTTPServer(s, mcpSrv)`。
   - 清理全仓非鸡生蛋惰性启动等待：`security/oidc.NewRelyingParty` 在构造期立即执行 OIDC Discovery，`app/admin/service/internal/startup.Initializer` 在 `BeforeStart` 对下游 IAM / OpenFGA 错误直接快速失败（仅保留 `bootstrap_admin_email` 人类账号尚未注册时的回调补种）。
   - 注意：`httpsession.NewFilter` 的 `JSONPrefixes` 仍仅为 `["/v1/admin/"]`，因此 `/mcp` 与 `/.well-known/oauth-protected-resource` 会原样透传，既不触发浏览器同源拦截也不读写 SCS Cookie；反之 `/v1/admin/*` 仍只跑 `session.Server`，绝不接受 Bearer JWT。

---

## 3. 兼容性、风险与回滚考量

- **存量业务零破坏**：未携带 `resource` 的浏览器 OIDC 登录流与 `client_credentials` 服务令牌流保持 100% 原路径；ClickHouse 扩列采用 `DEFAULT ''` + `IF NOT EXISTS`，旧记录无需回填即可正常查询。
- **回滚方式**：Admin 侧移除 `/mcp` 路由挂载即可下线 MCP 暴露面；IAM `oidc.yaml` 可通过 `cimd_enabled: false` 即时关闭外部 CIMD 客户端接入；ClickHouse 新增的空默认列向后兼容旧版二进制。
