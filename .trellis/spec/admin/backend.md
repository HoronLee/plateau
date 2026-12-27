# Admin 登录、会话与授权

## 1. 适用范围

改浏览器登录、授权、MCP、服务调用或管理员种子时，同时核对 [Identity](../identity/oidc.md)、[前端](frontend.md) 和 [OpenFGA](../plateau/infra/openfga.md)。遵循[后端分层](../service/backend/index.md)。

## 2. HTTP 接口

| 入口 | 行为 |
| --- | --- |
| `GET /v1/admin/auth/login?return_to=<relative>` | Go Admin 发起授权码登录。返回目标仅限安全的站内相对地址，禁止跨站、协议相对及反斜杠绕过。 |
| `GET /v1/admin/auth/callback` | 校验单次握手、`state`、issuer、S256 PKCE、签名及 `nonce`；成功后轮换会话 ID 返回站内页面，失败进 `/login?error=<code>`。 |
| `GET /v1/admin/access` | `AccessService.GetAccess` 要求认证，实时检查用户状态和 `platform:default` 权限，返回用户与权限码；不缓存授权快照。 |
| `POST /v1/admin/auth/logout` | 同源 `application/json`、请求体 `{}`；销毁本应用会话，返回非重定向响应。不登出账号中心。 |
| `/mcp` 与 `/.well-known/oauth-protected-resource[/mcp]` | 独立 Bearer 链和公开资源发现，不触发网页登录。 |

## 3. 数据与信任边界

- Caddy 先匹配 API、MCP 和资源发现再回退到静态 SPA。登录逻辑在 Go，使用 `security/oidc` 与 Servora Session；`ADMIN_DATABASE_SOURCE` 指向独立 PostgreSQL 库。生产使用带 `Secure` 的 `__Host-admin_session`，本机 HTTP 由开发环境覆盖为 `admin_session`。两者都设 `HttpOnly`、`Path=/`，不设 `Domain`；同源与 JSON 写保护不能绕过。`security/authn/session` 从可信会话生成 Actor。
- 公开地址由 `ADMIN_PUBLIC_ORIGIN`、`IDENTITY_PUBLIC_ORIGIN` 指定。`ADMIN_OIDC_REDIRECT_URI` 与注册的回调完全一致。`IDENTITY_INTERNAL_ORIGIN` 和 `IDENTITY_JWKS_URI` 仅改变后端通信路径。客户端密钥 `IDENTITY_ADMIN_CLIENT_SECRET` 不下发浏览器。
- 人类权限：`access_admin`、`manage_users`、`expunge_users`、`manage_clients`、`manage_idps`、`read_audit`。禁用、删除和永久删除前执行防自操作与同级管理员保护。用户、客户端和身份源由 Identity 拥有，审计记录由 Audit 拥有；复用生成的资源类型，分页约束委托资源服务，密钥在审计与日志中脱敏。
- 服务权限：Admin 通过 `transport/client/grpc` 和 `security/oidc.NewServiceTokenMiddleware` 用 `client_credentials` 取得受众 `[identity, audit]` 的服务令牌。Identity 与 Audit 独立验证 JWT 和 `service_*` 权限。不要透传浏览器凭据或访问下游表。
- MCP 只接受 `ADMIN_MCP_RESOURCE_URI` 对应的人类访问令牌。用户、OAuth 客户端、身份源与审计操作按 Proto 注解注册，排除 `GetAccess`。`tools/list` 过滤可见性、`tools/call` 重新授权并审计，见 [MCP](../../../docs/mcp.md)。
- 初始管理员按配置邮箱查找。已有任一 `super_admin` 时跳过；空集合才幂等协调 `user:<id> super_admin platform:default`。目标尚未注册可在首次 `GetAccess` 补齐；连接或凭据故障阻止初始化。权限交接后重启不得重新授予原账号。

## 4. 错误矩阵

| 条件 | 对外行为 |
| --- | --- |
| 受保护 API 缺少或丢失有效会话 | `401`；由前端决定整页登录，API 不返回登录 HTML。 |
| 缺 `access_admin`、账号非活跃或操作无权 | `403`；不反复登录。 |
| 跨源写或非 JSON 写 | 在业务执行前拒绝，分别为 `403` / `415`。 |
| 下游服务凭据、权限或连接失败 | `503`，不能误报浏览器 `401/403`。`transport/errors.Map` 保留取消、超时语义及可公开的参数诊断。 |
| MCP 仅带 Cookie、令牌受众错误或服务令牌 | `401` 与 Bearer challenge，不返回网页登录重定向。 |

## 5. 典型用例

首次登录轮换会话后可读用户；后台退出后旧 Cookie 不能读，用户主动再登录时账号中心会话仍可 SSO。撤销操作权限后下一次读取应反映变化。回调被重放或 `state` 不匹配时不得建立新会话。

## 6. 必测断言

覆盖回调失败、恶意返回地址、会话 Cookie 属性、跨站写、退出后复用旧 Cookie、权限实时变化、下游故障分类、MCP 发现与令牌隔离。对照 `app/admin/service/internal/server/` 集成用例和 `app/admin/web/apps/web-antd/src/store/__tests__/auth.test.ts`；经 Caddy 完成登录、用户查询和审计回查。

## 7. 反例与正例

错误：把 `access_admin` 写入 Cookie 并用它授权 MCP。正确：浏览器只携带会话标识；MCP 另验资源令牌，两条链分别向 OpenFGA 检查当前操作。
