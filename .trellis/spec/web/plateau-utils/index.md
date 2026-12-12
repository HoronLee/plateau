# 平台前端工具包 `@horonlee/plateau-utils`

适用于修改 `web/packages/plateau-utils/`，或在应用中接入 `@horonlee/plateau-utils`（`.` / `./lro`、`./error-reasons/*`）的任务。通用浏览器通信客户端（`.` / `./client`：HTTP/SSE/WebSocket、`classifyApiError`）、AIP CRUD 查询构建（`./crud`）以及通用 `CrudErrorReason` / `SecurityErrorReason` 已归口至 [`@servora/proto-utils`](../../servora/web/index.md)；`@horonlee/plateau-utils`（`0.2.0+`）保留公开包与原有发布流程，专注于承载云平台专属与孵化期前端共享能力（当前为强类型 LRO SSE 订阅与 `plateau/lro/v1/errors` 错误枚举）。

## 开发前检查

- 接入 LRO 流式订阅前同步阅读 [架构与导出契约](architecture.md) 及底层 SSE 生命周期规范 [`@servora/proto-utils` SSE](../../servora/web/sse.md)。
- 应用自身的路由、状态和业务错误文案仍由各应用规范负责。

## 质量检查

- 修改源码后运行 `pnpm --filter @horonlee/plateau-utils test`、`pnpm --filter @horonlee/plateau-utils typecheck` 与 `pnpm --filter @horonlee/plateau-utils pack --dry-run`。
- 对外发布继续通过 Git tag `plateau-utils/v<version>` 触发 `.github/workflows/publish-plateau-utils.yml`：校验提交位于 `origin/main`、已通过 `ci.yml` 且与 `package.json` `version` 一致后，通过 NPM OIDC `--provenance` 发布（`prepublishOnly` 保持 `npm run clean && npm run build`）。

## 主题索引

| 主题 | 内容 |
| --- | --- |
| [架构与导出契约](architecture.md) | `@horonlee/plateau-utils` 导出范围、`./lro` 三函数契约与 `@servora/proto-utils` 协作分工 |
