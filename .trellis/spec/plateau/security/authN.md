# AuthN：认证实现与路由规则

适用于 `plateau/security/authn` 及微服务的认证适配。共享包按认证机制提供具体 `jwt` 与 `session` 实现及轻量泛型扩展点；底层协议与凭据包（`plateau/security/oidc`、`servora/security/jwt`、`servora/security/session`）绝不反向依赖 `plateau/security/authn/*`。

## 规则与默认拒绝

启用路由中间件时，通过 `github.com/Servora-Kit/servora/transport/rules.WithFuncs` 传入由 `protoc-gen-servora-authn` 生成的 `AuthnRules`。规则按 operation 查找，provider 按注册顺序合并，后者覆盖同名 operation；`nil` provider 跳过，`nil` Option 触发 `panic`。

- `PUBLIC`：直接写入 `anonymous` Actor，不顺带尝试把无效或已有凭据升级为用户。
- `REQUIRED`：验证当前实现的凭据，成功后写入可信 Actor。
- transport 缺失、operation 没有规则或 mode 不支持均返回错误，不自动放行。
- Proto 声明的 `service_default` / method override 见 [Servora Proto 注解](../../servora/proto/annotations.md)。

## JWT profile

[JWT Authenticator](../../../../security/authn/jwt/authn.go) 固定一个 issuer/audience（微服务 Wire 直接使用 `jwt.NewDefault(cfg)` 启动期快速失败装配，自定义上下文或注入测试 verifier 时使用 `jwt.New(ctx, cfg, opts...)`）。构造时注入 `servora/security/jwt.Verifier`、静态 `verification_keys`、显式 `jwks` 只能三选一；没有显式来源时经 `servora/security/loopback.NewHTTPClient` 执行 issuer discovery。

每次认证必须从工厂得到已初始化、非 `nil` 的 claims 指针，不能并发复用 claims。流程为解析 Bearer -> 验签 -> `typ=JWT` -> issuer/audience/exp/iat 校验 -> 映射非匿名 Actor。

- 声明结构体实现 `ActorClaims[T]` 后，直接通过 `jwt.AuthenticateFor[T]` / `jwt.AuthenticateClaimsFor[T]` / `jwt.ServerFor[T]` 装配；若声明实现 `GetClientID() string`，`jwt.Server` 自动调用 `security.WithClientID` 注入请求 `ctx`。
- [claims.go](../../../../security/authn/jwt/claims.go) 提供 `AccessClaims`（强制 `token_use=access`、`iat != nil`、`jti != ""`）。Identity 与 Audit 的内部管理 gRPC 使用 `ServiceClaims`（`actor_type=service` 且 `sub == client_id != ""`）。Admin 的 `/mcp` 单独使用 `HumanClaims`（`actor_type=human` 且 `sub != ""`）与 MCP 资源受众，不接受后台 Cookie。`TenantClaims` 是可复用的扩展类型，不是这两类入口的认证策略。

## Session profile

先在 HTTP 入口挂载 `servora/security/session.LoadAndSave(manager)`（或 `session.NewFilter`），再由同一个 manager 构造 Session Authenticator。缺失加载标记与已加载的匿名会话严格区分，不跨 manager 混用。

- 常规浏览器服务直接使用 [user.go](../../../../security/authn/session/user.go) 导出的 `SaveUser`、`NewUserAuthenticator`、`UserFrom`（承载 `*plateau.identity.v1.User`，由 `plateau/security/oidc.RelyingParty.CompleteLogin` 返回）：`SaveUser` 校验已加载会话与非空 `user_id` 后执行 `proto.Marshal` + `manager.RenewToken` + `manager.Put`；`UserFrom` 按需返回 `proto.Clone` 防篡改副本。仅需服务端实时查表吊销的 IdP 会话（如 Identity）或自定义会话结构才直接使用底层泛型 `session.New[T]`。

## 错误与检查

取消／超时保持原错误。凭据缺失、失效与 Actor 映射失败映射为 `servora.security.errors.v1` 的 `UNAUTHENTICATED`；Session 依赖不可用映射 `UNAVAILABLE`；其他内部错误保留 cause 并隐藏内部说明。检查入口：`GOWORK=off go test -race ./security/authn/...`。
