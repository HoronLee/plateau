# 研究：Go 生态 CIMD 开源库与复用选型（2026-11-29 核实）

## 1. 上游依赖现状

- **`github.com/zitadel/oidc/v3`（当前仓库 `v3.53.0`）**：
  - Issue #904 / PR #905 仅在 `pkg/oidc/discovery.go` 中新增了 `ClientIDMetadataDocumentSupported bool` 发现字段与 `AuthorizationServerMetadataEndpoint` 常量。
  - 上游尚未内置服务端 CIMD URL 拉取与校验实现，客户端加载仍完全交由 `op.Storage.GetClientByClientID(ctx, clientID)`。
- **`github.com/modelcontextprotocol/go-sdk`**：
  - `auth` 包在客户端侧内置了 `ClientIDMetadataDocumentConfig`；
  - `oauthex` 包内置了 `ProtectedResourceMetadata` 与 `ClientRegistrationMetadata`（RFC 7591 / OAuth 客户端元数据通用字段：`RedirectURIs`、`ClientName`、`GrantTypes`、`ResponseTypes`、`ApplicationType` 等），但未内置授权服务器侧的 CIMD 拉取器。

## 2. Go 社区第三方 CIMD / 安全拉取开源库对比

| 候选库 | 提供能力 | 成熟度与依赖评估 | 适配 `zitadel/oidc` 成本 |
| --- | --- | --- | --- |
| `zntr.io/solid/sdk/cimd` | 独立实现 `draft-ietf-oauth-client-id-metadata-document` 的 `Resolver` / `Fetcher` 与策略校验 | GitHub ~29 stars，小众较新；会引入 `zntr.io/solid` 自有的客户端模型依赖 | 仍需编写将其 `*clientv1.Client` 转为 `zitadel/oidc` `op.Client` 的适配层 |
| `github.com/giantswarm/mcp-oauth` | 含完整 CIMD + SSRF 防护 + RFC 8707 | 定位为整套独立 OAuth 2.1 Server，CIMD 逻辑位于其 `server` 内部，无法脱离其 Server 单独复用 | 与现有 `zitadel/oidc` IAM 重叠冲突，不适用 |
| `github.com/doyensec/safeurl` + 仓库既有 `infra/cache` + `go-sdk/oauthex` | `safeurl`（Doyensec 开源防 SSRF `http.Client`，防私网 IP / DNS Rebinding / 重定向绕过）+ 仓库自带 `infra/cache`（含 `MemoryStore` 与 `Singleflight`）+ `oauthex` 元数据结构体 | 均为成熟单一职责组件，仓库 `infra/cache` 与 `go-sdk` 已在依赖内，仅新增 `safeurl` 一个轻量安全库 | 零手写防 SSRF、零手写缓存并发控制，仅需 ~35 行字段校验与 `op.Client` 映射胶水 |
