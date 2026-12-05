# Provider 跨端与公开入口

服务端提供身份 API、HttpOnly 登录会话、CAP 和 OIDC 协议；Web 仅提供 Provider 自有 CSR 界面，不作为 OAuth relying party 的 BFF。

- 统一通过边缘网关（Envoy Gateway：`deploy/k8s/gateway/` 下的 `id-route` `HTTPRoute` 将 API、CAP、OIDC 与 `/docs` 公开路径直转 `identity-service:20000`，其余页面请求兜底转发至 `identity-web:20002`，不暴露 `/metrics`、`/healthz`、`/readyz`）；`identity.web` 同时保留 Next.js 同源 rewrite 至 `IDENTITY_BACKEND_ORIGIN` 作为脱离网关单调时的回退能力。浏览器请求统一使用相对地址和 `same-origin` cookie 语义，不直连其他 origin 绕过同源防护。
- 公开入口调整须保持 `IDENTITY_PUBLIC_ORIGIN`、issuer、external URL 与网关/代理目标一致；本地默认使用标准 HTTPS RFC 6761 回环域名 `https://id.plateau.localhost`（应用内部监听端口段保持 `20000–20009`），仅合法回环主机（`security.IsLoopbackHost`：IP 回环字面量、`localhost` 及非空 `*.localhost`）允许明文 `http://`，其他环境强制使用受信任 HTTPS。
- 公开契约采用 AIP-191 单包多 service `plateau.identity.v1`（`proto/plateau/identity/v1/{account,authn,idp,oauth_client,session,user}.proto`，不带 `_service` 后缀）；`identity` 对 `resourcemanager` 等下游业务域保持零代码依赖与零运行时反向 RPC 依赖（仅通过静态 `oidc.yaml` 登记 `allowed_resources` 以及 `admin`、`resourcemanager` 内部静态客户端元数据，并在 `OAuthClient` 上提供领域中立的 `ClientActorType` 机器凭据区分能力）。
- Web 不持有 OAuth client secret、access token 或另一套认证会话；其他应用的 SSR/BFF 选择不由本层规定。
- 页面与请求职责见 [前端](frontend.md)，协议与撤销边界见 [OIDC](oidc.md) 和 [会话](sessions.md)。
