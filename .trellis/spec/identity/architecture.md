# Provider 跨端与公开入口

服务端提供身份 API、HttpOnly 登录会话、CAP 和 OIDC 协议；Web 仅提供 Provider 自有 CSR 界面，不作为 OAuth relying party 的 BFF。

- Caddy 将同源 API、CAP、OIDC、发现和文档路径转给 Identity HTTP，其余页面转给 Identity Web；路由见 [routes.caddy](../../../deploy/compose/caddy/routes.caddy)。浏览器使用相对地址与 `same-origin` Cookie，不直连内部端口。
- `IDENTITY_PUBLIC_ORIGIN`、issuer 与对外地址一致，开发默认 `https://id.framework.localhost`。仅合法回环主机允许明文 HTTP；后端的 `IDENTITY_INTERNAL_ORIGIN` 与 `IDENTITY_JWKS_URI` 不改变公开 issuer。
- 公开契约采用 AIP-191 单包多 service `plateau.identity.v1`，Identity 不反向调用业务服务。Admin 通过静态客户端注册，服务受众、MCP resource 和回调配置见 [OIDC](oidc.md)。
- Web 不持有 OAuth client secret、access token 或另一套认证会话；其他应用的 SSR/BFF 选择不由本层规定。
- 页面与请求职责见 [前端](frontend.md)，协议与撤销边界见 [OIDC](oidc.md) 和 [会话](sessions.md)。
