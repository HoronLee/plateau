# 平台前端工具包 `@horonlee/plateau-utils`

适用于修改 `web/packages/plateau-utils/` 或接入 `@horonlee/plateau-utils`（`.` / `./lro`、`./error-reasons/*`）。此包提供强类型 LRO SSE 订阅与 `plateau/lro/v1/errors` 错误枚举。通用 HTTP/SSE/WebSocket、AIP CRUD、`CrudErrorReason` 与 `SecurityErrorReason` 由 [`@servora/proto-utils`](../../servora/web/index.md) 提供。

## 开发前检查

- 接入 LRO 流式订阅前同步阅读 [架构与导出契约](architecture.md) 及底层 SSE 生命周期规范 [`@servora/proto-utils` SSE](../../servora/web/sse.md)。
- 应用自身的路由、状态和业务错误文案仍由各应用规范负责。

## 质量检查

- 修改源码后运行 `pnpm --filter @horonlee/plateau-utils test`、`pnpm --filter @horonlee/plateau-utils typecheck` 与 `pnpm --filter @horonlee/plateau-utils pack --dry-run`。
- 使用根 pnpm workspace 本地构建，Admin 的 `link:` 依赖也须能解析 `dist`。本分支的 CI 不发布 npm 包。

## 主题索引

| 主题 | 内容 |
| --- | --- |
| [架构与导出契约](architecture.md) | `@horonlee/plateau-utils` 导出范围、`./lro` 三函数契约与 `@servora/proto-utils` 协作分工 |
