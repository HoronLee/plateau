# Servora web

适用于 `../servora/web/packages/proto-utils`。`@servora/proto-utils`（`0.3.0+`）以单一无状态公开包提供跨仓库复用的 HTTP/SSE/WebSocket 传输客户端、ProtoJSON `transport`、`ApiError` / `classifyApiError`、AIP `crud` 查询与分页辅助工具以及通用错误原因类型守卫。

开发前读取 [proto-utils](proto-utils.md) 及所改协议对应的 [HTTP](http.md)、[SSE](sse.md) 或 [WebSocket](websocket.md)，确认新 API 具有跨业务复用价值。Node 与 pnpm 版本由 [`../servora/mise.toml`](../../../../../servora/mise.toml) 统一固定；[`../servora/web/pnpm-workspace.yaml`](../../../../../servora/web/pnpm-workspace.yaml) 启用 `minimumReleaseAge: 1440`（1 天发布冷却期）；[`../servora/web/biome.json`](../../../../../servora/web/biome.json) 排除 `src/gen`，避免格式化改写生成产物。

| 主题 | 内容 |
| --- | --- |
| [proto-utils](proto-utils.md) | 子路径导出、ESM 构建、`createTransport`、`classifyApiError` 与 `./crud` 辅助工具 |
| [HTTP](http.md) | `createHttpClient` 请求、取消、超时、重试与 `ApiError` 契约 |
| [SSE](sse.md) | `createServerStream` 浏览器服务端流生命周期与失败分类 |
| [WebSocket](websocket.md) | `createDuplexStream` 双向流、缓冲与控制帧约束 |

质量检查与发布：先通过 `just web-install`（`--frozen-lockfile`）对齐依赖，再依次运行 `just web-check`（Biome 检查）、`just web-typecheck`、`just web-test`（串联构建、测试类型检查与含 Kratos 流夹具的 Node 单元测试）以及 `pnpm --dir web/packages/proto-utils pack --dry-run`。CI 发包工作流（`publish-proto-utils.yml`，通过 `proto-utils/v*` 标签触发）仅由 `jdx/mise-action` 读取 `mise.toml` 安装工具，直接在 `id-token: write` 下执行 `npm publish --provenance --access public --registry=https://registry.npmjs.org`。生成 TypeScript 改动另读 [Proto generation](../proto/generation.md)。
